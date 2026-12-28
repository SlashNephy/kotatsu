package kyusu_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

// readingEncoder は、入力を読み終えてから、プレイリストとセグメントを 1 つずつ書き、止められるまで待つ。
// プレイリストを返した時点で、上流の TS をすべて読み終えている。
type readingEncoder struct{}

func (readingEncoder) Run(ctx context.Context, src io.Reader, _ *kyusu.Preset, _ kyusu.Audio, dir string) error {
	if _, err := io.Copy(io.Discard, src); err != nil {
		return err
	}
	if err := writeFileAtomically(filepath.Join(dir, "segment00000.ts"), []byte{0x47}); err != nil {
		return err
	}
	if err := writeFileAtomically(filepath.Join(dir, kyusu.PlaylistName), []byte(fakePlaylist)); err != nil {
		return err
	}
	<-ctx.Done()

	return ctx.Err()
}

var _ kyusu.Encoder = readingEncoder{}

// TestLiveServesRates は、kyusu が、エンコーダーに流す上流の TS を数えた合計を、セッションの rates で返すことを確認する (設計書 7.3、#2665)。
func TestLiveServesRates(t *testing.T) {
	t.Parallel()

	data := loadTestTS(t)
	f := newLiveFixture(t, &bytesOpener{data: data}, readingEncoder{})

	// セッションがなければ、起動せずに 404 を返す。
	status, _ := f.get(t, livePath+kyusu.RatesName)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Zero(t, f.live.Sessions())

	status, body := f.get(t, livePath+kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, body)
	status, body = f.get(t, livePath+kyusu.RatesName)
	require.Equal(t, http.StatusOK, status, body)
	got := new(stream.RatesSnapshot)
	require.NoError(t, json.Unmarshal([]byte(body), got))
	// 上流の TS のすべてのパケットを、PID の種類ごとに数えている。
	assert.Equal(t, int64(len(data)/ts.PacketSize*ts.PacketSize), got.TotalBytes)
	assert.Positive(t, got.Bytes.Video)
	assert.Positive(t, got.Bytes.Audio)
	assert.Positive(t, got.Bytes.PSI)
	// 放送の時計は、kyusu が TS を受け取った時刻と組にする。
	require.NotNil(t, got.Clock)
	assert.Positive(t, got.Clock.PCR)
	assert.True(t, got.Clock.ReceivedAt.Equal(f.clock.Now()))
	assert.True(t, got.ServerTime.Equal(f.clock.Now()))
	assert.True(t, got.StartedAt.Equal(f.clock.Now()))

	// 画質が違えば別のセッションなので、数えたものを返さない。
	status, _ = f.get(t, kyusu.LivePathPrefix+"3273601024/720p/1/"+kyusu.RatesName)
	assert.Equal(t, http.StatusNotFound, status)

	// rates は、セッションを残さない。セグメントが読まれなくなれば、rates を読んでいても止める。
	f.clock.Advance(kyusu.DefaultIdleTimeout + time.Second)
	status, _ = f.get(t, livePath+kyusu.RatesName)
	require.Equal(t, http.StatusOK, status)
	f.live.Reap(f.clock.Now())
	assert.Zero(t, f.live.Sessions())
	status, _ = f.get(t, livePath+kyusu.RatesName)
	assert.Equal(t, http.StatusNotFound, status)
}

// TestRelayDoesNotRelayRates は、ブラウザが HLS の中継から、kyusu の rates を取得できないことを確認する (#2665)。
func TestRelayDoesNotRelayRates(t *testing.T) {
	t.Parallel()

	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	backend, instance := newFakeKyusu(t, token)
	server := newHLSServer(t, &fakeInstances{instances: []*registry.Instance{instance}}, token)

	assert.Equal(t, http.StatusNotFound, fetch(t, server.URL+"/internal/streams/services/3273601024/hls/720p/1/"+kyusu.RatesName).status)
	assert.Empty(t, backend.requests())
}

// ratesReply は、ratesKyusu が rates に返す応答。snapshot が nil なら、セッションがないときの 404 を返す。
type ratesReply struct {
	snapshot *stream.RatesSnapshot
}

// ratesKyusu は、トークンを確認し、rates に、決まった応答を順に返す kyusu。応答を返し終えたら、最後の応答を返し続ける。
type ratesKyusu struct {
	// gate があれば、応答を 1 つ返すたびに、gate から 1 つ受け取るまで待つ。テストが、応答を 1 つずつ進めるのに使う。
	gate    chan struct{}
	mu      sync.Mutex
	replies []*ratesReply
	paths   []string
}

func (k *ratesKyusu) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if k.gate != nil {
		select {
		case <-k.gate:
		case <-r.Context().Done():
			return
		}
	}
	k.mu.Lock()
	k.paths = append(k.paths, r.URL.Path)
	reply := k.replies[0]
	if len(k.replies) > 1 {
		k.replies = k.replies[1:]
	}
	k.mu.Unlock()
	if reply.snapshot == nil {
		http.Error(w, "the live session is not running", http.StatusNotFound)

		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reply.snapshot); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (k *ratesKyusu) requests() []string {
	k.mu.Lock()
	defer k.mu.Unlock()

	return append([]string{}, k.paths...)
}

// newRatesKyusu は、replies を順に返す ratesKyusu を立て、そのインスタンスを返す。gate が nil でなければ、応答を gate で 1 つずつ進める。
func newRatesKyusu(t *testing.T, token *kyusu.Token, replies []*ratesReply, gate chan struct{}) (*ratesKyusu, *registry.Instance) {
	t.Helper()

	k := &ratesKyusu{gate: gate, mu: sync.Mutex{}, replies: replies, paths: []string{}}
	server := httptest.NewServer(token.Middleware(k))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	require.NoError(t, err)

	return k, &registry.Instance{ID: uuid.New(), Role: kyusuRole, Address: address.Host}
}

// snapshotAt は、started に数え始めてから elapsed たった時点の、映像を video バイト、音声を audio バイト数えた合計を返す。
func snapshotAt(started time.Time, elapsed time.Duration, video, audio, drops int64) *ratesReply {
	return &ratesReply{snapshot: &stream.RatesSnapshot{
		StartedAt: started, Elapsed: elapsed,
		Bytes: stream.KindBytes{Video: video, Audio: audio, Other: 0, PSI: 0, Unknown: 0}, TotalBytes: video + audio,
		Drops: drops, Errors: 0, Scrambled: 0,
		Clock:      &ts.PCRPair{PCR: 100 + elapsed.Seconds(), ReceivedAt: started.Add(elapsed)},
		ServerTime: started.Add(elapsed),
	}}
}

// TestRatesClientWatch は、tenban が、kyusu の数えた合計の差から、内訳を出すことを確認する (設計書 7.5、#2665)。
func TestRatesClientWatch(t *testing.T) {
	t.Parallel()

	first := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	tests := []struct {
		name    string
		replies []*ratesReply
		// want は、replies のそれぞれを受け取った後に送る内訳。何も送らない応答には nil を置く。
		want []*stream.LiveRates
	}{
		{
			name: "consecutive totals of one session",
			replies: []*ratesReply{
				snapshotAt(first, 10*time.Second, 1_000_000, 100_000, 2),
				snapshotAt(first, 11*time.Second, 3_000_000, 125_000, 2),
				snapshotAt(first, 11500*time.Millisecond, 4_000_000, 150_000, 5),
			},
			want: []*stream.LiveRates{
				nil,
				{
					BPS: stream.KindBytes{Video: 16_000_000, Audio: 200_000, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 16_200_000,
					Drops: 2, Errors: 0, Scrambled: 0,
					Clock: &ts.PCRPair{PCR: 111, ReceivedAt: first.Add(11 * time.Second)}, ServerTime: first.Add(11 * time.Second),
				},
				{
					BPS: stream.KindBytes{Video: 16_000_000, Audio: 400_000, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 16_400_000,
					Drops: 5, Errors: 0, Scrambled: 0,
					Clock: &ts.PCRPair{PCR: 111.5, ReceivedAt: first.Add(11500 * time.Millisecond)}, ServerTime: first.Add(11500 * time.Millisecond),
				},
			},
		},
		{
			// セッションがない間は何も送らず、できてから数え始める。
			name: "the session starts after the subscription",
			replies: []*ratesReply{
				{snapshot: nil},
				{snapshot: nil},
				snapshotAt(first, time.Second, 1_000_000, 0, 0),
				snapshotAt(first, 2*time.Second, 2_000_000, 0, 0),
			},
			want: []*stream.LiveRates{nil, nil, nil, {
				BPS: stream.KindBytes{Video: 8_000_000, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 8_000_000,
				Drops: 0, Errors: 0, Scrambled: 0,
				Clock: &ts.PCRPair{PCR: 102, ReceivedAt: first.Add(2 * time.Second)}, ServerTime: first.Add(2 * time.Second),
			}},
		},
		{
			// セッションが替わったら、前のセッションの合計との差は出さず、新しいセッションの最初の合計を起点にする。
			name: "the session is replaced",
			replies: []*ratesReply{
				snapshotAt(first, 100*time.Second, 90_000_000, 0, 7),
				snapshotAt(second, time.Second, 1_000_000, 0, 0),
				snapshotAt(second, 2*time.Second, 3_000_000, 0, 1),
			},
			want: []*stream.LiveRates{nil, nil, {
				BPS: stream.KindBytes{Video: 16_000_000, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 16_000_000,
				Drops: 1, Errors: 0, Scrambled: 0,
				Clock: &ts.PCRPair{PCR: 102, ReceivedAt: second.Add(2 * time.Second)}, ServerTime: second.Add(2 * time.Second),
			}},
		},
		{
			// 止まったセッションの後に、同じセッションの合計が届いても、間の差は出さない。
			name: "the session disappears and comes back",
			replies: []*ratesReply{
				snapshotAt(first, time.Second, 1_000_000, 0, 0),
				{snapshot: nil},
				snapshotAt(first, 3*time.Second, 5_000_000, 0, 0),
				snapshotAt(first, 4*time.Second, 6_000_000, 0, 0),
			},
			want: []*stream.LiveRates{nil, nil, nil, {
				BPS: stream.KindBytes{Video: 8_000_000, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 8_000_000,
				Drops: 0, Errors: 0, Scrambled: 0,
				Clock: &ts.PCRPair{PCR: 104, ReceivedAt: first.Add(4 * time.Second)}, ServerTime: first.Add(4 * time.Second),
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			token, err := kyusu.NewToken(keyMaterial)
			require.NoError(t, err)
			gate := make(chan struct{})
			backend, instance := newRatesKyusu(t, token, tt.replies, gate)
			client := kyusu.NewRatesClient(&fakeInstances{instances: []*registry.Instance{instance}}, token, slog.New(slog.DiscardHandler), time.Millisecond)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			rates, err := client.Watch(ctx, 3273601024, "720p", "1")
			require.NoError(t, err)
			// 応答を 1 つずつ進め、送るはずの内訳を受け取ってから、次の応答に進む。
			for i, want := range tt.want {
				select {
				case gate <- struct{}{}:
				case <-time.After(10 * time.Second):
					require.FailNow(t, "the client did not ask kyusu in time")
				}
				if want == nil {
					continue
				}
				select {
				case got := <-rates:
					assert.Equal(t, want, got, "reply %d", i)
				case <-time.After(10 * time.Second):
					require.FailNow(t, "the rates did not arrive in time")
				}
			}
			// HLS の中継と同じセッションのパスに取りに行く。
			assert.Equal(t, "/internal/kyusu/live/3273601024/720p/1/rates", backend.requests()[0])

			cancel()
			// ctx が終わったら、チャネルを閉じる。何も送らないはずの応答からは、何も送っていない。
			for rate := range rates {
				assert.Fail(t, "unexpected rates", "%+v", rate)
			}
		})
	}
}

// TestRatesClientReadsLiveSession は、tenban が、kyusu のライブ視聴のセッションの rates から、内訳と放送の時計を取得できることを確認する (#2665)。
func TestRatesClientReadsLiveSession(t *testing.T) {
	t.Parallel()

	f := newLiveFixture(t, &bytesOpener{data: loadTestTS(t)}, readingEncoder{})
	address, err := url.Parse(f.server.URL)
	require.NoError(t, err)
	instances := &fakeInstances{instances: []*registry.Instance{{ID: uuid.New(), Role: kyusuRole, Address: address.Host}}}
	client := kyusu.NewRatesClient(instances, f.token, slog.New(slog.DiscardHandler), 10*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// セッションができる前から購読しても、セッションを起動しない。
	rates, err := client.Watch(ctx, 3273601024, "360p", "1")
	require.NoError(t, err)
	select {
	case rate := <-rates:
		require.FailNow(t, "unexpected rates without a session", "%+v", rate)
	case <-time.After(100 * time.Millisecond):
	}
	assert.Zero(t, f.live.Sessions())

	status, body := f.get(t, livePath+kyusu.PlaylistName)
	require.Equal(t, http.StatusOK, status, body)
	select {
	case rate := <-rates:
		// 放送の時計と、数えた時点の時計は、どちらも kyusu の時計のもの。
		require.NotNil(t, rate.Clock)
		assert.Positive(t, rate.Clock.PCR)
		assert.True(t, rate.Clock.ReceivedAt.Equal(f.clock.Now()))
		assert.True(t, rate.ServerTime.Equal(f.clock.Now()))
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the rates did not arrive in time")
	}
}

// TestRatesClientPicksTheRelayedKyusu は、kyusu が複数あるとき、tenban が、HLS をプロキシするのと同じ kyusu から内訳を取得することを確認する (#2665)。
func TestRatesClientPicksTheRelayedKyusu(t *testing.T) {
	t.Parallel()

	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	started := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	replies := func() []*ratesReply {
		return []*ratesReply{snapshotAt(started, time.Second, 1_000_000, 0, 0), snapshotAt(started, 2*time.Second, 2_000_000, 0, 0)}
	}
	first, firstInstance := newRatesKyusu(t, token, replies(), nil)
	second, secondInstance := newRatesKyusu(t, token, replies(), nil)
	instances := &fakeInstances{instances: []*registry.Instance{firstInstance, secondInstance}}
	relay := newHLSServer(t, instances, token)
	client := kyusu.NewRatesClient(instances, token, slog.New(slog.DiscardHandler), 10*time.Millisecond)

	for _, preset := range kyusu.Presets() {
		for _, service := range []int64{3273601024, 3273601025, 3273601026} {
			// cancel の直前に送ったリクエストは、次の組を確認している間に届くことがある。ほかの組のものを数えないよう、組ごとに分けて数える。
			session := "/" + strconv.FormatInt(service, 10) + "/" + preset.Name + "/2/"
			requests := func(suffix string) [2]int {
				count := func(k *ratesKyusu) int {
					return len(slices.DeleteFunc(k.requests(), func(path string) bool {
						return !strings.HasSuffix(path, session+suffix)
					}))
				}

				return [2]int{count(first), count(second)}
			}
			ctx, cancel := context.WithCancel(t.Context())
			rates, err := client.Watch(ctx, service, preset.Name, "2")
			require.NoError(t, err)
			<-rates
			cancel()
			for range rates {
			}
			polled := requests(kyusu.RatesName)
			require.NotEqual(t, polled[0] > 0, polled[1] > 0, "the rates come from a single kyusu")

			segment := "/internal/streams/services/" + strconv.FormatInt(service, 10) + "/hls/" + preset.Name + "/2/segment00000.ts"
			require.Equal(t, http.StatusOK, fetch(t, relay.URL+segment).status)
			relayed := requests("segment00000.ts")
			require.NotEqual(t, relayed[0] > 0, relayed[1] > 0, "the relay reaches a single kyusu")
			assert.Equal(t, polled[0] > 0, relayed[0] > 0, "the relay and the rates reach the same kyusu")
		}
	}
	// サービスと画質の組が違えば、ほかの kyusu も使う。
	assert.NotEmpty(t, first.requests())
	assert.NotEmpty(t, second.requests())
}

// TestRatesClientRejectsUnknownSession は、kyusu のものでない画質と音声を拒否することを確認する。
func TestRatesClientRejectsUnknownSession(t *testing.T) {
	t.Parallel()

	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	client := kyusu.NewRatesClient(&fakeInstances{instances: []*registry.Instance{}}, token, slog.New(slog.DiscardHandler), 0)
	tests := []struct {
		name   string
		preset string
		audio  string
	}{
		{name: "知らない画質", preset: "4320p", audio: "1"},
		{name: "知らない音声", preset: "720p", audio: "3"},
		{name: "パスを含む画質", preset: "720p/1/../..", audio: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := client.Watch(t.Context(), 3273601024, tt.preset, tt.audio)
			assert.ErrorIs(t, err, kyusu.ErrUnknownSession)
		})
	}
}
