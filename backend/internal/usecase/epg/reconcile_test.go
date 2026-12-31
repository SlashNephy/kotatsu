package epg_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/lease"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
)

const (
	// newsName は、局が差し替えた番組の番組名。
	newsName = "ニュース"
	// fixtureServices と fixturePrograms は、faketuner.DefaultOptions のサービスと番組の数。
	fixtureServices = 5
	fixturePrograms = fixtureServices * 14
	// grNetworkID と grServiceID は、DefaultOptions の最初のサービス (GR 27 の「こたつテスト1」)。
	grNetworkID = 0x7FE0
	grServiceID = 0x0400
)

// testNow は、番組の境目から 10 分過ぎた時刻。DefaultOptions は、境目の 1 時間前 (11:00) から 30 分ごとに番組を並べる。
// eventId 1 と 2 は放送が終わり、3 は放送中で、4 以降はこれから放送される。
func testNow() time.Time {
	return time.Date(2026, 10, 10, 12, 10, 0, 0, time.UTC)
}

type fixture struct {
	pool       *pgxpool.Pool
	fake       *faketuner.Server
	client     *mirakurun.Client
	clock      *clocktest.Fake
	reconciler *epg.Reconciler
}

func newFixture(t *testing.T, guard epg.Guard) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	fake := faketuner.New(faketuner.DefaultOptions(testNow(), nil))
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)

	if guard == nil {
		guard = func(context.Context, pgx.Tx) error { return nil }
	}

	clk := clocktest.NewFake(testNow())

	return &fixture{
		pool:       pool,
		fake:       fake,
		client:     client,
		clock:      clk,
		reconciler: epg.NewReconciler(pool, client, clk, guard),
	}
}

func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), query, args...).Scan(&n))

	return n
}

func programID(eventID int) int64 {
	return faketuner.ProgramID(grNetworkID, grServiceID, eventID)
}

// programStart は、DefaultOptions の eventId の番組の開始時刻を返す。eventId 1 は 11:00 に始まる。
func programStart(eventID int) time.Time {
	return time.Date(2026, 10, 10, 11, 0, 0, 0, time.UTC).Add(time.Duration(eventID-1) * 30 * time.Minute)
}

func serviceID() int64 {
	return faketuner.ServiceItemID(grNetworkID, grServiceID)
}

func TestSyncAllInsertsEverythingFirst(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	assert.Equal(t, fixtureServices, result.ServicesUpserted)
	assert.Equal(t, fixturePrograms, result.ProgramsUpserted)
	assert.Zero(t, result.ProgramsDeleted)
	assert.Positive(t, result.Version)
	assert.Equal(t, fixturePrograms, f.count(t, "SELECT count(*) FROM programs"))
	// 種別の既定値は、同期で見つけた種別についてだけ足す。
	assert.Equal(t, 2, f.count(t, "SELECT count(*) FROM channel_types WHERE (type, display_name, sort_order) IN (('GR', '地上波', 10), ('BS', 'BS', 20))"))
	// 検索用のカラムは NFKC で正規化する。
	assert.Equal(t, fixtureServices, f.count(t, "SELECT count(*) FROM services WHERE name_normalized = normalize(name, NFKC)"))
	// 詳細も、照合のために正規化して持つ (#530)。
	assert.Equal(t, fixturePrograms, f.count(t, "SELECT count(*) FROM programs WHERE extended_normalized IS NOT NULL"))
	// 変更の記録は、変わったサービスごとに 1 行。
	assert.Equal(t, fixtureServices, f.count(t, "SELECT count(*) FROM epg_changes WHERE version = $1", result.Version))
}

func TestSyncAllWithoutChangesDoesNotNotify(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, Version: 0}, result)
}

// TestSyncAllReflectsChangesWithoutEvents は、イベントで届かない変更も、全量の照合で反映することを確認する (設計書 3.3)。
func TestSyncAllReflectsChangesWithoutEvents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change は、上流の EPG を変える。
		change      func(t *testing.T, fake *faketuner.Server)
		want        *epg.Result
		wantProgram func(t *testing.T, f *fixture)
		// wantRange は、変更の記録に残る時間帯。
		wantStart time.Time
		wantEnd   time.Time
	}{
		{
			name: "future program removed by GC is deleted",
			change: func(t *testing.T, fake *faketuner.Server) {
				t.Helper()
				require.NoError(t, fake.ForgetProgram(programID(5)))
			},
			want: &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 1},
			wantProgram: func(t *testing.T, f *fixture) {
				t.Helper()
				assert.Zero(t, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 5", serviceID()))
			},
			wantStart: programStart(5),
			wantEnd:   programStart(6),
		},
		{
			// 放送中の番組は、消えた時刻に終わったものとし、アーカイブへ移すまで残す。
			name: "program on air ends and is kept until archived",
			change: func(t *testing.T, fake *faketuner.Server) {
				t.Helper()
				require.NoError(t, fake.ForgetProgram(programID(3)))
			},
			want: &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, ProgramsEnded: 1},
			wantProgram: func(t *testing.T, f *fixture) {
				t.Helper()
				assert.Equal(t, 1, f.count(t,
					"SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 3 AND end_at = $2", serviceID(), testNow()))
			},
			wantStart: programStart(3),
			wantEnd:   programStart(4),
		},
		{
			name: "rescheduled program is updated in place",
			change: func(t *testing.T, fake *faketuner.Server) {
				t.Helper()
				require.NoError(t, fake.RescheduleProgram(programID(6), testNow().Add(3*time.Hour), time.Hour))
			},
			want: &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 1, ProgramsDeleted: 0},
			wantProgram: func(t *testing.T, f *fixture) {
				t.Helper()
				assert.Equal(t, 1, f.count(t,
					"SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 6 AND start_at = $2 AND end_at = $3",
					serviceID(), testNow().Add(3*time.Hour), testNow().Add(4*time.Hour)))
			},
			// 変更の前 (13:30 からの 30 分) と後 (15:10 からの 1 時間) の両方を含む。
			wantStart: programStart(6),
			wantEnd:   testNow().Add(4 * time.Hour),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			tt.change(t, f.fake)

			result, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			tt.want.Version = result.Version
			assert.Equal(t, tt.want, result)
			tt.wantProgram(t, f)
			if tt.wantStart.IsZero() {
				assert.Zero(t, result.Version, "nothing changed, so it must not notify")

				return
			}
			assert.Equal(t, 1, f.count(t,
				"SELECT count(*) FROM epg_changes WHERE version = $1 AND service_id = $2 AND start_at = $3 AND end_at = $4",
				result.Version, serviceID(), tt.wantStart, tt.wantEnd))
		})
	}
}

// TestSyncAllStoresProgramAudios は、番組の音声の構成を保存し、変わらなければ書き直さないことを確認する (#284)。
func TestSyncAllStoresProgramAudios(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	require.NoError(t, f.fake.ChangeProgramAudios(programID(6), []*faketuner.Audio{
		{ComponentType: 3, ComponentTag: new(16), IsMain: true, SamplingRate: 48000, Langs: []string{"jpn"}},
		{ComponentType: 3, ComponentTag: new(17), IsMain: false, SamplingRate: 48000, Langs: []string{"eng"}},
	}))

	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, result.ProgramsUpserted)
	var languages []string
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT ARRAY(SELECT a->'langs'->>0 FROM jsonb_array_elements(audios) a) FROM programs WHERE service_id = $1 AND event_id = 6",
		serviceID()).Scan(&languages))
	assert.Equal(t, []string{"jpn", "eng"}, languages)

	// 音声の構成を DB から読み直しても、上流と同じとみなす。
	result, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, Version: 0}, result)
}

// TestSyncAllStoresProgramVideoResolution は、番組の映像の解像度を保存し、変わらなければ書き直さないことを確認する (#806)。
// BS4K と 8K の番組を見分けるのに使う。
func TestSyncAllStoresProgramVideoResolution(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	resolution := func() *string {
		var got *string
		require.NoError(t, f.pool.QueryRow(t.Context(),
			"SELECT video_resolution FROM programs WHERE service_id = $1 AND event_id = 6", serviceID()).Scan(&got))

		return got
	}
	assert.Equal(t, new("1080i"), resolution())

	// Mahiron は BS4K の番組の type を mpeg2 と返すので、解像度だけを持つ。
	require.NoError(t, f.fake.ChangeProgramVideo(programID(6), &faketuner.Video{Type: "mpeg2", Resolution: "2160p"}))
	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, result.ProgramsUpserted)
	assert.Equal(t, new("2160p"), resolution())

	// 解像度を DB から読み直しても、上流と同じとみなす。
	result, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, Version: 0}, result)

	// 上流が映像を返さなくなったら、分からないものとして NULL にする。
	require.NoError(t, f.fake.ChangeProgramVideo(programID(6), nil))
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Nil(t, resolution())
}

// TestSyncAllStoresProgramSeries は、シリーズの記述子の話数と再放送のマークを保存し、変わらなければ書き直さないことを確認する (#1311)。
// 話数が 0 の記述子 (どの値も 0 にして送る局がある) は、ないものとする。
func TestSyncAllStoresProgramSeries(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	series := func() (*int32, *bool) {
		var episode *int32
		var repeat *bool
		require.NoError(t, f.pool.QueryRow(t.Context(),
			"SELECT series_episode, series_repeat FROM programs WHERE service_id = $1 AND event_id = 6", serviceID()).Scan(&episode, &repeat))

		return episode, repeat
	}
	require.NoError(t, f.fake.ChangeProgramSeries(programID(6), &faketuner.Series{
		ID: 1, Repeat: 1, Pattern: 0, ExpiresAt: 0, Episode: 5, LastEpisode: 12, Name: "シリーズ",
	}))
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	episode, repeat := series()
	assert.Equal(t, new(int32(5)), episode)
	assert.Equal(t, new(true), repeat)

	// DB から読み直しても、上流と同じとみなす。
	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, Version: 0}, result)

	require.NoError(t, f.fake.ChangeProgramSeries(programID(6), &faketuner.Series{
		ID: 0, Repeat: 0, Pattern: 0, ExpiresAt: 0, Episode: 0, LastEpisode: 0, Name: "",
	}))
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	episode, repeat = series()
	assert.Nil(t, episode)
	assert.Nil(t, repeat)
}

// TestSyncAllKeepsAdministratorSettings は、管理者が画面から変えた値を同期が上書きしないことを確認する。
func TestSyncAllKeepsAdministratorSettings(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE channel_types SET display_name = 'テレビ', sort_order = 1 WHERE type = 'GR'")
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE services SET hidden = true, sort_order = 5, name = '古い名前' WHERE id = $1", serviceID())
	require.NoError(t, err)

	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	// サービス名は上流の値に戻すが、非表示のマークと並び順は残す。
	assert.Equal(t, 1, result.ServicesUpserted)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM channel_types WHERE type = 'GR' AND display_name = 'テレビ' AND sort_order = 1"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM services WHERE id = $1 AND hidden AND sort_order = 5 AND name = 'こたつテスト1'", serviceID()))
}

func TestSyncServicesOnlyTouchesGivenServices(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	other := faketuner.ProgramID(grNetworkID+1, 0x0408, 5)
	require.NoError(t, f.fake.ForgetProgram(programID(5)))
	require.NoError(t, f.fake.ForgetProgram(other))
	require.NoError(t, f.fake.ExtendProgram(programID(4), 15*time.Minute))

	// 同じサービスを重ねて指定しても、1 回だけ照合する。DB に無いサービスは飛ばす。
	result, err := f.reconciler.SyncServices(t.Context(), []int64{serviceID(), faketuner.ServiceItemID(1, 1), serviceID()})
	require.NoError(t, err)
	assert.Equal(t, 1, result.ProgramsUpserted)
	assert.Equal(t, 1, result.ProgramsDeleted)
	// 指定しなかったサービスの番組は、上流から消えていても残す。
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE mirakurun_id = $1", other))
}

// TestSyncRejectsWritesFromOldLeader は、リーダーでなくなった neko の同期が DB を書き換えないことを確認する (設計書 1.4)。
func TestSyncRejectsWritesFromOldLeader(t *testing.T) {
	t.Parallel()

	var manager *lease.Manager
	var generation int64
	f := newFixture(t, func(ctx context.Context, tx pgx.Tx) error {
		return manager.Guard(ctx, tx, generation)
	})
	clk := clocktest.NewFake(testNow())
	manager = lease.NewManager(f.pool, clk, "neko", [16]byte{1}, 15*time.Second)
	var acquired bool
	var err error
	generation, acquired, err = manager.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, acquired)

	// 別のインスタンスがリースを奪い、世代が進む。
	clk.Advance(time.Minute)
	other := lease.NewManager(f.pool, clk, "neko", [16]byte{2}, 15*time.Second)
	_, acquired, err = other.TryAcquire(t.Context())
	require.NoError(t, err)
	require.True(t, acquired)

	_, err = f.reconciler.SyncAll(t.Context())
	require.ErrorIs(t, err, lease.ErrLost, domain.InvariantStaleGenerationRejected)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM programs"), domain.InvariantStaleGenerationRejected)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM services"), domain.InvariantStaleGenerationRejected)
}

// TestSyncAllMarksUndecidedEnd は、終了時刻が未定の番組を、上流ごとの表し方によらず未定として記録することを確認する。
// 長さは、Mirakurun が 1 ミリ秒、Mahiron が 0 で返す (#23 の実測)。
func TestSyncAllMarksUndecidedEnd(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		duration      int64
		wantUndecided bool
	}{
		{name: "Mirakurun returns 1 ms", duration: 1, wantUndecided: true},
		{name: "Mahiron returns 0", duration: 0, wantUndecided: true},
		{name: "decided end", duration: int64(time.Hour / time.Millisecond), wantUndecided: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.fake.AddProgram(&faketuner.Program{
				ID: programID(200), EventID: 200, ServiceID: grServiceID, NetworkID: grNetworkID,
				StartAt: testNow().Add(-time.Hour).UnixMilli(), Duration: tt.duration,
				IsFree: true, Name: "延長中の番組", Description: "",
			})
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)

			assert.Equal(t, 1, f.count(t,
				"SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 200 AND end_undecided = $2",
				serviceID(), tt.wantUndecided))
		})
	}
}

// TestSyncSkipsArchivablePrograms は、アーカイブへ移す時期を過ぎた番組を、上流が返しても programs に足さず、
// programs に残っていても消さない (Archiver に移させる) ことを確認する。
func TestSyncSkipsArchivablePrograms(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	add := func(eventID int, ago time.Duration) {
		f.fake.AddProgram(&faketuner.Program{
			ID: programID(eventID), EventID: eventID, ServiceID: grServiceID, NetworkID: grNetworkID,
			StartAt: testNow().Add(-ago).UnixMilli(), Duration: int64(time.Hour / time.Millisecond),
			IsFree: true, Name: "終わった番組", Description: "",
		})
	}
	// 3 日前に終わった番組は、上流が返しても足さない。猶予 (24 時間) の内に終わった番組は足す。
	add(300, 3*24*time.Hour)
	add(301, 2*time.Hour)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	countOf := func(eventID int) int {
		return f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID(), eventID)
	}
	assert.Equal(t, 0, countOf(300))
	assert.Equal(t, 1, countOf(301))

	// programs に残っている、移す時期を過ぎた番組は、上流から消えても消さない。
	_, err = f.pool.Exec(t.Context(), `UPDATE programs SET start_at = start_at - interval '2 days', end_at = end_at - interval '2 days'
		WHERE service_id = $1 AND event_id = 301`, serviceID())
	require.NoError(t, err)
	require.NoError(t, f.fake.ForgetProgram(programID(301)))
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, countOf(301))
}

// onAirUpstream は、faketuner の番組表に、mirakc の /api/onair の代わりの放送中と次の番組を足した上流。
type onAirUpstream struct {
	*mirakurun.Client

	onair []*tunerserver.OnAirProgram
}

var _ epg.Upstream = new(onAirUpstream)

func (u *onAirUpstream) OnAirPrograms(context.Context) ([]*tunerserver.OnAirProgram, error) {
	return u.onair, nil
}

// TestSyncReflectsOnAirPrograms は、番組表 (EIT[schedule]) に、放送中と次の番組 (EIT[p/f]) を重ねて反映することを確認する (設計書 5.1)。
// mirakc の /api/programs は、延長や繰り上げを、番組表を再取得するまで反映しない。
func TestSyncReflectsOnAirPrograms(t *testing.T) {
	t.Parallel()

	// 放送中の eventId 3 が延長して終了時刻が未定になり、その後に、番組表にない eventId 900 が差し込まれた。
	extended := &tunerserver.Program{
		ID: programID(3), EventID: 3, ServiceID: grServiceID, NetworkID: grNetworkID,
		StartAt: programStart(3).UnixMilli(), Duration: 1, IsFree: true, Name: "終了時刻が未定の中継",
	}
	inserted := &tunerserver.Program{
		ID: programID(900), EventID: 900, ServiceID: grServiceID, NetworkID: grNetworkID,
		StartAt: programStart(4).UnixMilli(), Duration: int64(5 * time.Minute / time.Millisecond), IsFree: true, Name: "差し込まれた番組",
	}
	// 同期しないサービス (別のチャンネル) の放送中の番組は、SyncServices では反映しない。
	// 同じチャンネルのサービスは、イベント共有を補うためにまとめて照合するので、別のチャンネルにする (#1024)。
	otherService := faketuner.ServiceItemID(grNetworkID+1, 0x0408)
	other := &tunerserver.Program{
		ID: faketuner.ProgramID(grNetworkID+1, 0x0408, 901), EventID: 901, ServiceID: 0x0408, NetworkID: grNetworkID + 1,
		StartAt: programStart(3).UnixMilli(), Duration: 1, IsFree: true, Name: "ほかのサービスの番組",
	}

	tests := []struct {
		name      string
		sync      func(t *testing.T, r *epg.Reconciler)
		wantOther int
	}{
		{
			name: "SyncAll",
			sync: func(t *testing.T, r *epg.Reconciler) {
				t.Helper()
				_, err := r.SyncAll(t.Context())
				require.NoError(t, err)
			},
			wantOther: 1,
		},
		{
			name: "SyncServices",
			sync: func(t *testing.T, r *epg.Reconciler) {
				t.Helper()
				_, err := r.SyncServices(t.Context(), []int64{serviceID()})
				require.NoError(t, err)
			},
			wantOther: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			// サービスと番組表を先に入れておく。
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)

			upstream := &onAirUpstream{Client: f.client, onair: []*tunerserver.OnAirProgram{
				{ServiceID: serviceID(), Current: extended, Next: inserted},
				{ServiceID: otherService, Current: other, Next: nil},
			}}
			tt.sync(t, epg.NewReconciler(f.pool, upstream, clocktest.NewFake(testNow()), func(context.Context, pgx.Tx) error { return nil }))

			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 3 AND end_undecided", serviceID()))
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 900", serviceID()))
			assert.Equal(t, tt.wantOther, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 901", otherService))
		})
	}
}

// TestSyncServicesKeepsOnAirProgramsOfOtherServices は、上流が番組の絞り込みを無視してすべての番組を返しても (mirakc)、
// SyncServices が、指定していないサービスの延長した番組を、番組表 (EIT[schedule]) の時刻に戻さないことを確認する (設計書 3.3)。
func TestSyncServicesKeepsOnAirProgramsOfOtherServices(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.RawQuery = ""
		f.fake.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)

	otherService := faketuner.ServiceItemID(grNetworkID+1, 0x0408)
	extendedEnd := programStart(4).Add(15 * time.Minute)
	upstream := &onAirUpstream{Client: client, onair: []*tunerserver.OnAirProgram{{
		ServiceID: otherService,
		Current: &tunerserver.Program{
			ID: faketuner.ProgramID(grNetworkID+1, 0x0408, 3), EventID: 3, ServiceID: 0x0408, NetworkID: grNetworkID + 1,
			StartAt: programStart(3).UnixMilli(), Duration: extendedEnd.Sub(programStart(3)).Milliseconds(), IsFree: true, Name: "延長した番組",
		},
		Next: nil,
	}}}
	reconciler := epg.NewReconciler(f.pool, upstream, clocktest.NewFake(testNow()), func(context.Context, pgx.Tx) error { return nil })
	_, err = reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	result, err := reconciler.SyncServices(t.Context(), []int64{serviceID()})
	require.NoError(t, err)

	assert.Equal(t, 0, result.ProgramsUpserted)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 3 AND end_at = $2", otherService, extendedEnd))
}

// extraServiceUpstream は、faketuner のサービスに、サービスを足した上流。
type extraServiceUpstream struct {
	*mirakurun.Client

	extra []*tunerserver.Service
}

var _ epg.Upstream = new(extraServiceUpstream)

func (u *extraServiceUpstream) Services(ctx context.Context) ([]*tunerserver.Service, error) {
	services, err := u.Client.Services(ctx)
	if err != nil {
		return nil, err
	}

	return append(services, u.extra...), nil
}

// TestSyncSkipsNonMediaServices は、映像も音声も流さないサービスとその番組を取り込まず、
// すでに DB にあるそのようなサービスの番組も、消さずに残すことを確認する。
func TestSyncSkipsNonMediaServices(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	services, err := f.client.Services(t.Context())
	require.NoError(t, err)
	dataServiceID := grServiceID + 0x40
	data := &tunerserver.Service{
		ID: faketuner.ServiceItemID(grNetworkID, dataServiceID), ServiceID: dataServiceID, NetworkID: grNetworkID,
		Name: "データ放送", Type: 0xC0, LogoID: nil, RemoteControlKeyID: nil, Channel: services[0].Channel,
	}
	f.fake.AddProgram(&faketuner.Program{
		ID: faketuner.ProgramID(grNetworkID, dataServiceID, 500), EventID: 500, ServiceID: dataServiceID, NetworkID: grNetworkID,
		StartAt: testNow().Add(time.Hour).UnixMilli(), Duration: int64(time.Hour / time.Millisecond),
		IsFree: true, Name: "データ放送の番組", Description: "",
	})
	reconciler := epg.NewReconciler(f.pool, &extraServiceUpstream{Client: f.client, extra: []*tunerserver.Service{data}}, clocktest.NewFake(testNow()),
		func(context.Context, pgx.Tx) error { return nil })
	_, err = reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM services WHERE id = $1", data.ID))
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1", data.ID))

	// 取り込みをやめる前に入ったサービスと番組は、同期しても消さない。
	_, err = f.pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel,
		remote_control_key_id, logo_id, created_at, updated_at)
		SELECT $1, network_id, $2, 'データ放送', 'データ放送', 192, channel_type, channel, remote_control_key_id, logo_id, created_at, updated_at
		FROM services LIMIT 1`, data.ID, dataServiceID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
		name, description, name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at)
		SELECT $1, 501, 0, start_at, end_at, false, true, 'データ放送の番組', '', 'データ放送の番組', '', '{}', '[]', '[]', created_at, updated_at
		FROM programs WHERE end_at > $2 LIMIT 1`, data.ID, testNow())
	require.NoError(t, err)
	_, err = reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	_, err = reconciler.SyncServices(t.Context(), []int64{data.ID})
	require.NoError(t, err)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 501", data.ID))
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 500", data.ID))
}

// TestSyncAllSkipsProgramsOfServicesWithoutChannel は、上流がチャンネルのない新しいサービスとその番組を返しても、
// その番組を取り込まず、ほかのサービスと番組を同期することを確認する (#2306)。
// サービスは取り込まないのに番組を通すと、外部キーで番組の挿入が失敗し、全量の同期が毎回戻っていた。
func TestSyncAllSkipsProgramsOfServicesWithoutChannel(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	// DefaultOptions のどのサービスとも重ならない ID にする。
	networkID := grNetworkID + 3
	sid := 0x0410
	service := &tunerserver.Service{
		ID: faketuner.ServiceItemID(networkID, sid), ServiceID: sid, NetworkID: networkID,
		Name: "チャンネルのないサービス", Type: 0x01, LogoID: nil, RemoteControlKeyID: nil, Channel: nil,
	}
	f.fake.AddProgram(&faketuner.Program{
		ID: faketuner.ProgramID(networkID, sid, 600), EventID: 600, ServiceID: sid, NetworkID: networkID,
		StartAt: testNow().Add(time.Hour).UnixMilli(), Duration: int64(time.Hour / time.Millisecond),
		IsFree: true, Name: "チャンネルのないサービスの番組", Description: "",
	})
	reconciler := epg.NewReconciler(f.pool, &extraServiceUpstream{Client: f.client, extra: []*tunerserver.Service{service}}, clocktest.NewFake(testNow()),
		func(context.Context, pgx.Tx) error { return nil })

	_, err := reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, fixtureServices, f.count(t, "SELECT count(*) FROM services"))
	assert.Equal(t, fixturePrograms, f.count(t, "SELECT count(*) FROM programs"))
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1", service.ID))
}

// TestSyncAllKeepsProgramsWhenUpstreamReturnsNone は、上流がサービスの番組を 1 つも返さなかったときは、
// そのサービスの番組を消さないことを確認する (#518)。チューナーサーバーが一時的に空の一覧を返すと、未来の番組とルール予約が全部消えていた。
func TestSyncAllKeepsProgramsWhenUpstreamReturnsNone(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	before := f.count(t, "SELECT count(*) FROM programs")
	require.Positive(t, before)

	programs, err := f.client.Programs(t.Context(), nil)
	require.NoError(t, err)
	for _, program := range programs {
		require.NoError(t, f.fake.ForgetProgram(program.ID))
	}
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, before, f.count(t, "SELECT count(*) FROM programs"))
}

// TestSyncAllDeletesSomeVanishedPrograms は、サービスの番組の一部だけが上流から消えたときは、今までどおり消すことを確認する。
func TestSyncAllDeletesSomeVanishedPrograms(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	before := f.count(t, "SELECT count(*) FROM programs")

	require.NoError(t, f.fake.ForgetProgram(programID(6)))
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, before-1, f.count(t, "SELECT count(*) FROM programs"))
}

// TestSyncServicesKeepsProgramsWhenUpstreamReturnsNone は、イベントでサービスの番組を照合するときも、
// 上流がその番組を 1 つも返さなければ消さないことを確認する (#518)。
func TestSyncServicesKeepsProgramsWhenUpstreamReturnsNone(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	before := f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1", serviceID())
	require.Positive(t, before)

	programs, err := f.client.Programs(t.Context(), nil)
	require.NoError(t, err)
	for _, program := range programs {
		if program.ServiceID == grServiceID && program.NetworkID == grNetworkID {
			require.NoError(t, f.fake.ForgetProgram(program.ID))
		}
	}
	_, err = f.reconciler.SyncServices(t.Context(), []int64{serviceID()})
	require.NoError(t, err)
	assert.Equal(t, before, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1", serviceID()))
}

// TestSyncKeepsProgramsWhenOnlyOnAirProgramsRemain は、番組表がサービスの番組を 1 つも返さず、
// 放送中と次の番組 (EIT[p/f]) だけがあるときも、そのサービスの番組を消さないことを確認する (#2305)。
// mirakc の /api/programs が一時的に空になっても /api/onair は返るので、放送中と次の番組を足した一覧で決めると、その後の番組が消えていた。
func TestSyncKeepsProgramsWhenOnlyOnAirProgramsRemain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		sync func(t *testing.T, r *epg.Reconciler)
	}{
		{
			name: "SyncAll",
			sync: func(t *testing.T, r *epg.Reconciler) {
				t.Helper()
				_, err := r.SyncAll(t.Context())
				require.NoError(t, err)
			},
		},
		{
			name: "SyncServices",
			sync: func(t *testing.T, r *epg.Reconciler) {
				t.Helper()
				_, err := r.SyncServices(t.Context(), []int64{serviceID()})
				require.NoError(t, err)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			before := f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1", serviceID())
			require.Positive(t, before)

			programs, err := f.client.Programs(t.Context(), nil)
			require.NoError(t, err)
			byEvent := map[int]*tunerserver.Program{}
			for _, program := range programs {
				if program.ServiceID == grServiceID && program.NetworkID == grNetworkID {
					byEvent[program.EventID] = program
					require.NoError(t, f.fake.ForgetProgram(program.ID))
				}
			}
			upstream := &onAirUpstream{Client: f.client, onair: []*tunerserver.OnAirProgram{
				{ServiceID: serviceID(), Current: byEvent[3], Next: byEvent[4]},
			}}
			tt.sync(t, epg.NewReconciler(f.pool, upstream, clocktest.NewFake(testNow()), func(context.Context, pgx.Tx) error { return nil }))

			assert.Equal(t, before, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1", serviceID()))
		})
	}
}

// TestSyncInfersSharedEventsWithoutDescriptor は、同じ TS のサブチャンネルで、イベント共有の記述子がなくても、
// 開始、長さ、番組名が同じ番組を、イベント共有として取り込むことを確認する (#1024)。
// 放送の EIT には、event_id が違い、event_group_descriptor もない同じ番組がある (2026 年 10 月に NHK 総合 1 と 2 で確認した)。
// 同じ番組とみなす条件は、TestInferSharedEvents で確認する。
func TestSyncInfersSharedEventsWithoutDescriptor(t *testing.T) {
	t.Parallel()

	const (
		mainEventID = 2410
		subEventID  = 2538
		name        = "共有の記述子のない番組"
	)
	subServiceID := grServiceID + 1
	start := programStart(6).Add(10 * time.Minute)
	duration := 3 * time.Minute
	newProgram := func(networkID, serviceID, eventID int, name string, related []*faketuner.RelatedItem) *faketuner.Program {
		return &faketuner.Program{
			ID: faketuner.ProgramID(networkID, serviceID, eventID), EventID: eventID, ServiceID: serviceID, NetworkID: networkID,
			StartAt: start.UnixMilli(), Duration: duration.Milliseconds(), IsFree: true, Name: name, RelatedItems: related,
		}
	}
	shared := func(serviceID, eventID int) string {
		return fmt.Sprintf(`[{"type": "shared", "serviceId": %d, "eventId": %d}]`, serviceID, eventID)
	}

	tests := []struct {
		name     string
		programs []*faketuner.Program
		// sync は、番組を足したあとの同期。
		sync func(t *testing.T, r *epg.Reconciler)
		// wantMain と wantSub は、メインチャンネルとサブチャンネルの番組の related_items。
		wantMain string
		wantSub  string
	}{
		{
			name: "記述子がなければ、互いを共有として足す",
			programs: []*faketuner.Program{
				newProgram(grNetworkID, grServiceID, mainEventID, name, nil),
				newProgram(grNetworkID, subServiceID, subEventID, name, nil),
			},
			sync:     syncAll,
			wantMain: shared(subServiceID, subEventID),
			wantSub:  shared(grServiceID, mainEventID),
		},
		{
			name: "サブチャンネルの変化だけを突き合わせても、メインチャンネルの番組にも足す",
			programs: []*faketuner.Program{
				newProgram(grNetworkID, grServiceID, mainEventID, name, nil),
				newProgram(grNetworkID, subServiceID, subEventID, name, nil),
			},
			sync: func(t *testing.T, r *epg.Reconciler) {
				t.Helper()
				_, err := r.SyncServices(t.Context(), []int64{faketuner.ServiceItemID(grNetworkID, subServiceID)})
				require.NoError(t, err)
			},
			wantMain: shared(subServiceID, subEventID),
			wantSub:  shared(grServiceID, mainEventID),
		},
		{
			name: "記述子があれば、上流のとおりにする",
			programs: []*faketuner.Program{
				newProgram(grNetworkID, grServiceID, mainEventID, name, nil),
				newProgram(grNetworkID, subServiceID, subEventID, name, []*faketuner.RelatedItem{
					{Type: relatedShared, NetworkID: 0, ServiceID: grServiceID, EventID: mainEventID},
				}),
			},
			sync:     syncAll,
			wantMain: "[]",
			wantSub:  shared(grServiceID, mainEventID),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			for _, p := range tt.programs {
				f.fake.AddProgram(p)
			}
			tt.sync(t, f.reconciler)

			related := func(serviceID, eventID int) string {
				t.Helper()

				var raw []byte
				require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT related_items FROM programs WHERE service_id = $1 AND event_id = $2",
					faketuner.ServiceItemID(grNetworkID, serviceID), eventID).Scan(&raw))

				return string(raw)
			}
			assert.JSONEq(t, tt.wantMain, related(grServiceID, mainEventID))
			assert.JSONEq(t, tt.wantSub, related(subServiceID, subEventID))

			// 足した関連は毎回同じになるので、もう一度同期しても書き直さない。
			result, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			assert.Zero(t, result.ProgramsUpserted)
		})
	}
}

// relatedShared は、イベント共有の関連の種類。
const relatedShared = "shared"

func syncAll(t *testing.T, r *epg.Reconciler) {
	t.Helper()

	_, err := r.SyncAll(t.Context())
	require.NoError(t, err)
}

// TestSyncDoesNotInferSharedEventsOnSatellite は、BS と CS では、同じ TS のサービスの番組を、イベント共有とみなさないことを確認する (#1024)。
// BS と CS は、1 つの TS に別の放送局のサービスが入り、「インフォメーション」のような番組名が同じ時間に重なる。
func TestSyncDoesNotInferSharedEventsOnSatellite(t *testing.T) {
	t.Parallel()

	const bsNetworkID = 4
	f := newFixture(t, nil)
	services, err := f.client.Services(t.Context())
	require.NoError(t, err)
	bs := services[slices.IndexFunc(services, func(s *tunerserver.Service) bool { return s.NetworkID == bsNetworkID })]
	other := &tunerserver.Service{
		ID: faketuner.ServiceItemID(bsNetworkID, 102), ServiceID: 102, NetworkID: bsNetworkID,
		Name: "別の放送局", Type: bs.Type, LogoID: nil, RemoteControlKeyID: nil, Channel: bs.Channel,
	}
	start := programStart(6)
	for _, p := range []struct{ serviceID, eventID int }{{bs.ServiceID, 2410}, {other.ServiceID, 2538}} {
		f.fake.AddProgram(&faketuner.Program{
			ID: faketuner.ProgramID(bsNetworkID, p.serviceID, p.eventID), EventID: p.eventID, ServiceID: p.serviceID, NetworkID: bsNetworkID,
			StartAt: start.UnixMilli(), Duration: (30 * time.Minute).Milliseconds(), IsFree: true, Name: "インフォメーション",
		})
	}
	reconciler := epg.NewReconciler(f.pool, &extraServiceUpstream{Client: f.client, extra: []*tunerserver.Service{other}}, clocktest.NewFake(testNow()),
		func(context.Context, pgx.Tx) error { return nil })
	_, err = reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, f.count(t, "SELECT count(*) FROM programs WHERE name = 'インフォメーション' AND related_items = '[]'::jsonb"))

	// BS と CS では、イベントで照合するときも、同じ TS のほかのサービスまでは照合しない。
	otherProgram := faketuner.ProgramID(bsNetworkID, other.ServiceID, 2538)
	require.NoError(t, f.fake.ExtendProgram(otherProgram, 15*time.Minute))
	_, err = reconciler.SyncServices(t.Context(), []int64{bs.ID})
	require.NoError(t, err)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE mirakurun_id = $1 AND end_at = $2", otherProgram, start.Add(30*time.Minute)))
}

// TestSyncCompletesSharedEventsAmongSubchannels は、サブチャンネルの番組がメインチャンネルの番組だけを共有に挙げていても、
// メインチャンネルの番組が挙げるほかのサブチャンネルの番組も、共有として取り込むことを確認する (設計書 3.3)。
// サブチャンネルどうしの共有が分からないと、サブチャンネルだけに一致するルールが、同じ放送を両方で録る。
func TestSyncCompletesSharedEventsAmongSubchannels(t *testing.T) {
	t.Parallel()

	const (
		bsNetworkID = 4
		eventID     = 2410
	)
	f := newFixture(t, nil)
	services, err := f.client.Services(t.Context())
	require.NoError(t, err)
	bs := services[slices.IndexFunc(services, func(s *tunerserver.Service) bool { return s.NetworkID == bsNetworkID })]
	sub := func(serviceID int) *tunerserver.Service {
		return &tunerserver.Service{
			ID: faketuner.ServiceItemID(bsNetworkID, serviceID), ServiceID: serviceID, NetworkID: bsNetworkID,
			Name: "サブチャンネル", Type: bs.Type, LogoID: nil, RemoteControlKeyID: nil, Channel: bs.Channel,
		}
	}
	sub1, sub2 := sub(bs.ServiceID+1), sub(bs.ServiceID+2)
	shared := func(services ...int) []*faketuner.RelatedItem {
		items := make([]*faketuner.RelatedItem, 0, len(services))
		for _, id := range services {
			items = append(items, &faketuner.RelatedItem{Type: relatedShared, NetworkID: 0, ServiceID: id, EventID: eventID})
		}

		return items
	}
	addProgram := func(serviceID int, related []*faketuner.RelatedItem) {
		f.fake.AddProgram(&faketuner.Program{
			ID: faketuner.ProgramID(bsNetworkID, serviceID, eventID), EventID: eventID, ServiceID: serviceID, NetworkID: bsNetworkID,
			StartAt: programStart(6).UnixMilli(), Duration: time.Hour.Milliseconds(), IsFree: true, Name: "共有イベント", RelatedItems: related,
		})
	}
	addProgram(bs.ServiceID, shared(bs.ServiceID, sub1.ServiceID, sub2.ServiceID))
	addProgram(sub1.ServiceID, shared(bs.ServiceID))
	addProgram(sub2.ServiceID, shared(bs.ServiceID))
	reconciler := epg.NewReconciler(f.pool, &extraServiceUpstream{Client: f.client, extra: []*tunerserver.Service{sub1, sub2}}, clocktest.NewFake(testNow()),
		func(context.Context, pgx.Tx) error { return nil })
	_, err = reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	assertShared := func(serviceID int, want ...int) {
		t.Helper()

		var raw []byte
		require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT related_items FROM programs WHERE service_id = $1 AND event_id = $2",
			faketuner.ServiceItemID(bsNetworkID, serviceID), eventID).Scan(&raw))
		wantJSON, err := json.Marshal(shared(want...))
		require.NoError(t, err)
		assert.JSONEq(t, string(wantJSON), string(raw))
	}
	assertAll := func() {
		t.Helper()

		assertShared(bs.ServiceID, bs.ServiceID, sub1.ServiceID, sub2.ServiceID)
		assertShared(sub1.ServiceID, bs.ServiceID, sub2.ServiceID)
		assertShared(sub2.ServiceID, bs.ServiceID, sub1.ServiceID)
	}
	assertAll()

	// もう一度同期しても、サブチャンネルだけを照合しても、書き直さない。
	result, err := reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Zero(t, result.ProgramsUpserted)
	result, err = reconciler.SyncServices(t.Context(), []int64{sub1.ID})
	require.NoError(t, err)
	assert.Zero(t, result.ProgramsUpserted)
	assertAll()

	// 片方のサブチャンネルが別の番組に替わったら、メインチャンネルだけを照合しても、もう片方の共有から外す。
	addProgram(bs.ServiceID, shared(bs.ServiceID, sub1.ServiceID))
	addProgram(sub2.ServiceID, shared())
	_, err = reconciler.SyncServices(t.Context(), []int64{bs.ID})
	require.NoError(t, err)
	assertShared(bs.ServiceID, bs.ServiceID, sub1.ServiceID)
	assertShared(sub1.ServiceID, bs.ServiceID)

	// サブチャンネルが加わったら、メインチャンネルだけを照合しても、サブチャンネルどうしの共有を足す。
	addProgram(bs.ServiceID, shared(bs.ServiceID, sub1.ServiceID, sub2.ServiceID))
	addProgram(sub2.ServiceID, shared(bs.ServiceID))
	_, err = reconciler.SyncServices(t.Context(), []int64{bs.ID})
	require.NoError(t, err)
	assertAll()
}

// goneAt は、サービスの gone_at を返す。上流にあるサービスなら nil。
func (f *fixture) goneAt(t *testing.T, id int64) *time.Time {
	t.Helper()

	var at *time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT gone_at FROM services WHERE id = $1", id).Scan(&at))

	return at
}

// TestSyncAllRecordsServicesMissingFromUpstream は、上流のサービスの一覧から消えたサービスに、初めて気づいた時刻を残し、
// 戻ってきたら消すことを確認する (#1973)。行は、予約や録画から参照されうるので消さない。
func TestSyncAllRecordsServicesMissingFromUpstream(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	require.Nil(t, f.goneAt(t, serviceID()))

	// 消えたら、気づいた時刻を書き、番組表を読み直させるよう通知する。
	f.fake.SetServiceMissing(serviceID(), true)
	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, result.ServicesPresenceChanged)
	assert.Positive(t, result.Version)
	require.NotNil(t, f.goneAt(t, serviceID()))
	assert.True(t, f.goneAt(t, serviceID()).Equal(testNow()))
	assert.Equal(t, fixtureServices, f.count(t, "SELECT count(*) FROM services"))
	assert.Equal(t, fixtureServices-1, f.count(t, "SELECT count(*) FROM services WHERE gone_at IS NULL"))

	// 消えたままなら、初めて気づいた時刻のまま残す。
	f.clock.Advance(time.Hour)
	result, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, result.ServicesPresenceChanged)
	assert.True(t, f.goneAt(t, serviceID()).Equal(testNow()))

	// 戻ってきたら、時刻を消す。
	f.fake.SetServiceMissing(serviceID(), false)
	result, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, result.ServicesPresenceChanged)
	assert.Nil(t, f.goneAt(t, serviceID()))
}

// TestSyncAllKeepsServicesWhenUpstreamReturnsNone は、上流がサービスを 1 つも返さなかったときは、全部を消えた扱いにしないことを確認する (#1973)。
func TestSyncAllKeepsServicesWhenUpstreamReturnsNone(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	services, err := f.client.Services(t.Context())
	require.NoError(t, err)
	for _, service := range services {
		f.fake.SetServiceMissing(service.ID, true)
	}
	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, result.ServicesPresenceChanged)
	assert.Equal(t, fixtureServices, f.count(t, "SELECT count(*) FROM services WHERE gone_at IS NULL"))
}

// TestSyncServiceListRecordsServicesMissingFromUpstream は、サービスの一覧だけを照合するときも、上流から消えたサービスに
// 気づいた時刻を残し、上流が 1 つも返さなかったときは消えた扱いにせず、番組は照合しないことを確認する (#2035)。
func TestSyncServiceListRecordsServicesMissingFromUpstream(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)

	// 番組を照合するなら消える番組。
	require.NoError(t, f.fake.ForgetProgram(programID(5)))
	f.fake.SetServiceMissing(serviceID(), true)
	result, changed, err := f.reconciler.SyncServiceList(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, result.ServicesPresenceChanged)
	assert.Empty(t, changed)
	assert.True(t, f.goneAt(t, serviceID()).Equal(testNow()))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 5", serviceID()))

	services, err := f.client.Services(t.Context())
	require.NoError(t, err)
	for _, service := range services {
		f.fake.SetServiceMissing(service.ID, true)
	}
	result, _, err = f.reconciler.SyncServiceList(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, result.ServicesPresenceChanged)
	assert.Equal(t, fixtureServices-1, f.count(t, "SELECT count(*) FROM services WHERE gone_at IS NULL"))
}

// TestSyncAllEndsVanishedProgramOnAir は、放送中の番組を上流が消したら、終了時刻が未定でも決まっていても、
// 消えたと分かった時刻に終わったものとすることを確認する (#2607)。終了時刻の決まった番組は、差し替えで消える。
// 放送が終わった番組はそのまま残し、放送の始まる前の番組は、終了時刻が未定でも今までどおり消す。
func TestSyncAllEndsVanishedProgramOnAir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// eventID は、終了時刻を未定にして (undecided のとき)、上流から消す番組。2 は放送が終わった、3 は放送中、5 はこれから放送される。
		eventID   int
		undecided bool
		want      *epg.Result
		// wantKept は、番組が DB に残るかどうか。残るときは、wantEndAt、wantUndecided、wantVanished を確認する。
		wantKept      bool
		wantEndAt     time.Time
		wantUndecided bool
		// wantVanished は、消えた時刻 (vanished_at) を残すかどうか。残すときは testNow になる。
		wantVanished bool
		// wantNotify は、変更を通知するかどうか。通知するときは、wantStart から wantEnd までを変わった時間帯として記録する。
		wantNotify bool
		wantStart  time.Time
		wantEnd    time.Time
	}{
		{
			name:      "undecided program on air ends when it vanishes",
			eventID:   3,
			undecided: true,
			want:      &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, ProgramsEnded: 1},
			wantKept:  true, wantEndAt: testNow(), wantUndecided: false,
			wantNotify: true, wantStart: programStart(3), wantEnd: testNow(),
		},
		{
			// ニュースの延長などで差し替えた番組。元の終わりまでの番組表を読み直させる。
			name:      "decided program on air ends when it vanishes",
			eventID:   3,
			undecided: false,
			want:      &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, ProgramsEnded: 1},
			wantKept:  true, wantEndAt: testNow(), wantUndecided: false, wantVanished: true,
			wantNotify: true, wantStart: programStart(3), wantEnd: programStart(4),
		},
		{
			name:      "ended program is kept as it is",
			eventID:   2,
			undecided: false,
			want:      &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 0, ProgramsEnded: 0},
			wantKept:  true, wantEndAt: programStart(3), wantUndecided: false,
		},
		{
			name:       "undecided future program is deleted",
			eventID:    5,
			undecided:  true,
			want:       &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 0, ProgramsDeleted: 1, ProgramsEnded: 0},
			wantKept:   false,
			wantNotify: true, wantStart: programStart(5), wantEnd: programStart(5).Add(time.Millisecond),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			if tt.undecided {
				// Mirakurun は、終了時刻が未定の番組の長さを 1 ミリ秒で返す。
				require.NoError(t, f.fake.RescheduleProgram(programID(tt.eventID), programStart(tt.eventID), time.Millisecond))
			}
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			require.NoError(t, f.fake.ForgetProgram(programID(tt.eventID)))

			result, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			if tt.wantNotify {
				assert.Positive(t, result.Version)
			} else {
				assert.Zero(t, result.Version, "nothing changed, so it must not notify")
			}
			tt.want.Version = result.Version
			assert.Equal(t, tt.want, result)
			if !tt.wantKept {
				assert.Zero(t, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID(), tt.eventID))
			} else {
				var endAt, updatedAt time.Time
				var undecided bool
				var vanishedAt *time.Time
				require.NoError(t, f.pool.QueryRow(t.Context(),
					"SELECT end_at, end_undecided, vanished_at, updated_at FROM programs WHERE service_id = $1 AND event_id = $2",
					serviceID(), tt.eventID).
					Scan(&endAt, &undecided, &vanishedAt, &updatedAt))
				assert.Equal(t, tt.wantEndAt, endAt.UTC())
				assert.Equal(t, tt.wantUndecided, undecided)
				if tt.wantVanished {
					require.NotNil(t, vanishedAt)
					assert.Equal(t, testNow(), vanishedAt.UTC())
				} else {
					// 終了時刻が未定の番組は、終わったことを表すので、消えた時刻を残さない。予約と録画も、消えた時刻で終える (#2607)。
					assert.Nil(t, vanishedAt)
				}
				if tt.wantNotify {
					assert.Equal(t, testNow(), updatedAt.UTC())
				}
			}
			if tt.wantNotify {
				// 番組表を見ている画面が読み直すよう、変わった時間帯を記録する。
				assert.Equal(t, 1, f.count(t,
					"SELECT count(*) FROM epg_changes WHERE version = $1 AND service_id = $2 AND start_at = $3 AND end_at = $4",
					result.Version, serviceID(), tt.wantStart, tt.wantEnd))
			}

			// もう一度照合しても、何も変えない。
			again, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			assert.Zero(t, again.ProgramsEnded)
			assert.Zero(t, again.Version)
		})
	}
}

// TestSyncAllRestoresVanishedProgramOnAir は、放送中に上流から消えた番組が上流に戻ったら、上流の終了時刻に戻し、消えた時刻を消すことを確認する。
// 戻った番組の終わりが、消えた時刻で終わらせた終わりと同じでも、消えた時刻を消す。
func TestSyncAllRestoresVanishedProgramOnAir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// restoredEnd は、上流が戻した番組の終わり。
		restoredEnd time.Time
	}{
		{name: "restored with the original end", restoredEnd: programStart(4)},
		{name: "restored with the end at the vanishing time", restoredEnd: testNow()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			program := f.fake.AiringProgram(grNetworkID, grServiceID, testNow())
			require.NotNil(t, program)
			require.Equal(t, programID(3), program.ID)
			require.NoError(t, f.fake.ForgetProgram(programID(3)))
			ended, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			require.Equal(t, 1, ended.ProgramsEnded)

			program.Duration = tt.restoredEnd.Sub(programStart(3)).Milliseconds()
			f.fake.AddProgram(program)
			result, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 1, result.ProgramsUpserted)
			var endAt time.Time
			var vanishedAt *time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(),
				"SELECT end_at, vanished_at FROM programs WHERE service_id = $1 AND event_id = 3", serviceID()).Scan(&endAt, &vanishedAt))
			assert.Equal(t, tt.restoredEnd, endAt.UTC())
			assert.Nil(t, vanishedAt)
		})
	}
}

// TestSyncAllKeepsEndedPrograms は、放送の終わった番組を、上流が後から返す値で書き換えないことを確認する (設計書 3.3、#2909)。
// 書き換える前の終わりか、新しい終わりが今より後なら、放送中の更新として、今までどおり書き換える。
func TestSyncAllKeepsEndedPrograms(t *testing.T) {
	t.Parallel()

	// endedName は、eventId 2 の番組の番組名。faketuner の DefaultOptions は、番組名を「<サービス名> テスト番組 <eventId>」にする。
	const endedName = "こたつテスト1 テスト番組 2"

	tests := []struct {
		name string
		// eventID は、上流で変える番組。2 は 11:30〜12:00 で放送が終わり、3 は 12:00〜12:30 で放送中 (testNow は 12:10)。
		eventID int
		// undecided は、最初に照合する前に、番組の終わりを未定にしておくかどうか。
		undecided bool
		change    func(f *faketuner.Server, id int64) error
		// wantName と wantEndAt は、照合した後の DB の番組名と終わり。
		wantName  string
		wantEndAt time.Time
	}{
		{
			name:      "renaming an ended program is ignored",
			eventID:   2,
			change:    func(f *faketuner.Server, id int64) error { return f.RenameProgram(id, "訂正した番組") },
			wantName:  endedName,
			wantEndAt: programStart(3),
		},
		{
			name:    "moving an ended program within the past is ignored",
			eventID: 2,
			change: func(f *faketuner.Server, id int64) error {
				return f.RescheduleProgram(id, programStart(2), 20*time.Minute)
			},
			wantName:  endedName,
			wantEndAt: programStart(3),
		},
		{
			name:    "extending an ended program into the future is applied",
			eventID: 2,
			change: func(f *faketuner.Server, id int64) error {
				return f.RescheduleProgram(id, programStart(2), 45*time.Minute)
			},
			wantName:  endedName,
			wantEndAt: programStart(2).Add(45 * time.Minute),
		},
		{
			name:      "renaming a program on air is applied",
			eventID:   3,
			change:    func(f *faketuner.Server, id int64) error { return f.RenameProgram(id, newsName) },
			wantName:  newsName,
			wantEndAt: programStart(4),
		},
		{
			name:    "shortening a program on air into the past is applied",
			eventID: 3,
			change: func(f *faketuner.Server, id int64) error {
				return f.RescheduleProgram(id, programStart(3), 5*time.Minute)
			},
			wantName:  "こたつテスト1 テスト番組 3",
			wantEndAt: programStart(3).Add(5 * time.Minute),
		},
		{
			// 終わりが未定の番組は、放送の後に決まった終わりを受ける。
			name:      "deciding the end of an undecided program is applied",
			eventID:   2,
			undecided: true,
			change: func(f *faketuner.Server, id int64) error {
				return f.RescheduleProgram(id, programStart(2), 20*time.Minute)
			},
			wantName:  endedName,
			wantEndAt: programStart(2).Add(20 * time.Minute),
		},
		{
			// Mirakurun は、終了時刻が未定の番組の長さを 1 ミリ秒で返す。
			name:    "making an ended program undecided is applied",
			eventID: 2,
			change: func(f *faketuner.Server, id int64) error {
				return f.RescheduleProgram(id, programStart(2), time.Millisecond)
			},
			wantName:  endedName,
			wantEndAt: programStart(2).Add(time.Millisecond),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			if tt.undecided {
				require.NoError(t, f.fake.RescheduleProgram(programID(tt.eventID), programStart(tt.eventID), time.Millisecond))
			}
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			require.NoError(t, tt.change(f.fake, programID(tt.eventID)))
			_, err = f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)

			var name string
			var endAt time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(),
				"SELECT name, end_at FROM programs WHERE service_id = $1 AND event_id = $2", serviceID(), tt.eventID).
				Scan(&name, &endAt))
			assert.Equal(t, tt.wantName, name)
			assert.Equal(t, tt.wantEndAt, endAt.UTC())
		})
	}
}

// TestSyncAllKeepsReplacedProgramAfterBroadcast は、局が差し替えて終わった番組を、
// 上流が後から予定の番組名と時刻で入れ直しても、差し替えた後の値のまま残すことを確認する (#2909 の 2026年12月18日の放送)。
func TestSyncAllKeepsReplacedProgramAfterBroadcast(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	scheduled := f.fake.AiringProgram(grNetworkID, grServiceID, testNow())
	require.NotNil(t, scheduled)
	require.Equal(t, programID(3), scheduled.ID)

	// 局が、放送中の番組の番組名をニュースに変え、終わりを未定にする。
	require.NoError(t, f.fake.RenameProgram(programID(3), newsName))
	require.NoError(t, f.fake.RescheduleProgram(programID(3), programStart(3), time.Millisecond))
	_, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	// 番組が放送中から外れ、上流から消えたので、消えたと分かった時刻で終わらせる (#2607)。
	require.NoError(t, f.fake.ForgetProgram(programID(3)))
	ended, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, ended.ProgramsEnded)

	// 後から、上流が予定の情報で、元の番組名と時刻の番組を入れ直す。
	f.clock.Advance(time.Hour)
	f.fake.AddProgram(scheduled)
	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Zero(t, result.ProgramsUpserted)

	var name string
	var endAt time.Time
	var undecided bool
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT name, end_at, end_undecided FROM programs WHERE service_id = $1 AND event_id = 3", serviceID()).
		Scan(&name, &endAt, &undecided))
	assert.Equal(t, newsName, name)
	assert.Equal(t, testNow(), endAt.UTC())
	assert.False(t, undecided)
}

// TestSyncAllDeletesVanishedProgramsNotBroadcast は、局が緊急のニュースの後に番組表を組み直したときに、放送されなかった番組を消し、
// ニュースの終わりを組み直した番組の開始にすることを確認する (設計書 3.3、#2910)。2026年12月の事故を、テストの番組表に置き換えたもの。
// eventId 2 (11:30〜) を終わりの未定なニュースにし、12:15 から別のイベントの番組 (eventId 100、12:15〜12:45) を出し直す。
// 12:40 に上流から、ニュース、取り消した eventId 3 (12:00〜12:30)、出し直しで消えた eventId 4 (12:30〜13:00)、放送の終わった eventId 1 が消える。
func TestSyncAllDeletesVanishedProgramsNotBroadcast(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// reserveEventID は、予約を入れておく番組。0 なら入れない。
		reserveEventID int
		// recordEventID は、録画で放送のイベント ID (aired_event_id) として持つ番組。0 なら録画を入れない。
		recordEventID int
		want          *epg.Result
		// wantKept は、残る番組の終わりと、消えた時刻 (vanished_at) を残すかどうか。
		wantKept map[int]keptProgram
		// wantDeleted は、消す番組。
		wantDeleted []int
	}{
		{
			name:           "programs not broadcast are deleted",
			reserveEventID: 0,
			recordEventID:  0,
			want:           &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 1, ProgramsDeleted: 2, ProgramsEnded: 1},
			wantKept: map[int]keptProgram{
				1: {end: programStart(2), vanished: false},
				// ニュースは、出し直した番組の開始で終わる。消えたと分かった時刻 (12:40) では終わらせない。
				2: {end: replacedStart(), vanished: false},
			},
			wantDeleted: []int{3, 4},
		},
		{
			// 予約のある番組は消さず、今までどおり消えたと分かった時刻で終わらせる。
			name:           "a reserved program on air is ended instead",
			reserveEventID: 4,
			recordEventID:  0,
			want:           &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 1, ProgramsDeleted: 1, ProgramsEnded: 2},
			wantKept: map[int]keptProgram{
				2: {end: replacedStart(), vanished: false},
				4: {end: replacedNow(), vanished: true},
			},
			wantDeleted: []int{3},
		},
		{
			name:           "a recorded program on air is ended instead",
			reserveEventID: 0,
			recordEventID:  4,
			want:           &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 1, ProgramsDeleted: 1, ProgramsEnded: 2},
			wantKept: map[int]keptProgram{
				2: {end: replacedStart(), vanished: false},
				4: {end: replacedNow(), vanished: true},
			},
			wantDeleted: []int{3},
		},
		{
			// 予約のある、放送の終わった番組は、終わりを変えずに消えた時刻を残す。ニュースがアーカイブへ移った後も、
			// 放送されなかった番組として、出し直した番組の判断に使わない。
			name:           "a reserved program not broadcast is kept with the time it vanished",
			reserveEventID: 3,
			recordEventID:  0,
			want:           &epg.Result{ServicesUpserted: 0, ProgramsUpserted: 1, ProgramsDeleted: 1, ProgramsEnded: 1},
			wantKept: map[int]keptProgram{
				2: {end: replacedStart(), vanished: false},
				3: {end: programStart(4), vanished: true},
			},
			wantDeleted: []int{4},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			require.NoError(t, f.fake.RenameProgram(programID(2), newsName))
			require.NoError(t, f.fake.RescheduleProgram(programID(2), programStart(2), time.Millisecond))
			_, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			if tt.reserveEventID != 0 {
				f.reserve(t, tt.reserveEventID)
			}
			if tt.recordEventID != 0 {
				f.record(t, tt.recordEventID)
			}

			f.clock.Set(replacedNow())
			replaced := f.fake.AiringProgram(grNetworkID, grServiceID, programStart(4))
			require.NotNil(t, replaced)
			replaced.ID, replaced.EventID, replaced.Name = programID(100), 100, newsName
			replaced.StartAt, replaced.Duration = replacedStart().UnixMilli(), (30 * time.Minute).Milliseconds()
			f.fake.AddProgram(replaced)
			for _, eventID := range []int{1, 2, 3, 4} {
				require.NoError(t, f.fake.ForgetProgram(programID(eventID)))
			}

			result, err := f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			tt.want.Version = result.Version
			assert.Equal(t, tt.want, result)
			for eventID, want := range tt.wantKept {
				var endAt time.Time
				var vanishedAt *time.Time
				require.NoError(t, f.pool.QueryRow(t.Context(),
					"SELECT end_at, vanished_at FROM programs WHERE service_id = $1 AND event_id = $2", serviceID(), eventID).
					Scan(&endAt, &vanishedAt), "event %d", eventID)
				assert.Equal(t, want.end, endAt.UTC(), "event %d", eventID)
				assert.Equal(t, want.vanished, vanishedAt != nil, "event %d", eventID)
			}
			for _, eventID := range tt.wantDeleted {
				assert.Zero(t, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID(), eventID),
					"event %d", eventID)
			}
			// 番組表を見ている画面が、消した番組の時間帯を読み直す。
			assert.Equal(t, 1, f.count(t,
				"SELECT count(*) FROM epg_changes WHERE version = $1 AND service_id = $2 AND start_at <= $3 AND end_at >= $4",
				result.Version, serviceID(), programStart(2), programStart(5)))

			// 放送された番組は、後で上流から消えても消さない。出し直した番組は、ニュースの終わりと重ならない。
			f.clock.Set(replacedNow().Add(4 * time.Hour))
			require.NoError(t, f.fake.ForgetProgram(programID(100)))
			_, err = f.reconciler.SyncAll(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 100", serviceID()))
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 2", serviceID()))
		})
	}
}

// keptProgram は、残る番組の終わりと、消えた時刻 (vanished_at) を残すかどうか。
type keptProgram struct {
	end      time.Time
	vanished bool
}

// replacedStart は、TestSyncAllDeletesVanishedProgramsNotBroadcast でニュースが終わり、出し直した番組が始まる時刻 (12:15)。
func replacedStart() time.Time {
	return programStart(3).Add(15 * time.Minute)
}

// replacedNow は、TestSyncAllDeletesVanishedProgramsNotBroadcast で、上流から番組が消えたと分かる時刻 (12:40)。
func replacedNow() time.Time {
	return programStart(4).Add(10 * time.Minute)
}

// record は、放送のイベント ID (aired_event_id) が eventID の、終わった録画を入れる。
func (f *fixture) record(t *testing.T, eventID int) {
	t.Helper()

	start := programStart(eventID)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, aired_event_id, name, description, start_at, end_at, state,
		recorded_from, created_at, updated_at)
		VALUES ($1, $2, $3, '', '', $4, $5, 'completed', $4, $4, $4)`,
		id.New(), serviceID(), eventID, start, start.Add(30*time.Minute))
	require.NoError(t, err)
}

// reserve は、番組 eventID の手動予約を入れる。
func (f *fixture) reserve(t *testing.T, eventID int) {
	t.Helper()

	start := programStart(eventID)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO reservations (id, kind, service_id, event_id, start_at, end_at, name, description, extended, genres,
		enabled, follow_event_relay, settings, created_at, updated_at)
		VALUES ($1, 'program', $2, $3, $4, $5, '', '', '{}', '[]', true, false, '{}', $4, $4)`,
		id.New(), serviceID(), eventID, start, start.Add(30*time.Minute))
	require.NoError(t, err)
}

// TestSyncAllKeepsBroadcastProgramAfterRestoredSchedule は、放送中に上流から消えた番組を、上流が放送の後に予定の時刻で返し直しても、
// 書き換えなかった (#2909) その予定の時刻で、放送された番組を放送されなかったとみなさないことを確認する (設計書 3.3、#2910)。
func TestSyncAllKeepsBroadcastProgramAfterRestoredSchedule(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	_, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	scheduled := f.fake.AiringProgram(grNetworkID, grServiceID, testNow())
	require.NotNil(t, scheduled)

	// 12:10 に、局が放送中の eventId 3 (12:00〜12:30) を、今から 30 分の別のイベントの番組に差し替える。
	require.NoError(t, f.fake.ForgetProgram(programID(3)))
	replacement := *scheduled
	replacement.ID, replacement.EventID, replacement.Name = programID(100), 100, newsName
	replacement.StartAt, replacement.Duration = testNow().UnixMilli(), (30 * time.Minute).Milliseconds()
	f.fake.AddProgram(&replacement)
	result, err := f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, result.ProgramsEnded)

	// 放送の後に、上流が予定の情報で eventId 3 を元の時刻で返し直し、放送された eventId 100 を返さなくなる。
	f.clock.Set(programStart(6))
	f.fake.AddProgram(scheduled)
	require.NoError(t, f.fake.ForgetProgram(programID(100)))
	result, err = f.reconciler.SyncAll(t.Context())
	require.NoError(t, err)
	assert.Zero(t, result.ProgramsDeleted)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = 100", serviceID()))
}
