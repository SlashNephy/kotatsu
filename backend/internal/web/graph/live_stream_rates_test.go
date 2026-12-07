package graph_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	liveStreamRatesSubscription = `subscription ($service: ID!, $session: LiveStreamSessionInput) {
		liveStreamRates(service: $service, session: $session) { videoBps totalBps drops broadcastClock { pcr receivedAt } serverTime }
	}`
	// fieldPreset と fieldAudio は、LiveStreamSessionInput のフィールドの名前。
	fieldPreset = "preset"
	fieldAudio  = "audio"
)

// countingOpener は、開いた回数を数え、TS を渡し終えたら ctx が終わるまで待つストリームを返す。チューナーサーバーの代わり。
type countingOpener struct {
	data  []byte
	opens atomic.Int32
}

// endlessReader は、r を読み終えたら、done が閉じるまで待つ。
type endlessReader struct {
	r    io.Reader
	done <-chan struct{}
}

func (e *endlessReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err == io.EOF {
		<-e.done
	}

	return n, err
}

func (o *countingOpener) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	o.opens.Add(1)

	return io.NopCloser(&endlessReader{r: bytes.NewReader(o.data), done: ctx.Done()}), nil
}

var _ stream.ServiceOpener = new(countingOpener)

// oneKyusu は、決まった kyusu のインスタンスを返す登録簿。
type oneKyusu struct{ instance *registry.Instance }

func (o *oneKyusu) ListAlive(context.Context, string) ([]*registry.Instance, error) {
	return []*registry.Instance{o.instance}, nil
}

var _ kyusu.Instances = new(oneKyusu)

// liveRatesFixture は、チューナーサーバーの代わりと、ライブ視聴のセッションを 1 つ持つ kyusu の代わりにつないだ GraphQL のサーバー。
type liveRatesFixture struct {
	*fixture

	opener *countingOpener
	// startedAt は、kyusu のセッションが数え始めた時刻。kyusu の時計の時刻。
	startedAt time.Time
	// paths は、kyusu が受けたリクエストのパス。
	paths chan string
}

// newLiveRatesFixture は、liveRatesFixture を返す。kyusu の代わりは、rates を引かれるたびに、1 秒進み、映像を 1 MB 多く数えた合計を返す。
func newLiveRatesFixture(t *testing.T) *liveRatesFixture {
	t.Helper()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	opener := &countingOpener{data: data, opens: atomic.Int32{}}
	token, err := kyusu.NewToken("kotatsu-graph-test-application-key-0123456789")
	require.NoError(t, err)
	startedAt := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	paths := make(chan string, 1000)
	var polls atomic.Int64
	server := httptest.NewServer(token.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case paths <- r.URL.Path:
		default:
		}
		n := polls.Add(1)
		elapsed := time.Duration(n) * time.Second
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(&stream.RatesSnapshot{
			StartedAt: startedAt, Elapsed: elapsed,
			Bytes: stream.KindBytes{Video: n * 1_000_000, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBytes: n * 1_000_000,
			Drops: 3, Errors: 0, Scrambled: 0, Clock: nil, ServerTime: startedAt.Add(elapsed),
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	require.NoError(t, err)
	instances := &oneKyusu{instance: &registry.Instance{ID: uuid.New(), Role: kyusu.Role, Address: address.Host}}
	logger := slog.New(slog.DiscardHandler)
	f := newFixture(t, &graph.Options{
		LiveRates:  stream.NewLiveRatesWatcher(opener, clock.Real{}, 10*time.Millisecond),
		KyusuRates: kyusu.NewRatesClient(instances, token, logger, 10*time.Millisecond),
	})

	return &liveRatesFixture{fixture: f, opener: opener, startedAt: startedAt, paths: paths}
}

// liveRatesEvent は、liveStreamRates の 1 回の通知。
type liveRatesEvent struct {
	LiveStreamRates struct {
		VideoBps   int64     `json:"videoBps"`
		TotalBps   int64     `json:"totalBps"`
		Drops      int64     `json:"drops"`
		ServerTime time.Time `json:"serverTime"`
	} `json:"liveStreamRates"`
}

// TestLiveStreamRatesFromKyusu は、kyusu の経路のセッションを渡した liveStreamRates が、kyusu の数えた内訳を送り、
// チューナーサーバーへのストリームを開かないことを確認する (設計書 7.5、#2665)。
func TestLiveStreamRatesFromKyusu(t *testing.T) {
	t.Parallel()

	f := newLiveRatesFixture(t)
	events := f.subscribeWith(t, liveStreamRatesSubscription, map[string]any{
		varService: graph.GlobalID("Service", "3273601024"), "session": map[string]any{fieldPreset: "720p", fieldAudio: 2},
	})
	for range 3 {
		var event liveRatesEvent
		require.NoError(t, json.Unmarshal(next(t, events), &event))
		// 1 秒に 1 MB なので、8 Mbps。異常の数と時計は、kyusu のものをそのまま送る。
		assert.Equal(t, int64(8_000_000), event.LiveStreamRates.VideoBps)
		assert.Equal(t, int64(8_000_000), event.LiveStreamRates.TotalBps)
		assert.Equal(t, int64(3), event.LiveStreamRates.Drops)
		assert.True(t, event.LiveStreamRates.ServerTime.After(f.startedAt))
		assert.True(t, event.LiveStreamRates.ServerTime.Before(f.startedAt.Add(time.Hour)), "the server time is that of kyusu")
	}
	assert.Equal(t, "/internal/kyusu/live/3273601024/720p/2/rates", <-f.paths)
	assert.Zero(t, f.opener.opens.Load(), "tenban must not open another stream to the tuner server")
}

// TestLiveStreamRatesFromTenban は、セッションを渡さない liveStreamRates が、今までどおり、tenban がストリームを開いて数えることを確認する。
// ブラウザ内での変換の経路と、タイムシフトのバッファの再生で使う。
func TestLiveStreamRatesFromTenban(t *testing.T) {
	t.Parallel()

	f := newLiveRatesFixture(t)
	events := f.subscribe(t, `subscription { liveStreamRates(service: "`+graph.GlobalID("Service", "3273601024")+`") { videoBps totalBps drops serverTime } }`)
	var event liveRatesEvent
	require.NoError(t, json.Unmarshal(next(t, events), &event))
	assert.Equal(t, int32(1), f.opener.opens.Load())
	assert.Empty(t, f.paths, "tenban must not ask kyusu")
}

// TestLiveStreamRatesRejectsUnknownSession は、kyusu のものでない画質と音声のセッションを拒否することを確認する。
func TestLiveStreamRatesRejectsUnknownSession(t *testing.T) {
	t.Parallel()

	f := newLiveRatesFixture(t)
	tests := []struct {
		name    string
		session map[string]any
	}{
		{name: "知らない画質", session: map[string]any{fieldPreset: "4320p", fieldAudio: 1}},
		{name: "知らない音声", session: map[string]any{fieldPreset: "720p", fieldAudio: 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			events := f.subscribeWith(t, liveStreamRatesSubscription, map[string]any{varService: graph.GlobalID("Service", "3273601024"), "session": tt.session})
			assert.Contains(t, string(next(t, events)), codeBadUserInput)
			assert.Zero(t, f.opener.opens.Load())
		})
	}
}
