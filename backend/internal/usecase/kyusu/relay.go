package kyusu

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
)

const (
	// Role は、サーバー側でのトランスコードを受け持つロールの名前。インスタンスの登録簿で、kyusu を検索するのに使う。
	Role = "kyusu"
	// relayTimeout は、kyusu への中継にかける時間の上限。kyusu は、ライブ視聴の最初のセグメントを最大 20 秒、
	// 録画のセグメントを最大 30 秒待つので、それより長くして、kyusu が待ちきれなかった理由を返せるようにする。
	relayTimeout = time.Minute
)

// Instances は、ロールの動いているインスタンスを取得する。*registry.Registry が満たす。
type Instances interface {
	ListAlive(ctx context.Context, role string) ([]*registry.Instance, error)
}

var _ Instances = new(registry.Registry)

// Relay は、tenban で、HLS を受け持つ kyusu にプロキシする (設計書 7.3)。
// ライブ視聴は GET /internal/streams/services/{id}/hls/{preset}/{audio}/{file}、録画は GET /internal/streams/recordings/{id}/hls/{preset}/{audio}/{file}、
// タイムシフトのバッファは GET /internal/streams/timeshift/{id}/hls/{preset}/{audio}/{file}、ライブラリのファイルは
// GET /internal/streams/library/{id}/hls/{preset}/{audio}/{file} で受け付ける。
//
// 同じものを同じ画質と音声で見る視聴者が 1 つのエンコーダーを共有できるよう、(サービスか録画, 画質, 音声) から決まった kyusu にプロキシする。
// kyusu が増えたり減ったりして受け持つ kyusu が変わると、見ている視聴者は新しい kyusu のエンコーダーに移る。
type Relay struct {
	instances Instances
	token     *Token
	client    *http.Client
	logger    *slog.Logger
	// prefix は、kyusu のパスの前置き。canonical は、パスの {id} を確認し、同じものが同じ文字列になるように直す。
	prefix    string
	canonical func(id string) (string, bool)
}

var _ http.Handler = new(Relay)

// NewRelay は、ライブ視聴の HLS をプロキシする Relay を返す。token は、kyusu へのリクエストに付ける。
func NewRelay(instances Instances, token *Token, logger *slog.Logger) *Relay {
	return &Relay{
		instances: instances, token: token, client: &http.Client{Timeout: relayTimeout}, logger: logger,
		prefix: LivePathPrefix,
		canonical: func(id string) (string, bool) {
			serviceID, err := strconv.ParseInt(id, 10, 64)

			return strconv.FormatInt(serviceID, 10), err == nil
		},
	}
}

// NewRecordingRelay は、録画の仮想 HLS をプロキシする Relay を返す。token は、kyusu へのリクエストに付ける。
func NewRecordingRelay(instances Instances, token *Token, logger *slog.Logger) *Relay {
	return &Relay{
		instances: instances, token: token, client: &http.Client{Timeout: relayTimeout}, logger: logger,
		prefix: RecordingPathPrefix,
		canonical: func(id string) (string, bool) {
			recordingID, err := uuid.Parse(id)

			return recordingID.String(), err == nil
		},
	}
}

// NewTimeshiftRelay は、タイムシフトのバッファの仮想 HLS をプロキシする Relay を返す。token は、kyusu へのリクエストに付ける。
func NewTimeshiftRelay(instances Instances, token *Token, logger *slog.Logger) *Relay {
	return &Relay{
		instances: instances, token: token, client: &http.Client{Timeout: relayTimeout}, logger: logger,
		prefix: TimeshiftPathPrefix,
		canonical: func(id string) (string, bool) {
			serviceID, from, ok := ParseTimeshiftID(id)

			return FormatTimeshiftID(serviceID, from), ok
		},
	}
}

// NewLibraryRelay は、ライブラリのファイルの仮想 HLS をプロキシする Relay を返す。token は、kyusu へのリクエストに付ける。
func NewLibraryRelay(instances Instances, token *Token, logger *slog.Logger) *Relay {
	return &Relay{
		instances: instances, token: token, client: &http.Client{Timeout: relayTimeout}, logger: logger,
		prefix: LibraryPathPrefix,
		canonical: func(id string) (string, bool) {
			ref, ok := filelib.DecodeRef(id)

			return ref.Encode(), ok
		},
	}
}

func (h *Relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 書き方の違う同じ ID も、同じ kyusu にプロキシする。
	id, ok := h.canonical(r.PathValue("id"))
	if !ok {
		http.Error(w, "invalid ID", http.StatusBadRequest)

		return
	}
	preset, audio, file := r.PathValue("preset"), r.PathValue("audio"), r.PathValue("file")
	if file == RatesName {
		// 上流の TS を数えた合計は、tenban が kyusu から直接取得する (RatesClient)。ブラウザにはプロキシしない。
		http.NotFound(w, r)

		return
	}
	instances, err := h.instances.ListAlive(r.Context(), Role)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "failed to list kyusu instances", slog.Any("error", err))
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return
	}
	if len(instances) == 0 {
		http.Error(w, "server-side transcoding is not available; no kyusu instance is running", http.StatusServiceUnavailable)

		return
	}
	session := sessionPath(h.prefix, id, preset, audio)
	instance := pick(instances, session)
	// Path は、エスケープする前のパス。String でエスケープする。
	target := &url.URL{Scheme: "http", Host: instance.Address, Path: session + "/" + file}
	if err := h.relay(w, r, target); err != nil && r.Context().Err() == nil {
		h.logger.WarnContext(r.Context(), "failed to relay to kyusu", slog.String("instance", instance.Address), slog.Any("error", err))
	}
}

// relay は、target に GET を送り、状態と本文をそのまま返す。
// 本文の途中で kyusu の応答が切れたら、応答を打ち切り (http.ErrAbortHandler の panic)、クライアントに、読み終えたのではなく切れたと分からせる。
// 普通に返ると、net/http が応答を正しく終わらせ、欠けたセグメントが完全な応答に見える。
func (h *Relay) relay(w http.ResponseWriter, r *http.Request, target *url.URL) error {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return fmt.Errorf("failed to build the request to kyusu: %w", err)
	}
	h.token.Authorize(req)
	resp, err := h.client.Do(req)
	if err != nil {
		http.Error(w, "failed to reach kyusu", http.StatusBadGateway)

		return fmt.Errorf("failed to reach kyusu: %w", err)
	}
	defer resp.Body.Close()
	for _, name := range []string{"Content-Type", "Cache-Control"} {
		if value := resp.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	// クライアントが去ると書き込みに失敗するが、net/http が context を取りやめるのは、その後になることがある。
	// kyusu の応答が切れたかどうかは、読み込みに失敗したかどうかで見分ける。
	body := &trackingReader{reader: resp.Body, err: nil}
	if _, err := io.Copy(w, body); err != nil && body.err != nil && r.Context().Err() == nil {
		h.logger.WarnContext(r.Context(), "the response from kyusu was cut off", slog.String("instance", target.Host), slog.Any("error", body.err))
		panic(http.ErrAbortHandler)
	}

	return nil
}

// trackingReader は、読み込みに失敗したら、そのエラーを err に残す。最後まで読んだとき (io.EOF) は残さない。
type trackingReader struct {
	reader io.Reader
	err    error
}

func (r *trackingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}

	return n, err
}

// sessionPath は、kyusu のセッションのパスを返す。受け持つ kyusu も、これから決める。
// id には、canonical が返した ID を渡す。同じセッションには、どこから引いても同じ文字列を返す。
func sessionPath(prefix, id, preset, audio string) string {
	return prefix + id + "/" + preset + "/" + audio
}

// pick は、key から決まるインスタンスを選ぶ (rendezvous hashing)。インスタンスごとに、key とインスタンスの ID のハッシュを求め、
// 最も大きいものを選ぶ。どの tenban からでも、同じ key には同じインスタンスを選び、インスタンスが増減しても、
// 受け持つ kyusu が変わるのは、増えたインスタンスに移る key と、減ったインスタンスが受け持っていた key だけになる。
func pick(instances []*registry.Instance, key string) *registry.Instance {
	var best *registry.Instance
	var bestScore uint64
	for _, instance := range instances {
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(key + "\n" + instance.ID.String()))
		if score := hash.Sum64(); best == nil || score > bestScore || (score == bestScore && instance.ID.String() < best.ID.String()) {
			best, bestScore = instance, score
		}
	}

	return best
}
