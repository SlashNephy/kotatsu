package rule_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	// bsNetworkID と bsServiceID は、faketuner.DefaultOptions の BS のサービス (こたつ BS)。
	bsNetworkID = 4
	bsServiceID = 101
	// episodeName は、同じエピソードをまとめるテストの番組名。
	episodeName = "灯台の地図 #3「霧笛」"
)

func bsServiceItemID() int64 {
	return faketuner.ServiceItemID(bsNetworkID, bsServiceID)
}

// episodeProgram は、testNow から offset 後に始まる、1 時間の番組を返す。
func episodeProgram(networkID, serviceID, eventID int, offset time.Duration, name string) *faketuner.Program {
	return &faketuner.Program{
		ID: faketuner.ProgramID(networkID, serviceID, eventID), EventID: eventID, ServiceID: serviceID, NetworkID: networkID,
		StartAt: testNow().Add(offset).UnixMilli(), Duration: time.Hour.Milliseconds(), IsFree: true, Name: name, Description: "",
		RelatedItems: []*faketuner.RelatedItem{},
	}
}

// earlyAndLateEpisodes は、同じエピソードを、地上波で 5 時間後 (eventId 300) と、BS で 29 時間後 (eventId 400) に流す番組。
func earlyAndLateEpisodes() []*faketuner.Program {
	return []*faketuner.Program{
		episodeProgram(grNetworkID, grServiceID, 300, 5*time.Hour, episodeName),
		episodeProgram(bsNetworkID, bsServiceID, 400, 29*time.Hour, "灯台の地図 #3"),
	}
}

// createEpisodeRule は、地上波と BS の「灯台の地図」を予約するルールを作る。
func (f *engineFixture) createEpisodeRule(tb testing.TB, bundle bool) *rule.Rule {
	tb.Helper()

	return f.createRule(tb, `灯台の地図`, func(in *rule.Input) {
		in.Conditions.ServiceIDs = []int64{serviceID(), bsServiceItemID()}
		in.BundleSameEpisodes = bundle
	})
}

// reservedEpisodes は、予約した「灯台の地図」の番組の eventId と、予約が有効かどうかを返す。
func (f *engineFixture) reservedEpisodes(t *testing.T) map[int64]bool {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT event_id, enabled FROM reservations WHERE name LIKE '灯台の地図%'")
	require.NoError(t, err)
	defer rows.Close()
	reserved := map[int64]bool{}
	for rows.Next() {
		var (
			eventID int64
			enabled bool
		)
		require.NoError(t, rows.Scan(&eventID, &enabled))
		reserved[eventID] = enabled
	}
	require.NoError(t, rows.Err())

	return reserved
}

// TestEngineBundlesSameEpisodes は、同じエピソードをまとめるルールが、局をまたいだ同じエピソードのうち、最初の放送だけを予約することを確認する (#1498)。
func TestEngineBundlesSameEpisodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		bundle bool
		// otherRule は、同じエピソードをまとめないルールにも、BS の放送を一致させるかどうか。
		otherRule bool
		want      map[int64]bool
	}{
		{name: "最初の放送だけを予約する", bundle: true, otherRule: false, want: map[int64]bool{300: true}},
		{name: "束ねないルールは、どちらも予約する", bundle: false, otherRule: false, want: map[int64]bool{300: true, 400: true}},
		{name: "束ねない別のルールも一致すれば、そのルールが予約する", bundle: true, otherRule: true, want: map[int64]bool{300: true, 400: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, earlyAndLateEpisodes()...)
			f.createEpisodeRule(t, tt.bundle)
			if tt.otherRule {
				f.createRule(t, `灯台の地図`, func(in *rule.Input) { in.Conditions.ServiceIDs = []int64{bsServiceItemID()} })
			}
			f.run(t)

			assert.Equal(t, tt.want, f.reservedEpisodes(t))
		})
	}
}

// TestEngineBundlesSeveralEpisodes は、複数の話数を書いた放送を、同じ話数を書いた放送とだけ、同じエピソードとしてまとめることを確認する。
func TestEngineBundlesSeveralEpisodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// recorded は、録画済みの番組名。空なら録画がない。
		recorded string
		want     map[int64]bool
	}{
		{name: "再放送は予約しない", recorded: "", want: map[int64]bool{300: true, 302: true}},
		{name: "同じ話数を録画済みなら、どの放送も予約しない", recorded: "灯台の地図 第1話~第3話", want: map[int64]bool{302: true}},
		{name: "最初の話数だけを録画済みなら、予約する", recorded: "灯台の地図 #1", want: map[int64]bool{300: true, 302: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t,
				episodeProgram(grNetworkID, grServiceID, 300, 5*time.Hour, "灯台の地図　＃１～＃３"),
				episodeProgram(grNetworkID, grServiceID, 301, 29*time.Hour, "灯台の地図　＃１～３【一挙放送】"),
				episodeProgram(grNetworkID, grServiceID, 302, 53*time.Hour, "灯台の地図　＃４～＃６"),
			)
			if tt.recorded != "" {
				start := testNow().Add(-24 * time.Hour)
				_, err := f.pool.Exec(t.Context(),
					`INSERT INTO recording_history (id, service_id, title_key, name, imported, start_at, end_at, created_at)
					VALUES ($1, $2, $3, $4, false, $5, $6, $6)`,
					id.New(), faketuner.ServiceItemID(grNetworkID, subServiceID), rule.TitleKey(tt.recorded), tt.recorded, start, start.Add(time.Hour))
				require.NoError(t, err)
			}
			f.createEpisodeRule(t, true)
			f.run(t)

			assert.Equal(t, tt.want, f.reservedEpisodes(t))
		})
	}
}

// TestEngineReservesEpisodesWithoutNumber は、話数がなく番組名とサブタイトルが同じ放送を、時間が重なるときだけ同じエピソードとしてまとめることを確認する。
// 毎日同じサブタイトルで流れる番組は、エピソードが違っても番組名が変わらないからである。
func TestEngineReservesEpisodesWithoutNumber(t *testing.T) {
	t.Parallel()

	const name = "灯台の地図「あさの霧笛」"
	tests := []struct {
		name string
		// simulcast は、最初の放送と同じ時刻に、BS でも流すかどうか。
		simulcast bool
		// recordingEnd は、同じ番組名の録画中の録画が終わる、testNow からの時間。0 なら録画がない。
		recordingEnd time.Duration
		want         map[int64]bool
	}{
		{name: "毎日の放送は、どれも予約する", want: map[int64]bool{300: true, 301: true, 302: true}},
		{name: "同じ時刻の放送は、1 本だけを予約する", simulcast: true, want: map[int64]bool{400: true, 301: true, 302: true}},
		{name: "録画中の録画と時間が重ならなければ、予約する", recordingEnd: time.Hour, want: map[int64]bool{300: true, 301: true, 302: true}},
		{name: "録画中の録画と時間が重なれば、予約しない", recordingEnd: 5*time.Hour + 30*time.Minute, want: map[int64]bool{301: true, 302: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			programs := []*faketuner.Program{
				episodeProgram(grNetworkID, grServiceID, 300, 5*time.Hour, name),
				episodeProgram(grNetworkID, grServiceID, 301, 29*time.Hour, name),
				episodeProgram(grNetworkID, grServiceID, 302, 53*time.Hour, name),
			}
			if tt.simulcast {
				programs = append(programs, episodeProgram(bsNetworkID, bsServiceID, 400, 5*time.Hour, name))
			}
			f := newEngineFixture(t, programs...)
			if tt.recordingEnd != 0 {
				start := testNow().Add(-time.Hour)
				_, err := f.pool.Exec(t.Context(),
					`INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
					VALUES ($1, $2, $3, '', $4, $5, 'recording', $4, $4, $4)`,
					id.New(), faketuner.ServiceItemID(grNetworkID, subServiceID), name, start, testNow().Add(tt.recordingEnd))
				require.NoError(t, err)
			}
			f.createEpisodeRule(t, true)
			f.run(t)

			assert.Equal(t, tt.want, f.reservedEpisodes(t))
		})
	}
}

// TestEngineSkipsRecordedEpisodes は、同じエピソードを「録画済みのエピソードを見る期間」の内に録っていれば、どの放送も予約しないことを確認する (#1498)。
// 録画履歴は、自分で録ったものを期間で切り、ほかの録画ソフトからインポートしたものは切らない。録画中の録画も数える。
func TestEngineSkipsRecordedEpisodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// started は、録画済みのエピソードの録画が始まった、testNow からの時間。
		started  time.Duration
		imported bool
		// recording は、録画履歴でなく、録画中の録画として入れるかどうか。
		recording bool
		want      map[int64]bool
	}{
		{name: "期間の内に録った", started: -rule.RecordedEpisodeWindow + time.Minute, want: map[int64]bool{}},
		{name: "期間より前に録った", started: -rule.RecordedEpisodeWindow - time.Minute, want: map[int64]bool{300: true}},
		{name: "インポートした履歴は期間で切らない", started: -rule.RecordedEpisodeWindow - time.Minute, imported: true, want: map[int64]bool{}},
		{name: "録画中の録画も数える", started: -10 * time.Minute, recording: true, want: map[int64]bool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, earlyAndLateEpisodes()...)
			start := testNow().Add(tt.started)
			// 録画済みのエピソードは、別の局で、サブタイトルを書かずに流れた同じエピソードとする。
			const recordedName = "灯台の地図 #3"
			var err error
			if tt.recording {
				_, err = f.pool.Exec(t.Context(),
					`INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
					VALUES ($1, $2, $3, '', $4, $5, 'recording', $4, $4, $4)`,
					id.New(), faketuner.ServiceItemID(grNetworkID, subServiceID), recordedName, start, start.Add(time.Hour))
			} else {
				_, err = f.pool.Exec(t.Context(),
					`INSERT INTO recording_history (id, service_id, title_key, name, imported, start_at, end_at, created_at)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
					id.New(), faketuner.ServiceItemID(grNetworkID, subServiceID), rule.TitleKey(recordedName), recordedName, tt.imported, start, start.Add(time.Hour))
			}
			require.NoError(t, err)
			f.createEpisodeRule(t, true)
			f.run(t)

			assert.Equal(t, tt.want, f.reservedEpisodes(t))
		})
	}
}

// TestEngineKeepsNextEpisodeWhenConflicting は、選んだ放送が割り当てで競合なら、それも予約したまま、次の放送も予約することを確認する (#1498)。
// 競合の結果は前回の割り当てで決まるので、次の放送が予約されるのは次の照合からである。
func TestEngineKeepsNextEpisodeWhenConflicting(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t, earlyAndLateEpisodes()...)
	f.createEpisodeRule(t, true)
	f.run(t)
	require.Equal(t, map[int64]bool{300: true}, f.reservedEpisodes(t))

	_, err := f.pool.Exec(t.Context(), "UPDATE reservations SET assignment_state = 'conflict' WHERE event_id = 300")
	require.NoError(t, err)
	f.run(t)

	assert.Equal(t, map[int64]bool{300: true, 400: true}, f.reservedEpisodes(t))
}

// TestEngineSkipsCancelledEpisodeInBundle は、人が予約を無効にした最初の放送をまとめる前に外し、次の放送を予約することを確認する (#1498、#1504)。
// 予約を無効にした放送を選ぶと、無効の予約のまま、ほかの放送も外してしまい、同じエピソードをどこでも録らなくなる。
func TestEngineSkipsCancelledEpisodeInBundle(t *testing.T) {
	t.Parallel()

	f := newEngineFixture(t, earlyAndLateEpisodes()...)
	f.createEpisodeRule(t, true)
	f.run(t)
	require.NoError(t, f.reservations.Delete(t.Context(), f.pool, f.user, f.reservationOf(t, 300).ID))
	f.run(t)

	assert.Equal(t, map[int64]bool{300: false, 400: true}, f.reservedEpisodes(t))
}

// TestEngineRemovesBundledReservations は、予約した後に同じエピソードの早い放送が番組表に入ったときと、同じエピソードを録り終えたときに、
// 外れた予約を引っ込めることを確認する (#1498)。
func TestEngineRemovesBundledReservations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		recorded bool
		want     map[int64]bool
	}{
		{name: "早い放送が入れば、遅い放送の予約を消す", recorded: false, want: map[int64]bool{300: true}},
		{name: "録り終えたら消す", recorded: true, want: map[int64]bool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newEngineFixture(t, episodeProgram(bsNetworkID, bsServiceID, 400, 20*time.Hour, "灯台の地図 #3"))
			f.createEpisodeRule(t, true)
			f.run(t)
			require.Equal(t, map[int64]bool{400: true}, f.reservedEpisodes(t))

			if tt.recorded {
				_, err := f.pool.Exec(t.Context(),
					`INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $6)`,
					id.New(), serviceID(), rule.TitleKey(episodeName), episodeName, testNow().Add(-2*time.Hour), testNow().Add(-time.Hour))
				require.NoError(t, err)
			} else {
				f.fake.AddProgram(episodeProgram(grNetworkID, grServiceID, 300, 5*time.Hour, episodeName))
				_, err := f.reconciler.SyncAll(t.Context())
				require.NoError(t, err)
			}
			f.run(t)

			assert.Equal(t, tt.want, f.reservedEpisodes(t))
		})
	}
}

// TestFindSkippedEpisodes は、同じエピソードのまとめで予約しなかった番組を、理由と一緒に返すことを確認する (#1498)。
func TestFindSkippedEpisodes(t *testing.T) {
	t.Parallel()

	location, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)

	t.Run("別の放送で録る", func(t *testing.T) {
		t.Parallel()

		f := newEngineFixture(t, earlyAndLateEpisodes()...)
		r := f.createEpisodeRule(t, true)
		f.run(t)

		skipped, err := rule.FindSkippedDuplicates(t.Context(), f.pool, f.clock, location)
		require.NoError(t, err)
		require.Len(t, skipped, 1)
		assert.Equal(t, &rule.SkippedDuplicate{
			ServiceID: bsServiceItemID(), EventID: 400, Rules: []*rule.SkippedRule{{ID: r.ID, Name: r.Name}},
			Reason: rule.SkipReasonOtherBroadcast, LastRecordedAt: nil, Recorded: nil,
			Instead: &rule.SkippedInstead{ServiceID: serviceID(), EventID: 300},
		}, skipped[0])
	})

	t.Run("同じエピソードを録画済み", func(t *testing.T) {
		t.Parallel()

		f := newEngineFixture(t, earlyAndLateEpisodes()...)
		end := testNow().Add(-time.Hour).UTC()
		_, err := f.pool.Exec(t.Context(),
			`INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $6)`,
			id.New(), serviceID(), rule.TitleKey(episodeName), episodeName, end.Add(-time.Hour), end)
		require.NoError(t, err)
		f.createEpisodeRule(t, true)
		f.run(t)

		skipped, err := rule.FindSkippedDuplicates(t.Context(), f.pool, f.clock, location)
		require.NoError(t, err)
		require.Len(t, skipped, 2)
		for _, s := range skipped {
			assert.Equal(t, rule.SkipReasonRecordedEpisode, s.Reason)
			assert.Equal(t, &rule.SkippedRecording{ServiceID: serviceID(), Name: episodeName, EndAt: end}, s.Recorded)
			require.NotNil(t, s.LastRecordedAt)
			assert.True(t, end.Equal(*s.LastRecordedAt))
			assert.Nil(t, s.Instead)
		}
	})

	t.Run("同じエピソードを複数録画済みなら、終わりが新しい録画を返す", func(t *testing.T) {
		t.Parallel()

		// 入れた順に返ると古い録画を選ぶので、古い録画を先に入れる (#1985)。
		f := newEngineFixture(t, earlyAndLateEpisodes()...)
		older := testNow().Add(-3 * time.Hour).UTC()
		newer := testNow().Add(-time.Hour).UTC()
		for _, end := range []time.Time{older, newer} {
			_, err := f.pool.Exec(t.Context(),
				`INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $6)`,
				id.New(), serviceID(), rule.TitleKey(episodeName), episodeName, end.Add(-time.Hour), end)
			require.NoError(t, err)
		}
		f.createEpisodeRule(t, true)
		f.run(t)

		skipped, err := rule.FindSkippedDuplicates(t.Context(), f.pool, f.clock, location)
		require.NoError(t, err)
		require.Len(t, skipped, 2)
		for _, s := range skipped {
			assert.Equal(t, &rule.SkippedRecording{ServiceID: serviceID(), Name: episodeName, EndAt: newer}, s.Recorded)
		}
	})
}

// TestEngineBundlesAnimeEpisodes は、番組名の書き方が揃わなくても、しょぼいカレンダーの同じエピソードに結びついた放送をまとめ、
// 同じエピソードに結びついた録画中の録画があれば、どれも予約しないことを確認する (#1498、設計書 3.8)。
func TestEngineBundlesAnimeEpisodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		recording bool
		want      map[int64]bool
	}{
		{name: "同じエピソードの放送は、最初の放送だけを予約する", recording: false, want: map[int64]bool{300: true}},
		{name: "同じエピソードを録画中なら、どれも予約しない", recording: true, want: map[int64]bool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 番組名からは、どちらも話数を読めず、作品名も揃わない。
			f := newEngineFixture(t,
				episodeProgram(grNetworkID, grServiceID, 300, 5*time.Hour, "灯台の地図"),
				episodeProgram(bsNetworkID, bsServiceID, 400, 29*time.Hour, "灯台の地図 リマスター版"))
			link := func(serviceID int64, offset time.Duration, eventID int) {
				start := testNow().Add(offset)
				_, err := f.pool.Exec(t.Context(),
					"INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at) VALUES ($1, $2, $3, $2)", serviceID, start, eventID)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), `INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
					VALUES ($1, $2, 0, 'syobocal', 100, 3, 3, false, false)`, serviceID, start)
				require.NoError(t, err)
			}
			link(serviceID(), 5*time.Hour, 300)
			link(bsServiceItemID(), 29*time.Hour, 400)
			if tt.recording {
				recordingID := id.New()
				start := testNow().Add(-10 * time.Minute)
				_, err := f.pool.Exec(t.Context(),
					`INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
					VALUES ($1, $2, '別の書き方の番組名', '', $3, $4, 'recording', $3, $3, $3)`,
					recordingID, faketuner.ServiceItemID(grNetworkID, subServiceID), start, start.Add(time.Hour))
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), "INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, $2)", recordingID, start)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
					VALUES ($1, 0, 'syobocal', 100, 3, 3, false, false)`, recordingID)
				require.NoError(t, err)
			}
			f.createEpisodeRule(t, true)
			f.run(t)

			assert.Equal(t, tt.want, f.reservedEpisodes(t))
		})
	}
}
