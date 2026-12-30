//go:build tunerserver

package mirakurun_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// このファイルは、実物のチューナーサーバーにクライアントを向けるテスト (#2966、docs/testing.md)。
// 実物が要るので tunerserver のタグを付けたときだけビルドし、scripts/test-tuner-servers.sh から流す。
// 放送波の代わりの TS と番組表は、internal/cmd/fakeantenna が流す。

const (
	realNetworkID = 0x7FE0
	realServiceID = 0x0400
	// realService は、fakeantenna が流すただ 1 つのサービスの、Mirakurun のサービス ID。
	realService int64 = realNetworkID*100_000 + realServiceID
	// realEventID は、fakeantenna の番組表で放送中の番組の EID。
	realEventID = 1

	// realReadyTimeout は、起動したサーバーが番組表を集め終えるまで待つ上限。Mirakurun は、番組を返すまでに 1 分ほどかかる。
	realReadyTimeout = 3 * time.Minute
	// realEventTimeout は、延長が番組表に反映されるまで待つ上限。mirakc は、放送中の番組を 1 分ごとにしか確認しない。
	realEventTimeout = 2 * time.Minute
	// realPollInterval は、状態が変わるのを待つ間に、サーバーに問い合わせる間隔。
	realPollInterval = 500 * time.Millisecond

	tsPacketSize = 188
)

func TestRealServer(t *testing.T) {
	t.Parallel()

	antennaURL := requireEnv(t, "KOTATSU_TEST_ANTENNA_URL")
	tests := []struct {
		kind         mirakurun.ServerKind
		identityKind tunerserver.Kind
		urlEnv       string
	}{
		{mirakurun.ServerKindMirakurun, tunerserver.KindMirakurun, "KOTATSU_TEST_MIRAKURUN_URL"},
		{mirakurun.ServerKindMirakc, tunerserver.KindMirakc, "KOTATSU_TEST_MIRAKC_URL"},
		{mirakurun.ServerKindMahiron, tunerserver.KindMahiron, "KOTATSU_TEST_MAHIRON_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.kind.String(), func(t *testing.T) {
			t.Parallel()

			client, err := mirakurun.New(&mirakurun.Options{URL: requireEnv(t, tt.urlEnv)})
			require.NoError(t, err)
			waitForPrograms(t, client)

			// 延長は番組表を変えるので、最後に確認する。
			testRealIdentity(t, client, tt.identityKind)
			testRealServices(t, client)
			testRealPrograms(t, client)
			testRealStream(t, client)
			testRealPriorityChange(t, client, tt.identityKind == tunerserver.KindMahiron)
			testRealExtension(t, client, antennaURL+"/"+tt.kind.String()+"/extend")
		})
	}
}

func testRealIdentity(t *testing.T, client *mirakurun.Client, want tunerserver.Kind) {
	t.Helper()

	identity, err := client.Identify(t.Context())
	require.NoError(t, err)
	assert.Equal(t, want, identity.Kind)
	assert.NotEmpty(t, identity.Version)

	date, err := client.ServerDate(t.Context())
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), date, 5*time.Second)
}

func testRealServices(t *testing.T, client *mirakurun.Client) {
	t.Helper()

	channels, err := client.Channels(t.Context())
	require.NoError(t, err)
	require.Len(t, channels, 1)
	assert.Equal(t, "GR", channels[0].Type)
	assert.Equal(t, "27", channels[0].Channel)

	services, err := client.Services(t.Context())
	require.NoError(t, err)
	require.Len(t, services, 1)
	service := services[0]
	assert.Equal(t, realService, service.ID)
	assert.Equal(t, realNetworkID, service.NetworkID)
	assert.Equal(t, realServiceID, service.ServiceID)
	assert.Equal(t, "こたつテスト", service.Name)
	assert.Equal(t, 1, service.Type)
	assert.Equal(t, new(1), service.RemoteControlKeyID)
	assert.Equal(t, &tunerserver.ChannelRef{Type: "GR", Channel: "27"}, service.Channel)
}

func testRealPrograms(t *testing.T, client *mirakurun.Client) {
	t.Helper()

	query := &tunerserver.ProgramsQuery{NetworkID: realNetworkID, ServiceID: realServiceID, EventID: realEventID}
	programs, err := client.Programs(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, programs, 1)
	program := programs[0]
	assert.Equal(t, realService*100_000+realEventID, program.ID)
	assert.Equal(t, realNetworkID, program.NetworkID)
	assert.Equal(t, realServiceID, program.ServiceID)
	assert.Equal(t, "一番目の番組", program.Name)
	assert.Equal(t, "合成した映像と音声です。", program.Description)
	assert.True(t, program.IsFree)
	assert.Equal(t, time.Hour.Milliseconds(), program.Duration)
	now := time.Now().UnixMilli()
	assert.LessOrEqual(t, program.StartAt, now)
	assert.Greater(t, program.StartAt+program.Duration, now)
	require.Len(t, program.Genres, 1)
	assert.Equal(t, 7, program.Genres[0].Lv1)
	assert.Equal(t, 0, program.Genres[0].Lv2)
}

func testRealStream(t *testing.T, client *mirakurun.Client) {
	t.Helper()

	const priority = 2
	stream, err := client.OpenServiceStream(t.Context(), realService, &tunerserver.StreamOptions{Decode: true, Priority: priority})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })

	packets := make([]byte, 1000*tsPacketSize)
	_, err = io.ReadFull(stream, packets)
	require.NoError(t, err)
	for i := 0; i < len(packets); i += tsPacketSize {
		require.Equal(t, byte(0x47), packets[i], "packet %d", i/tsPacketSize)
	}

	identifier, ok := stream.(tunerserver.TunerUserIdentifier)
	require.True(t, ok)
	require.NotEmpty(t, identifier.TunerUserID())
	users, err := tunerUsers(t.Context(), client)
	require.NoError(t, err)
	require.Contains(t, users, identifier.TunerUserID())
	assert.Equal(t, priority, users[identifier.TunerUserID()].Priority)

	// 接続を閉じたら、チューナーの利用者から消える。
	require.NoError(t, stream.Close())
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		remaining, err := tunerUsers(t.Context(), client)
		require.NoError(c, err)
		require.NotContains(c, remaining, identifier.TunerUserID())
	}, 10*time.Second, realPollInterval)

	_, err = client.OpenServiceStream(t.Context(), realService+1, nil)
	require.ErrorIs(t, err, tunerserver.ErrNotFound)
}

// testRealPriorityChange は、開いているストリームの優先度を、開き直さずに変えられることを確認する (設計書 3.1、#2753)。
// supported でないサーバーには、変える要求を送らず、変えられないことを返す。
func testRealPriorityChange(t *testing.T, client *mirakurun.Client, supported bool) {
	t.Helper()

	const before, after = 1, 3
	stream, err := client.OpenServiceStream(t.Context(), realService, &tunerserver.StreamOptions{Decode: true, Priority: before})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	identifier, ok := stream.(tunerserver.TunerUserIdentifier)
	require.True(t, ok)
	userID := identifier.TunerUserID()
	require.NotEmpty(t, userID)

	want := before
	err = client.ChangeStreamPriority(t.Context(), userID, after)
	if supported {
		require.NoError(t, err)
		want = after
	} else {
		require.ErrorIs(t, err, tunerserver.ErrPriorityChangeUnsupported)
		// 要求を送って拒否されたときも同じエラーになるので、サーバーの応答によるエラーでないことも確認する。
		var response *mirakurun.APIError
		require.NotErrorAs(t, err, &response)
	}
	users, err := tunerUsers(t.Context(), client)
	require.NoError(t, err)
	require.Contains(t, users, userID)
	assert.Equal(t, want, users[userID].Priority)

	// 変えた後も、同じストリームが流れ続ける。
	_, err = io.ReadFull(stream, make([]byte, 1000*tsPacketSize))
	require.NoError(t, err)
	require.NoError(t, stream.Close())
}

// testRealExtension は、放送中の番組が延びたら、イベントが届き、それを受けて取得し直した番組も延びていることを確認する (設計書 3.3)。
func testRealExtension(t *testing.T, client *mirakurun.Client, extendURL string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), realEventTimeout)
	defer cancel()

	// 録画と同じく、サービスストリームを受信しながら待つ。Mirakurun は、流れている TS の EIT から番組を更新する。
	stream, err := client.OpenServiceStream(ctx, realService, nil)
	require.NoError(t, err)
	readPresentFollowing(t, stream)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(io.Discard, stream)
	}()
	t.Cleanup(func() {
		_ = stream.Close()
		<-drained
	})
	events, err := client.OpenEvents(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = events.Close() })

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, extendURL, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var extended struct {
		Duration time.Duration `json:"duration"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&extended))
	require.Greater(t, extended.Duration, time.Hour)

	// 番組表を集め終えたときなど、延長と関係のない番組のイベントも届くので、延長が見えるまで読み続ける。
	started := time.Now()
	for {
		event, err := events.Next()
		require.NoError(t, err, "the extension did not arrive as an event")
		if event.ServiceID != realService {
			continue
		}
		if program := airingProgram(ctx, t, client); program != nil && program.Duration == extended.Duration.Milliseconds() {
			t.Logf("the extension arrived in %s", time.Since(started).Round(100*time.Millisecond))

			return
		}
	}
}

// readPresentFollowing は、放送中と次の番組のセクションが 2 回ずつ届くまで、ストリームを読む。
// Mirakurun は、開いたストリームで最初に読んだ EIT では登録済みの番組の長さを変えず、その後に EIT のバージョンが変わったときに変える。
// 開いてすぐ延長すると、延長した後の EIT が最初の EIT になることがあり、そのときは延長が反映されない (4.3.0 で確認)。
func readPresentFollowing(t *testing.T, stream io.Reader) {
	t.Helper()

	analyzer := ts.NewAnalyzer(nil)
	buf := make([]byte, 100*tsPacketSize)
	for {
		n, err := io.ReadFull(stream, buf)
		require.NoError(t, err, "EIT[p/f] did not arrive")
		_, err = analyzer.Write(buf[:n])
		require.NoError(t, err)
		if pf := analyzer.PresentFollowing(realServiceID); pf != nil && pf.PresentSeen && pf.FollowingSeen && pf.Sections >= 4 {
			return
		}
	}
}

// waitForPrograms は、サーバーが放送中の番組を返すまで待つ。
func waitForPrograms(t *testing.T, client *mirakurun.Client) {
	t.Helper()

	started := time.Now()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		programs, err := client.Programs(t.Context(), &tunerserver.ProgramsQuery{NetworkID: realNetworkID, ServiceID: realServiceID, EventID: realEventID})
		require.NoError(c, err)
		require.NotEmpty(c, programs)
	}, realReadyTimeout, realPollInterval)
	t.Logf("the programs were ready in %s", time.Since(started).Round(100*time.Millisecond))
}

// airingProgram は、放送中の番組を返す。/api/onair を持つサーバー (mirakc) では、延長が /api/programs に反映されないので、
// EPG の同期と同じく /api/onair の番組を優先する (設計書 5.1)。
func airingProgram(ctx context.Context, t *testing.T, client *mirakurun.Client) *tunerserver.Program {
	t.Helper()

	onAir, err := client.OnAirPrograms(ctx)
	require.NoError(t, err)
	for _, o := range onAir {
		if o.ServiceID == realService && o.Current != nil {
			assert.Equal(t, realEventID, o.Current.EventID)

			return o.Current
		}
	}
	programs, err := client.Programs(ctx, &tunerserver.ProgramsQuery{NetworkID: realNetworkID, ServiceID: realServiceID, EventID: realEventID})
	require.NoError(t, err)
	if len(programs) == 0 {
		return nil
	}

	return programs[0]
}

// tunerUsers は、チューナーの利用者を ID ごとに返す。
func tunerUsers(ctx context.Context, client *mirakurun.Client) (map[string]*tunerserver.TunerUser, error) {
	tuners, err := client.Tuners(ctx)
	if err != nil {
		return nil, err
	}
	users := map[string]*tunerserver.TunerUser{}
	for _, tuner := range tuners {
		for _, user := range tuner.Users {
			users[user.ID] = user
		}
	}

	return users, nil
}

// requireEnv は、環境変数の値を返す。接続先がないまま通ったことにならないよう、なければ飛ばさずに失敗にする。
func requireEnv(t *testing.T, key string) string {
	t.Helper()

	value := os.Getenv(key)
	require.NotEmpty(t, value, "%s must be set; run scripts/test-tuner-servers.sh", key)

	return value
}
