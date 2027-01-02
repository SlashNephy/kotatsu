// Package captionkeyword は、ユーザーが登録した字幕キーワードと、それが字幕に出た場面を扱う (設計書 6.6、#3277)。
package captionkeyword

import (
	"context"
	"errors"
	"fmt"
	"regexp/syntax"
	"slices"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/usersettings"
)

const (
	// MaxPerUser は、1 ユーザーが持てる字幕キーワードの数の上限 (付録 A)。照合は、字幕キーワードの数に比例して重くなる。
	MaxPerUser = 50
	// maxServices は、字幕キーワード 1 つの対象に選べるサービスの数の上限。番組の条件のサービスの一覧とそろえる。
	maxServices = 1000
	// maxPatternInstructions は、正規表現を展開した命令の数の上限 (付録 A)。照合の時間は命令の数に比例する。回数の多い繰り返しを並べると、
	// 語の長さの上限に収まっていても、1 人の字幕キーワードで全員の照合が遅れる。「.{0,1000}」のような繰り返し 2 つ分は収まる値にする。
	maxPatternInstructions = 5000
	// maxEstimate は、繰り返しの回数を掛ける前の、命令の数の見積もりの上限。どのような入れ子でも桁があふれないよう、上限を十分に超えたところで止める。
	maxEstimate = 1_000_000
)

var (
	// ErrNotFound は、字幕キーワードがないか、ほかのユーザーのものであることを表す。
	ErrNotFound = errors.New("caption keyword not found")
	// ErrInvalid は、字幕キーワードの内容が正しくないことを表す。
	ErrInvalid = errors.New("invalid caption keyword")
	// ErrTooMany は、字幕キーワードの数が上限に達していることを表す。
	ErrTooMany = errors.New("too many caption keywords")
)

// Keyword は、ユーザーが登録した、字幕に出たら知りたい語。
// Text からその人の関心が分かるので、ログ、監査ログ、ジョブの引数には残さない。
type Keyword struct {
	ID            uuid.UUID
	Text          string
	Regexp        bool
	CaseSensitive bool
	// ServiceIDs は、対象のサービス。空なら、すべてのサービス。
	ServiceIDs []int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Input は、字幕キーワードを作るときと変えるときの内容。
type Input struct {
	Text          string
	Regexp        bool
	CaseSensitive bool
	ServiceIDs    []int64
}

// normalize は、内容を検証し、対象のサービスを、重複のない ID の順の一覧にして返す。
func (in *Input) normalize() ([]int64, error) {
	if _, err := compile(in.Text, in.Regexp, in.CaseSensitive); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if len(in.ServiceIDs) > maxServices {
		return nil, fmt.Errorf("%w: at most %d services can be selected", ErrInvalid, maxServices)
	}
	serviceIDs := append([]int64{}, in.ServiceIDs...)
	slices.Sort(serviceIDs)

	return slices.Compact(serviceIDs), nil
}

// compile は、語を照合できる形にする。照合に時間のかかる大きな正規表現は拒む。
func compile(text string, regexp, caseSensitive bool) (*match.TextMatcher, error) {
	// 正規表現を読む時間は長さに比例するので、長さを先に検証する。
	if utf8.RuneCountInString(text) > match.MaxKeywordLength {
		return nil, fmt.Errorf("the text must be at most %d characters", match.MaxKeywordLength)
	}
	// 大きな正規表現は、コンパイルするだけで時間とメモリを使うので、コンパイルする前に拒む。
	if regexp {
		if err := checkPatternSize(text); err != nil {
			return nil, err
		}
	}

	return match.CompileText([]*match.TextKeyword{{Text: text, Regexp: regexp, CaseSensitive: caseSensitive}}, match.KeywordMatchAll)
}

// checkPatternSize は、正規表現 pattern を展開した命令の数の見積もりが maxPatternInstructions を超えたら、エラーを返す。
// 大文字と小文字を区別するかどうかは、命令の数を変えないので、渡さない。入れ子の繰り返しの回数を掛けて 1,000 を超えるものは、
// syntax.Parse が拒む。ただし、0 回の繰り返しの中は、回数に数えない。
func checkPatternSize(pattern string) error {
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return fmt.Errorf("failed to parse the regular expression: %w", err)
	}
	if size := patternInstructions(parsed); size > maxPatternInstructions {
		return fmt.Errorf("the regular expression is too large: about %d instructions, at most %d", size, maxPatternInstructions)
	}

	return nil
}

// patternInstructions は、正規表現 re を展開した命令の数を、展開せずに見積もる。実際の数を下回らないようにする。
func patternInstructions(re *syntax.Regexp) int {
	size := 0
	for _, sub := range re.Sub {
		size += patternInstructions(sub)
	}
	switch re.Op {
	case syntax.OpLiteral:
		return len(re.Rune)
	case syntax.OpCapture:
		// 組の始まりと終わり。
		return size + 2
	case syntax.OpAlternate:
		return size + len(re.Sub)
	case syntax.OpPlus, syntax.OpQuest:
		return size + 1
	case syntax.OpStar:
		// 空にも一致する式を繰り返すときは、分岐が 2 つになる。
		return size + 2
	case syntax.OpRepeat:
		// 0 回の繰り返しは、空の正規表現になる。中の大きさを掛けていくと、桁があふれて上限をすり抜ける。
		if re.Max == 0 {
			return 1
		}
		// 回数だけ並べ、省いてよい回には、省くかどうかの分岐が付く。上限がなければ、最後の 1 つを繰り返す。
		copies := (min(size, maxEstimate) + 1) * max(re.Min, re.Max, 1)
		if re.Max < 0 {
			return copies + 1
		}

		return copies
	case syntax.OpConcat:
		return size
	case syntax.OpNoMatch, syntax.OpEmptyMatch, syntax.OpCharClass, syntax.OpAnyCharNotNL, syntax.OpAnyChar,
		syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return 1
	}

	return max(size, 1)
}

// Create は、ユーザー userID の字幕キーワードを作る。MaxPerUser 個あれば ErrTooMany を返す。
func Create(ctx context.Context, db usersettings.Beginner, clk clock.Clock, userID uuid.UUID, in *Input) (*Keyword, error) {
	serviceIDs, err := in.normalize()
	if err != nil {
		return nil, err
	}
	var keyword *Keyword
	err = change(ctx, db, clk, userID, func(q *sqlc.Queries) error {
		// 数えてから作るまでの間に、同じユーザーがほかの端末で作って上限を超えないよう、ロックを取ってから数える。
		if err := q.LockCaptionKeywords(ctx, userID); err != nil {
			return fmt.Errorf("failed to lock the caption keywords: %w", err)
		}
		count, err := q.CountCaptionKeywords(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to count the caption keywords: %w", err)
		}
		if count >= MaxPerUser {
			return fmt.Errorf("%w: at most %d", ErrTooMany, MaxPerUser)
		}
		row, err := q.InsertCaptionKeyword(ctx, sqlc.InsertCaptionKeywordParams{
			ID: id.New(), UserID: userID, Text: in.Text, Regexp: in.Regexp, CaseSensitive: in.CaseSensitive, ServiceIds: serviceIDs, Now: clk.Now(),
		})
		if err != nil {
			return fmt.Errorf("failed to create a caption keyword: %w", err)
		}
		keyword = toKeyword(&row)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return keyword, nil
}

// Update は、ユーザー userID の字幕キーワードの内容を in で置き換える。
// 語か照合のしかたを変えたら、前の語の場面と通知を消す。対象のサービスだけを変えたときは残す。
func Update(ctx context.Context, db usersettings.Beginner, clk clock.Clock, userID, keywordID uuid.UUID, in *Input) (*Keyword, error) {
	serviceIDs, err := in.normalize()
	if err != nil {
		return nil, err
	}
	var keyword *Keyword
	err = change(ctx, db, clk, userID, func(q *sqlc.Queries) error {
		before, err := q.GetCaptionKeywordForUpdate(ctx, sqlc.GetCaptionKeywordForUpdateParams{ID: keywordID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: %s", ErrNotFound, keywordID)
		}
		if err != nil {
			return fmt.Errorf("failed to read the caption keyword: %w", err)
		}
		row, err := q.UpdateCaptionKeyword(ctx, sqlc.UpdateCaptionKeywordParams{
			ID: keywordID, UserID: userID, Text: in.Text, Regexp: in.Regexp, CaseSensitive: in.CaseSensitive, ServiceIds: serviceIDs, Now: clk.Now(),
		})
		if err != nil {
			return fmt.Errorf("failed to update the caption keyword: %w", err)
		}
		if before.Text != row.Text || before.Regexp != row.Regexp || before.CaseSensitive != row.CaseSensitive {
			if err := q.DeleteCaptionKeywordScenes(ctx, keywordID); err != nil {
				return fmt.Errorf("failed to delete the scenes of the caption keyword: %w", err)
			}
			if err := q.DeleteCaptionKeywordNotifications(ctx, keywordID.String()); err != nil {
				return fmt.Errorf("failed to delete the notifications of the caption keyword: %w", err)
			}
		}
		keyword = toKeyword(&row)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return keyword, nil
}

// Delete は、ユーザー userID の字幕キーワードを、場面と通知ごと消す。
func Delete(ctx context.Context, db usersettings.Beginner, clk clock.Clock, userID, keywordID uuid.UUID) error {
	return change(ctx, db, clk, userID, func(q *sqlc.Queries) error {
		n, err := q.DeleteCaptionKeyword(ctx, sqlc.DeleteCaptionKeywordParams{ID: keywordID, UserID: userID})
		if err != nil {
			return fmt.Errorf("failed to delete the caption keyword: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("%w: %s", ErrNotFound, keywordID)
		}
		// 照合のジョブは、字幕キーワードをロックして通知を書く。先に字幕キーワードを消して、その書き込みを待ってから通知を消す。
		if err := q.DeleteCaptionKeywordNotifications(ctx, keywordID.String()); err != nil {
			return fmt.Errorf("failed to delete the notifications of the caption keyword: %w", err)
		}

		return nil
	})
}

// Get は、ユーザー userID の字幕キーワードを返す。ほかのユーザーのものは ErrNotFound を返す。
func Get(ctx context.Context, db sqlc.DBTX, userID, keywordID uuid.UUID) (*Keyword, error) {
	row, err := sqlc.New(db).GetCaptionKeyword(ctx, sqlc.GetCaptionKeywordParams{ID: keywordID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, keywordID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the caption keyword: %w", err)
	}

	return toKeyword(&row), nil
}

// List は、ユーザー userID の字幕キーワードを、作った順に返す。
func List(ctx context.Context, db sqlc.DBTX, userID uuid.UUID) ([]*Keyword, error) {
	rows, err := sqlc.New(db).ListCaptionKeywords(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the caption keywords: %w", err)
	}
	keywords := make([]*Keyword, 0, len(rows))
	for i := range rows {
		keywords = append(keywords, toKeyword(&rows[i]))
	}

	return keywords, nil
}

func toKeyword(row *sqlc.CaptionKeyword) *Keyword {
	return &Keyword{
		ID: row.ID, Text: row.Text, Regexp: row.Regexp, CaseSensitive: row.CaseSensitive, ServiceIDs: row.ServiceIds,
		CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
	}
}

// change は、1 つのトランザクションで字幕キーワードを変え、同じユーザーのほかの端末に通知する。
// 字幕キーワードは個人のものなので、監査ログには残さない。
func change(ctx context.Context, db usersettings.Beginner, clk clock.Clock, userID uuid.UUID, apply func(q *sqlc.Queries) error) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := apply(sqlc.New(tx)); err != nil {
			return err
		}

		return usersettings.Touch(ctx, tx, clk, userID)
	})
}
