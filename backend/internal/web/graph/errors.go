package graph

import (
	"context"
	"errors"
	"log/slog"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/lib/password"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	// extensionCode は、エラーコードを入れる extensions のキー。
	extensionCode = "code"
	// extensionReason は、画面が理由に合わせた文を出せるよう、拒んだ理由 (パスワードの規定に当たった理由など) を入れる extensions のキー。
	extensionReason = "reason"
	// extensionInvalidKeywords は、条件のキーワードの行の誤り (一覧の名前、位置、理由) を入れる extensions のキー (#2545)。
	// 画面が、誤っている行の下に理由を出すのに使う。
	extensionInvalidKeywords = "invalidKeywords"
)

//go:generate go tool go-enum --values --nocomments

// Code は、エラーの extensions.code に入れるエラーコード (設計書 9.1)。クライアントはこれで処理を分ける。
//
// ENUM(
// Unauthenticated = UNAUTHENTICATED // ログインしていないこと。
// ReauthenticationRequired = REAUTHENTICATION_REQUIRED // 重要な操作の前に、もう一度認証する必要があること (設計書 9.5)。
// Forbidden = FORBIDDEN // ロールに許されていない操作であること。
// NotFound = NOT_FOUND // 対象がないこと。
// BadUserInput = BAD_USER_INPUT // 入力が正しくないこと。
// Conflict = CONFLICT // 対象の今の状態では、その操作ができないこと (保護した録画を消すなど)。
// QueryTooDeep = DEPTH_LIMIT_EXCEEDED // クエリの深さが上限を超えていること。複雑度が上限を超えたときは、gqlgen の COMPLEXITY_LIMIT_EXCEEDED を返す。
// Unavailable = UNAVAILABLE // DB が止まっているので、今は答えられないこと (#2814)。時間をおいて送り直せば通る。
// ClientOutdated = CLIENT_OUTDATED // 送られた ID のクエリを、今のサーバーでは実行できないこと (#2830)。画面を読み込み直せば通る。
// ServerOutdated = SERVER_OUTDATED // 送られた ID のクエリが、このサーバーより新しい画面のものであること (#2830)。ローリング更新が終われば通る。実行する前に拒むので、mutation も送り直してよい。
// Internal = INTERNAL // サーバーの内部のエラー。詳細はログに出し、クライアントには返さない。
// )
type Code string

var _ error = new(Error)

// Error は、エラーコードを持つエラー。リゾルバはこれを返す。
type Error struct {
	Code    Code
	Message string
	// Reason は、extensions.reason に入れる理由。同じコードのほかのエラーと見分けて、画面が別の文を出すときだけ入れる。
	Reason string
}

// NewError はエラーコードを持つエラーを作る。
func NewError(code Code, message string) *Error {
	return &Error{Code: code, Message: message, Reason: ""}
}

func (e *Error) Error() string {
	return e.Message
}

// errorPresenter は、エラーにエラーコードを付ける。Error でないエラーは内部のエラーとして扱い、詳細を隠す。
func errorPresenter(logger *slog.Logger) graphql.ErrorPresenterFunc {
	return func(ctx context.Context, err error) *gqlerror.Error {
		gqlErr := graphql.DefaultErrorPresenter(ctx, err)
		if gqlErr.Extensions != nil && gqlErr.Extensions[extensionCode] != nil {
			// 構文や検証のエラーなど、gqlgen がコードを付けたもの (GRAPHQL_PARSE_FAILED、GRAPHQL_VALIDATION_FAILED など)。
			return gqlErr
		}

		switch {
		case errors.Is(err, auth.ErrReauthenticationRequired):
			gqlErr.Message = "reauthentication required"
			gqlErr.Extensions = map[string]any{extensionCode: CodeReauthenticationRequired}

			return gqlErr
		case errors.Is(err, auth.ErrUnauthenticated):
			gqlErr.Message = "login required"
			gqlErr.Extensions = map[string]any{extensionCode: CodeUnauthenticated}

			return gqlErr
		}
		// パスワードの規定に当たったときは、画面が理由を示せるよう、理由を extensions.reason に入れる。
		if rejected, ok := errors.AsType[*password.RejectedError](err); ok {
			gqlErr.Message = "the password was rejected"
			gqlErr.Extensions = map[string]any{extensionCode: CodeBadUserInput, extensionReason: rejected.Reason}

			return gqlErr
		}
		if e, ok := errors.AsType[*Error](err); ok || domainError(err, &e) {
			gqlErr.Message = e.Message
			gqlErr.Extensions = map[string]any{extensionCode: e.Code}
			if e.Reason != "" {
				gqlErr.Extensions[extensionReason] = e.Reason
			}
			if keywords := invalidKeywords(err); len(keywords) > 0 {
				gqlErr.Extensions[extensionInvalidKeywords] = keywords
			}

			return gqlErr
		}

		// 画面を閉じるなどで問い合わせを取り消したための失敗は、記録しない。
		if !abandoned(ctx, err) {
			logger.ErrorContext(ctx, "GraphQL resolver failed", slog.Any("error", err), slog.Any("path", gqlErr.Path))
		}
		if query.IsDatabaseDown(err) {
			gqlErr.Message = "the database is unavailable"
			gqlErr.Extensions = map[string]any{extensionCode: CodeUnavailable}

			return gqlErr
		}
		gqlErr.Message = "internal error"
		gqlErr.Extensions = map[string]any{extensionCode: CodeInternal}

		return gqlErr
	}
}

// recoverFunc は、リゾルバの panic を内部のエラーにする。
func recoverFunc(logger *slog.Logger) graphql.RecoverFunc {
	return func(ctx context.Context, p any) error {
		logger.ErrorContext(ctx, "GraphQL resolver panicked", slog.Any("panic", p))

		return errors.New("panic in a resolver")
	}
}

// domainError は、ドメインのパッケージが返すエラーを、エラーコードを持つエラーにする。当てはまらなければ false を返す。
// メッセージは、ドメインのエラーのものをそのまま使う。入力のどこが正しくないかを伝えるためである。
func domainError(err error, target **Error) bool {
	var code Code
	switch {
	case errors.Is(err, rule.ErrNotFound), errors.Is(err, rule.ErrGroupNotFound), errors.Is(err, domain.ErrReservationNotFound), errors.Is(err, reserve.ErrProgramNotFound),
		errors.Is(err, auth.ErrUserNotFound), errors.Is(err, auth.ErrSessionNotFound):
		code = CodeNotFound
	case errors.Is(err, rule.ErrInvalidRule), errors.Is(err, rule.ErrInvalidGroup), errors.Is(err, domain.ErrInvalidReservation),
		errors.Is(err, reserve.ErrInvalidSettings), errors.Is(err, match.ErrInvalidConditions),
		errors.Is(err, auth.ErrInvalidUser), errors.Is(err, auth.ErrUsernameTaken), errors.Is(err, domain.ErrInvalidRole),
		errors.Is(err, auth.ErrLastAdmin), errors.Is(err, auth.ErrCannotDisableSelf), errors.Is(err, auth.ErrCannotDeleteSelf):
		code = CodeBadUserInput
	default:
		return false
	}
	// gqlgen は、リゾルバのエラーを、位置とパスを付けた *gqlerror.Error に包む。メッセージには、元のエラーの文だけを使う。
	message := err.Error()
	if wrapped, ok := errors.AsType[*gqlerror.Error](err); ok && wrapped.Err != nil {
		message = wrapped.Err.Error()
	}
	*target = NewError(code, message)

	return true
}

// invalidKeywords は、err に含まれる、キーワードの行の誤りを、extensions に入れる形で返す (#2545)。
func invalidKeywords(err error) []map[string]any {
	rows := keywordErrors(err)
	keywords := make([]map[string]any, 0, len(rows))
	for _, keyword := range rows {
		keywords = append(keywords, map[string]any{"list": keyword.List, "index": keyword.Index, "reason": keyword.Reason})
	}

	return keywords
}

// keywordErrors は、err に含まれる、キーワードの行の誤りを返す。
// 条件の検証は、誤りをすべてまとめて (errors.Join で) 返すので、まとめたエラーの 1 つずつから集める。
func keywordErrors(err error) []*match.KeywordError {
	keywords := []*match.KeywordError{}
	errs := []error{err}
	if joined, ok := errors.AsType[interface {
		error
		Unwrap() []error
	}](err); ok {
		errs = joined.Unwrap()
	}
	for _, e := range errs {
		if keyword, ok := errors.AsType[*match.KeywordError](e); ok {
			keywords = append(keywords, keyword)
		}
	}

	return keywords
}

// abandoned は、err が、画面を閉じるなどで問い合わせを取り消したためのものかを返す。取り消しと重なった、ほかの失敗では false にする。
func abandoned(ctx context.Context, err error) bool {
	return errors.Is(ctx.Err(), context.Canceled) && errors.Is(err, context.Canceled)
}
