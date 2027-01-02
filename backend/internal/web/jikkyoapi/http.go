package jikkyoapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/infra/jikkyoclient"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/jikkyo"
)

// segmentKind は、録画ファイルのうち、TS のセグメントの種類。
const segmentKind = "segment"

// CommentsFileName は、過去ログの URL の末尾のファイル名。
const CommentsFileName = "jikkyo.json"

// finishedCacheControl は、録画を終えた後の過去ログの Cache-Control。過去ログは後から増えることがまれにあるので、
// 少しの間だけ使い回させる。ログイン中のユーザーにだけ見せるので、共有のキャッシュには置かせない。
const finishedCacheControl = "private, max-age=600"

// CommentsHandler は、録画の時間帯の実況の過去ログを、過去ログ API から取ってプロキシする
// (GET /internal/media/recordings/{id}/jikkyo.json、設計書 7.4)。
// 描画とミュートに使う項目だけを、録画の始まり (最初のセグメントを書き始めた時刻) からの秒とともに返す。
// ユーザー ID は、過去ログ API が公開している匿名の ID で、ID でのミュートに使う (#488)。
// 全体の設定かユーザーの設定で実況を切っていれば、過去ログ API へ問い合わせずに 404 を返す。
type CommentsHandler struct {
	queries *query.Queries
	table   *jikkyo.Table
	client  *jikkyoclient.Client
	clock   clock.Clock
	logger  *slog.Logger
}

var _ http.Handler = new(CommentsHandler)

// NewCommentsHandler は CommentsHandler を返す。
func NewCommentsHandler(pool *pgxpool.Pool, table *jikkyo.Table, client *jikkyoclient.Client, clk clock.Clock, logger *slog.Logger) *CommentsHandler {
	return &CommentsHandler{queries: query.New(pool), table: table, client: client, clock: clk, logger: logger}
}

type commentsResponse struct {
	// Channel は、録画したサービスの実況のチャンネル。対応するチャンネルがなければ null。
	Channel *channelJSON `json:"channel"`
	// Origin は、コメントの時刻 (Time) の基準の時刻 (最初のセグメントを書き始めた時刻)。チャンネルがなければ null。
	// 録画中の追っかけ再生で、リアルタイムのコメントを同じ基準の位置に流すのに使う (#667)。
	Origin   *time.Time     `json:"origin"`
	Comments []*commentJSON `json:"comments"`
}

type channelJSON struct {
	ID string `json:"id"`
}

type commentJSON struct {
	// Time は、録画の始まりからの秒。
	Time    float64 `json:"time"`
	Mail    string  `json:"mail"`
	Content string  `json:"content"`
	UserID  string  `json:"userId"`
}

func (h *CommentsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	recordingID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid recording ID", http.StatusBadRequest)

		return
	}
	allowed, err := h.allowed(r.Context())
	if err != nil {
		h.internalError(w, r, err)

		return
	}
	if !allowed {
		http.NotFound(w, r)

		return
	}
	source, err := h.queries.GetRecordingJikkyoSource(r.Context(), recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "the recording is not found", http.StatusNotFound)

		return
	}
	if err != nil {
		h.internalError(w, r, err)

		return
	}

	if _, ok := h.table.Lookup(r.Context(), source.NetworkID, source.Sid); !ok {
		h.serve(w, r, &span{networkID: source.NetworkID, sid: source.Sid, from: source.RecordedFrom, until: source.RecordedUntil, final: source.RecordedUntil != nil}, slog.String("recording_id", recordingID.String()))

		return
	}
	from, err := h.origin(r.Context(), recordingID, source.RecordedFrom)
	if err != nil {
		h.internalError(w, r, err)

		return
	}
	h.serve(w, r, &span{networkID: source.NetworkID, sid: source.Sid, from: from, until: source.RecordedUntil, final: source.RecordedUntil != nil}, slog.String("recording_id", recordingID.String()))
}

// span は、過去ログを取得するサービスと時間帯。from はコメントの時刻の基準で、until は録り終えた時刻 (録画中なら nil)。
type span struct {
	networkID, sid int64
	from           time.Time
	until          *time.Time
	// final は、時間帯がもう変わらないかどうか。変わらなければ、過去ログを少しの間だけ使い回させる。
	final bool
}

// serve は、サービスの時間帯 s の過去ログを、過去ログ API から取って返す。サービスに実況のチャンネルがなければ、チャンネルを null にして返す。
// 録画と、ライブラリのファイル (#1734) で共有する。logAttr は、ログに添える、何の過去ログかの属性。
func (h *CommentsHandler) serve(w http.ResponseWriter, r *http.Request, s *span, logAttr slog.Attr) {
	resp := &commentsResponse{Channel: nil, Origin: nil, Comments: []*commentJSON{}}
	id, ok := h.table.Lookup(r.Context(), s.networkID, s.sid)
	if !ok {
		h.write(w, r, resp, s.final)

		return
	}
	resp.Channel = &channelJSON{ID: id}
	from := s.from
	resp.Origin = &from
	// 過去ログ API は、終わりが未来の時刻だと取得できないので、録画中なら今までにする。
	to := h.clock.Now()
	if s.until != nil && s.until.Before(to) {
		to = *s.until
	}
	// 録画を始めた直後は、時計のずれで終わりが始まりより前になることがある。過去ログ API はこれを拒むので、問い合わせない。
	if !to.After(from) {
		h.write(w, r, resp, s.final)

		return
	}
	comments, err := h.client.Comments(r.Context(), id, from, to)
	if err != nil {
		if !abandoned(r.Context(), err) {
			h.logger.WarnContext(r.Context(), "failed to fetch the jikkyo comments", logAttr, slog.String("channel", id), slog.Any("error", err))
		}
		http.Error(w, "failed to fetch the jikkyo comments", http.StatusBadGateway)

		return
	}
	for _, comment := range comments {
		// 過去ログ API は秒の単位で絞るので、録画を始める前のコメントが混じる。
		if comment.At.Before(from) || comment.At.After(to) {
			continue
		}
		resp.Comments = append(resp.Comments, &commentJSON{
			Time: comment.At.Sub(from).Seconds(), Mail: comment.Mail, Content: comment.Content, UserID: comment.UserID,
		})
	}
	h.write(w, r, resp, s.final)
}

// allowed は、リクエストのユーザーが実況を使えるかどうかを返す (設計書 7.4)。
// 署名付きの URL では誰の要求かをここで知れないが、この URL は画面がセッションで読むだけなので、使えないものとして扱う。
func (h *CommentsHandler) allowed(ctx context.Context) (bool, error) {
	principal := auth.PrincipalFrom(ctx)
	if principal == nil {
		return false, nil
	}
	access, err := h.queries.GetJikkyoAccess(ctx, principal.UserID)
	if err != nil {
		return false, fmt.Errorf("failed to read whether jikkyo is enabled: %w", err)
	}

	return access.Allowed(), nil
}

// origin は、コメントの時刻の基準を返す。録画の配信は、最初のセグメントを書き始めた時刻を 0 秒にするので、それに合わせる。
// 録画の行を作ってから、チューナーを開いて書き始めるまでには時間がかかるので、recorded_from とはずれる。
// セグメントがまだなければ、recorded_from を使う。
func (h *CommentsHandler) origin(ctx context.Context, recordingID uuid.UUID, recordedFrom time.Time) (time.Time, error) {
	files, err := h.queries.ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to list the recording files: %w", err)
	}
	origin := time.Time{}
	for _, file := range files {
		if file.Kind == segmentKind && (origin.IsZero() || file.StartedAt.Before(origin)) {
			origin = file.StartedAt
		}
	}
	if origin.IsZero() {
		return recordedFrom, nil
	}

	return origin, nil
}

func (h *CommentsHandler) write(w http.ResponseWriter, r *http.Request, resp *commentsResponse, finished bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if finished {
		w.Header().Set("Cache-Control", finishedCacheControl)
	} else {
		w.Header().Set("Cache-Control", noStoreCacheControl)
	}
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		// 書き始めた後なので、状態は変えられない。接続が切れたときなどに起きる。
		h.logger.WarnContext(r.Context(), "failed to write the jikkyo comments", slog.Any("error", err))
	}
}

func (h *CommentsHandler) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if !abandoned(r.Context(), err) {
		h.logger.ErrorContext(r.Context(), "failed to serve the jikkyo comments", slog.Any("error", err))
	}
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// abandoned は、err が、画面を閉じるなどで要求を取り消したためのものかを返す。取り消しと重なった、ほかの失敗では false にする。
func abandoned(ctx context.Context, err error) bool {
	return errors.Is(ctx.Err(), context.Canceled) && errors.Is(err, context.Canceled)
}
