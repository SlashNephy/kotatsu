package alternative_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/alternative"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
)

const (
	// target は、別の放送を探す番組の eventId。title は、その番組名。
	target = 500
	title  = "霧笛の港 #4"
)

// service は、モックのチューナーサーバーのサービス。
type service struct{ network, service int }

func (s service) id() int64 { return faketuner.ServiceItemID(s.network, s.service) }

// gr1 と gr1Sub は同じチャンネル、gr2 と gr3 は別のチャンネルの地上波。bs は BS。
func gr1() service    { return service{0x7FE0, 0x0400} }
func gr1Sub() service { return service{0x7FE0, 0x0401} }
func gr2() service    { return service{0x7FE0 + 1, 0x0408} }
func gr3() service    { return service{0x7FE0 + 2, 0x0410} }
func bs() service     { return service{4, 101} }

func now() time.Time { return time.Date(2026, 11, 16, 3, 0, 0, 0, time.UTC) }

// airing は、now から offset 後に始まる 30 分の番組。
func airing(s service, eventID int, offset time.Duration, name string) *faketuner.Program {
	return &faketuner.Program{
		ID: faketuner.ProgramID(s.network, s.service, eventID), EventID: eventID, ServiceID: s.service, NetworkID: s.network,
		StartAt: now().Add(offset).UnixMilli(), Duration: (30 * time.Minute).Milliseconds(), IsFree: true, Name: name, Description: "",
		RelatedItems: []*faketuner.RelatedItem{},
	}
}

// sharing は、番組 p が、サービス s の番組 eventID と同じイベントを共有していることにする。
func sharing(p *faketuner.Program, s service, eventID int) *faketuner.Program {
	p.RelatedItems = append(p.RelatedItems, &faketuner.RelatedItem{Type: "shared", NetworkID: s.network, ServiceID: s.service, EventID: eventID})

	return p
}

// described は、番組 p に、毎週同じ番組紹介の概要を付ける。
func described(p *faketuner.Program) *faketuner.Program {
	p.Description = "港町の灯台を守る一家が、霧の夜に訪れる旅人を迎え、それぞれの悩みに耳を傾けながら朝を待つ、心温まる人情ドラマ。"

	return p
}

type fixture struct{ pool *pgxpool.Pool }

// newFixture は、番組表に programs だけを足し、地上波を受けられるチューナーを 1 本にする。
func newFixture(t *testing.T, programs ...*faketuner.Program) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	opts := faketuner.DefaultOptions(now(), nil)
	opts.Programs = append(opts.Programs, programs...)
	tuner := httptest.NewServer(faketuner.New(opts))
	t.Cleanup(tuner.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: tuner.URL})
	require.NoError(t, err)
	_, err = epg.NewReconciler(pool, client, clocktest.NewFake(now()), func(context.Context, pgx.Tx) error { return nil }).SyncAll(t.Context())
	require.NoError(t, err)

	f := &fixture{pool: pool}
	f.exec(t, `DELETE FROM tuners`)
	f.exec(t, `INSERT INTO tuners (tuner_index, name, types, is_available, is_remote, is_fault, updated_at)
		VALUES (0, 'GR0', '{GR}', $2, $3, $3, $1), (1, 'BS0', '{BS}', $2, $3, $3, $1)`, now(), true, false)

	return f
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

// reserve は、番組を予約し、予約の ID を返す。
func (f *fixture) reserve(t *testing.T, s service, eventID int, enabled bool) uuid.UUID {
	t.Helper()

	reservationID := id.New()
	f.exec(t, `INSERT INTO reservations (id, kind, service_id, event_id, start_at, end_at, name, description, extended, genres,
		enabled, follow_event_relay, settings, created_at, updated_at)
		SELECT $1, 'program', service_id, event_id, start_at, end_at, name, description, '{}', '[]', $2, false, '{}', $3, $3
		FROM programs WHERE service_id = $4 AND event_id = $5`, reservationID, enabled, now(), s.id(), eventID)

	return reservationID
}

// find は、サービス s の番組 target の別の放送を返す。priority は、録画設定の既定の優先度。
func (f *fixture) find(t *testing.T, s service, priority int) []*alternative.Broadcast {
	t.Helper()

	defaults := func(context.Context, sqlc.DBTX) (*domain.RecordingSettings, error) {
		settings := domain.DefaultRecordingSettings()
		settings.Priority = priority

		return settings, nil
	}
	got, err := alternative.Find(t.Context(), f.pool, defaults, s.id(), target, now(), false)
	require.NoError(t, err)

	return got
}

func eventIDs(broadcasts []*alternative.Broadcast) []int64 {
	ids := make([]int64, 0, len(broadcasts))
	for _, b := range broadcasts {
		ids = append(ids, b.EventID)
	}

	return ids
}

func TestFind(t *testing.T) {
	t.Parallel()

	const hour = time.Hour
	undecided := airing(gr2(), 501, 24*hour, title)
	undecided.Duration = 1
	tests := []struct {
		name     string
		programs []*faketuner.Program
		want     []int64
	}{
		{
			name: "同じエピソードの別の放送を、早い順に返す",
			programs: []*faketuner.Program{
				airing(gr1(), target, 2*hour, title),
				airing(bs(), 503, 48*hour, "霧笛の港　＃４🈑"),
				airing(gr2(), 502, 24*hour, "[再]"+title),
				airing(gr1(), 504, 26*hour, "霧笛の港 #5"),
				airing(gr3(), 505, 27*hour, "砂の港 #4"),
			},
			want: []int64{502, 503},
		},
		{
			name: "始まった放送と、終了時刻の決まっていない放送は返さない",
			programs: []*faketuner.Program{
				airing(gr1(), target, 2*hour, title), airing(gr3(), 502, -10*time.Minute, title), undecided,
			},
			want: []int64{},
		},
		{
			name: "対象とイベントを共有する放送は、どちらに書いてあっても返さない",
			programs: []*faketuner.Program{
				sharing(airing(gr1(), target, 2*hour, title), gr1Sub(), 501), airing(gr1Sub(), 501, 2*hour, title),
				sharing(airing(gr2(), 502, 2*hour, title), gr1(), target),
			},
			want: []int64{},
		},
		{
			// サブチャンネルの番組には、主サービスの番組だけが書かれる。
			name: "対象と同じ番組とイベントを共有する放送は、互いに書いていなくても返さない",
			programs: []*faketuner.Program{
				sharing(airing(gr1Sub(), target, 2*hour, title), gr1(), 501), sharing(airing(gr2(), 502, 2*hour, title), gr1(), 501),
				airing(gr1(), 501, 2*hour, title),
			},
			want: []int64{},
		},
		{
			name: "候補どうしがイベントを共有していれば、サービス ID の小さいほうだけを返す",
			programs: []*faketuner.Program{
				airing(bs(), target, 2*hour, title),
				sharing(airing(gr1Sub(), 502, 24*hour, title), gr1(), 501), airing(gr1(), 501, 24*hour, title),
			},
			want: []int64{501},
		},
		{
			// 対象のシリーズのほかの話数が番組表になくても、名前の違う同じ概要の放送から、毎週同じ概要だと分かる。
			name: "毎週同じ概要は、シリーズ名の違う放送の話数からも見分ける",
			programs: []*faketuner.Program{
				described(airing(gr1(), target, 2*hour, "夜の霧笛の港 #4")), described(airing(gr2(), 501, 24*hour, title)),
				described(airing(gr2(), 502, 48*hour, "霧笛の港 #5")),
			},
			want: []int64{},
		},
		{
			name: "エピソードの分からない番組では、何も返さない",
			programs: []*faketuner.Program{
				airing(gr1(), target, 2*hour, "ニュース"), airing(gr2(), 501, 2*hour, "ニュース"), airing(gr1(), 502, 26*hour, "ニュース"),
			},
			want: []int64{},
		},
		{
			name:     "番組表にない番組では、何も返さない",
			programs: []*faketuner.Program{airing(gr2(), 501, 2*hour, title)},
			want:     []int64{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, tt.programs...)
			// 番組表にない場合を除き、対象は先頭の番組にする。
			targetService := gr1()
			if tt.programs[0].EventID == target {
				targetService = service{tt.programs[0].NetworkID, tt.programs[0].ServiceID}
			}
			assert.Equal(t, tt.want, eventIDs(f.find(t, targetService, 0)))
		})
	}
}

// TestFindLimit は、放送が多ければ、早いものから MaxBroadcasts まで返すことを確認する。
func TestFindLimit(t *testing.T) {
	t.Parallel()

	programs := make([]*faketuner.Program, 0, alternative.MaxBroadcasts+2)
	programs = append(programs, airing(gr1(), target, time.Hour, title))
	want := []int64{}
	for i := range alternative.MaxBroadcasts + 1 {
		programs = append(programs, airing(gr2(), 501+i, time.Duration(24+i)*time.Hour, title))
		if i < alternative.MaxBroadcasts {
			want = append(want, int64(501+i))
		}
	}
	assert.Equal(t, want, eventIDs(newFixture(t, programs...).find(t, gr1(), 0)))
}

// TestFindDisabledChannelType は、管理者が無効にした放送波の放送を返さないことを確認する (設計書 3.1)。
func TestFindDisabledChannelType(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr1(), target, time.Hour, title), airing(bs(), 501, 24*time.Hour, title))
	assert.Equal(t, []int64{501}, eventIDs(f.find(t, gr1(), 0)))
	f.exec(t, `UPDATE channel_types SET enabled = false WHERE type = 'BS'`)
	assert.Empty(t, f.find(t, gr1(), 0))
}

// TestFindForecast は、放送ごとの録れる見込みを確認する。地上波のチューナーは 1 本だけある。
func TestFindForecast(t *testing.T) {
	t.Parallel()

	f := newFixture(t,
		airing(gr1(), target, time.Hour, title),
		// 501 は、先に始まる 601 の予約とチューナーを取り合う。
		airing(gr2(), 501, 24*time.Hour+15*time.Minute, title), airing(gr3(), 601, 24*time.Hour, "昼の番組"),
		airing(gr2(), 502, 48*time.Hour, title),
		airing(gr2(), 503, 72*time.Hour, title),
		airing(gr2(), 504, 96*time.Hour, title),
	)
	rival := f.reserve(t, gr3(), 601, true)
	// 予約の優先度を決めておき、録画設定の既定値が変わっても動かないようにする。
	f.exec(t, `UPDATE reservations SET settings = '{"priority": 0}' WHERE id = $1`, rival)
	f.reserve(t, gr2(), 503, true)
	f.reserve(t, gr2(), 504, false)
	ok := &alternative.Forecast{State: domain.AssignmentStateOK, Worsened: []uuid.UUID{}}

	tests := []struct {
		name     string
		priority int
		// rivaled は、601 の予約と取り合う 501 の見込み。
		rivaled *alternative.Forecast
	}{
		{name: "優先度が同じなら、今の予約に譲る", priority: 0, rivaled: &alternative.Forecast{State: domain.AssignmentStatePartial, Worsened: []uuid.UUID{}}},
		{name: "既定の優先度が高ければ、録れるが、今の予約が悪くなる", priority: 5, rivaled: &alternative.Forecast{State: domain.AssignmentStateOK, Worsened: []uuid.UUID{rival}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := f.find(t, gr1(), tt.priority)
			require.Equal(t, []int64{501, 502, 503, 504}, eventIDs(got))
			assert.Equal(t, tt.rivaled, got[0].Forecast)
			assert.Equal(t, ok, got[1].Forecast)
			assert.Equal(t, ok, got[2].Forecast)
			// 無効にした予約は割り当ての対象でないので、見込みを出さない。
			assert.Nil(t, got[3].Forecast)
		})
	}
}

// failedRecording は、now の前日に放送した、TestFindForRecording の録画。
type failedRecording struct {
	name     string
	reserved *string
	state    string
	// eventID は、番組の eventId。時刻予約の録画では nil。
	eventID *int64
	// described は、毎週同じ番組紹介の概要があるかどうか。
	described bool
}

// record は、録画 r を足し、録画の ID を返す。
func (f *fixture) record(t *testing.T, r *failedRecording) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	start := now().Add(-24 * time.Hour)
	description := ""
	if r.described {
		description = described(airing(gr1(), target, 0, r.name)).Description
	}
	f.exec(t, `INSERT INTO recordings (id, service_id, event_id, name, reserved_name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $7, $7, $7)`,
		recordingID, gr1().id(), r.eventID, r.name, r.reserved, description, start, start.Add(30*time.Minute), r.state)

	return recordingID
}

// findForRecording は、録画 recordingID を録り直せる放送を返す。
func (f *fixture) findForRecording(t *testing.T, recordingID uuid.UUID) []*alternative.Broadcast {
	t.Helper()

	defaults := func(context.Context, sqlc.DBTX) (*domain.RecordingSettings, error) {
		return domain.DefaultRecordingSettings(), nil
	}
	got, err := alternative.FindForRecording(t.Context(), f.pool, defaults, recordingID, now(), false)
	require.NoError(t, err)

	return got
}

// TestFindForRecording は、失敗したか欠けた録画だけで、同じエピソードの録り直せる放送を返すことを確認する (設計書 4.4)。
func TestFindForRecording(t *testing.T) {
	t.Parallel()

	const failed = "failed"
	eventID := new(int64(target))
	tests := []struct {
		name      string
		recording failedRecording
		programs  []*faketuner.Program
		want      []int64
	}{
		{name: "失敗", recording: failedRecording{name: title, reserved: nil, state: failed, eventID: eventID, described: false}, programs: nil, want: []int64{501, 502}},
		{name: "途切れあり", recording: failedRecording{name: title, reserved: nil, state: "partial", eventID: eventID, described: false}, programs: nil, want: []int64{501, 502}},
		{name: "ドロップあり", recording: failedRecording{name: title, reserved: nil, state: "completed_with_errors", eventID: eventID, described: false}, programs: nil, want: []int64{501, 502}},
		{name: "時刻予約", recording: failedRecording{name: title, reserved: nil, state: failed, eventID: nil, described: false}, programs: nil, want: []int64{501, 502}},
		{name: "完了", recording: failedRecording{name: title, reserved: nil, state: "completed", eventID: eventID, described: false}, programs: nil, want: []int64{}},
		{name: "録画中", recording: failedRecording{name: title, reserved: nil, state: "recording", eventID: eventID, described: false}, programs: nil, want: []int64{}},
		{name: "中止", recording: failedRecording{name: title, reserved: nil, state: "stopped", eventID: eventID, described: false}, programs: nil, want: []int64{}},
		{name: "エピソードの分からない録画", recording: failedRecording{name: "ニュース", reserved: nil, state: failed, eventID: eventID, described: false}, programs: nil, want: []int64{}},
		{
			// 番組情報は差し替わった番組のものなので、本来の番組の放送を探す。
			name:      "別の番組に差し替わった録画",
			recording: failedRecording{name: "砂の港 #4", reserved: new(title), state: "partial", eventID: eventID, described: false}, programs: nil, want: []int64{501, 502},
		},
		{
			name:      "毎週同じ概要は、同じエピソードの根拠にしない",
			recording: failedRecording{name: "夜の霧笛の港 #4", reserved: nil, state: failed, eventID: eventID, described: true},
			programs:  []*faketuner.Program{described(airing(gr2(), 504, 24*time.Hour, "霧笛の港 #6")), described(airing(gr2(), 505, 48*time.Hour, "霧笛の港 #5"))},
			want:      []int64{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, append([]*faketuner.Program{
				airing(gr2(), 501, 24*time.Hour+30*time.Minute, title), airing(bs(), 502, 72*time.Hour, "[再]"+title),
				airing(gr1(), 503, 26*time.Hour, "霧笛の港 #5"), airing(gr3(), 506, 27*time.Hour, "砂の港 #4"),
			}, tt.programs...)...)
			assert.Equal(t, tt.want, eventIDs(f.findForRecording(t, f.record(t, &tt.recording))))
		})
	}
}

// TestFindForRecordingReusedEventID は、終わった録画の eventId が、同じサービスの後の放送に使い回されても、その放送を返すことを確認する (#2381 と同じ)。
func TestFindForRecordingReusedEventID(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr1(), target, 24*time.Hour, title))
	recordingID := f.record(t, &failedRecording{name: title, reserved: nil, state: "failed", eventID: new(int64(target)), described: false})
	assert.Equal(t, []int64{target}, eventIDs(f.findForRecording(t, recordingID)))
}

// TestFindForRecordingBeforeStart は、番組が始まる前に失敗した録画では、録画した番組そのものを返さないことを確認する。
func TestFindForRecordingBeforeStart(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr1(), target, time.Minute, title), airing(gr2(), 501, 24*time.Hour, title))
	recordingID := f.record(t, &failedRecording{name: title, reserved: nil, state: "failed", eventID: new(int64(target)), described: false})
	f.exec(t, `UPDATE recordings SET start_at = $2, end_at = $3 WHERE id = $1`, recordingID, now().Add(time.Minute), now().Add(31*time.Minute))
	assert.Equal(t, []int64{501}, eventIDs(f.findForRecording(t, recordingID)))
}

// TestFindForRecordingMissing は、消えた録画では、エラーにせず空を返すことを確認する。
func TestFindForRecordingMissing(t *testing.T) {
	t.Parallel()

	f := newFixture(t, airing(gr2(), 501, 24*time.Hour, title))
	assert.Empty(t, f.findForRecording(t, id.New()))
}
