package nextepisode_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/nextepisode"
)

// recordedEpisode は、話数 number の、完了した録画の候補。number は ID にも使い、dup で同じ話数の録画を見分ける。
func recordedEpisode(number float64, dup byte) *nextepisode.RecordedEpisode {
	return &nextepisode.RecordedEpisode{
		RecordingID: uuid.UUID{byte(number * 2), dup}, Number: number, State: domain.RecordingStateCompleted,
		ScrambleWarning: false, JudgedDrops: 0, StartAt: findNow(),
	}
}

func with(e *nextepisode.RecordedEpisode, change func(e *nextepisode.RecordedEpisode)) *nextepisode.RecordedEpisode {
	change(e)

	return e
}

func state(s domain.RecordingState) func(e *nextepisode.RecordedEpisode) {
	return func(e *nextepisode.RecordedEpisode) { e.State = s }
}

// TestPickRecorded は、録ってある録画から次のエピソードを選ぶ決まり (#3273、設計書 4.4) を確認する。
func TestPickRecorded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		candidates []*nextepisode.RecordedEpisode
		// want は、選ぶ候補の添字。選ばないなら -1。
		want int
	}{
		{name: "候補がない", candidates: []*nextepisode.RecordedEpisode{}, want: -1},
		{name: "前のエピソードと同じ話数だけなら選ばない", candidates: []*nextepisode.RecordedEpisode{recordedEpisode(2, 0), recordedEpisode(3, 0)}, want: -1},
		{name: "話数の最も小さい後のエピソードを選ぶ", candidates: []*nextepisode.RecordedEpisode{recordedEpisode(6, 0), recordedEpisode(4, 0), recordedEpisode(5, 0)}, want: 1},
		{name: "次の話数の録画がなければ、その後のエピソードを選ぶ", candidates: []*nextepisode.RecordedEpisode{recordedEpisode(7, 0), recordedEpisode(5, 0)}, want: 1},
		{name: "小数の話数も順に並べる", candidates: []*nextepisode.RecordedEpisode{recordedEpisode(4, 0), recordedEpisode(3.5, 0)}, want: 1},
		{
			name: "失敗した録画と録画中の録画は選ばない",
			candidates: []*nextepisode.RecordedEpisode{
				with(recordedEpisode(4, 0), state(domain.RecordingStateFailed)), with(recordedEpisode(5, 0), state(domain.RecordingStateRecording)), recordedEpisode(6, 0),
			},
			want: 2,
		},
		{
			name: "乱れた録画しかなくても、話数の順を優先する",
			candidates: []*nextepisode.RecordedEpisode{
				recordedEpisode(5, 0), with(recordedEpisode(4, 0), state(domain.RecordingStatePartial)),
			},
			want: 1,
		},
		{
			name: "同じ話数なら、完了、ドロップあり、途切れあり、中止の順に選ぶ",
			candidates: []*nextepisode.RecordedEpisode{
				with(recordedEpisode(4, 0), state(domain.RecordingStateStopped)), with(recordedEpisode(4, 1), state(domain.RecordingStatePartial)),
				with(recordedEpisode(4, 2), state(domain.RecordingStateCompletedWithErrors)), recordedEpisode(4, 3),
			},
			want: 3,
		},
		{
			name: "同じ話数の、ドロップありと、途切れありなら、ドロップありを選ぶ",
			candidates: []*nextepisode.RecordedEpisode{
				with(recordedEpisode(4, 0), state(domain.RecordingStatePartial)), with(recordedEpisode(4, 1), state(domain.RecordingStateCompletedWithErrors)),
			},
			want: 1,
		},
		{
			name: "同じ話数の、中止と途切れありなら、途切れありを選ぶ",
			candidates: []*nextepisode.RecordedEpisode{
				with(recordedEpisode(4, 0), state(domain.RecordingStateStopped)), with(recordedEpisode(4, 1), state(domain.RecordingStatePartial)),
			},
			want: 1,
		},
		{
			name: "同じ話数なら、スクランブルの警告のない録画を、状態より優先する",
			candidates: []*nextepisode.RecordedEpisode{
				with(recordedEpisode(4, 0), func(e *nextepisode.RecordedEpisode) { e.ScrambleWarning = true }),
				with(recordedEpisode(4, 1), state(domain.RecordingStatePartial)),
			},
			want: 1,
		},
		{
			name: "同じ話数で状態も同じなら、判定対象のドロップの少ない録画を選ぶ",
			candidates: []*nextepisode.RecordedEpisode{
				with(recordedEpisode(4, 0), func(e *nextepisode.RecordedEpisode) {
					e.State, e.JudgedDrops = domain.RecordingStateCompletedWithErrors, 20
				}),
				with(recordedEpisode(4, 1), func(e *nextepisode.RecordedEpisode) {
					e.State, e.JudgedDrops = domain.RecordingStateCompletedWithErrors, 3
				}),
			},
			want: 1,
		},
		{
			name: "ほかがすべて同じなら、放送の早い録画を選ぶ",
			candidates: []*nextepisode.RecordedEpisode{
				recordedEpisode(4, 0), with(recordedEpisode(4, 1), func(e *nextepisode.RecordedEpisode) { e.StartAt = findNow().Add(-time.Hour) }),
			},
			want: 1,
		},
		{name: "放送の時刻も同じなら、並びによらず ID の小さい録画を選ぶ", candidates: []*nextepisode.RecordedEpisode{recordedEpisode(4, 1), recordedEpisode(4, 0)}, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := nextepisode.PickRecorded(3, tt.candidates)
			if tt.want < 0 {
				assert.Nil(t, got)

				return
			}
			assert.Same(t, tt.candidates[tt.want], got)
		})
	}
}

// linkAnime は、録画 recordingID を、しょぼいカレンダーの作品 animeTID の話数 counts のエピソードに結びつける。
func (f *findFixture) linkAnime(t *testing.T, recordingID uuid.UUID, counts ...float64) {
	t.Helper()

	f.exec(t, `INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, $2)`, recordingID, findNow())
	for i, count := range counts {
		f.exec(t, `INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
			VALUES ($1, $2, 'syobocal', $3, $4, $4, false, false)`, recordingID, i, animeTID, count)
	}
}

// addSeriesRecording は、シリーズ名のカラムを埋めた録画を足す。
func (f *findFixture) addSeriesRecording(t *testing.T, name, series string) uuid.UUID {
	t.Helper()

	recordingID := f.addRecording(t, name)
	f.exec(t, `UPDATE recordings SET series = $2 WHERE id = $1`, recordingID, series)

	return recordingID
}

// fixtureRecording は、FindRecorded のテストの録画。
type fixtureRecording struct {
	name   string
	series *string
	anime  []float64
	// season と drama は、結びつける TMDB のシーズンとエピソードの番号。結びつけなければ 0。
	season, drama int32
}

func titled(name, series string) *fixtureRecording {
	return &fixtureRecording{name: name, series: &series, anime: nil, season: 0, drama: 0}
}

func matched(r *fixtureRecording, counts ...float64) *fixtureRecording {
	r.anime = counts

	return r
}

func dramaOf(season, episode int32) *fixtureRecording {
	const name = "夜明けの診療所"

	return &fixtureRecording{name: name, series: new(name), anime: nil, season: season, drama: episode}
}

// TestFindRecorded は、録ってある録画から、次のエピソードの録画を DB から探すことを確認する (#3273)。
// 録画履歴には何も書かない。履歴に入らない録画 (ドロップの多い録画など) も探すためである。
func TestFindRecorded(t *testing.T) {
	t.Parallel()

	const lighthouse = "灯台の地図"
	tests := []struct {
		name    string
		current *fixtureRecording
		others  []*fixtureRecording
		// want は、見つかる others の添字。見つからなければ -1。
		want int
	}{
		{
			name: "シリーズ名と話数で探す", current: titled("霧笛の港 #3", harbor),
			others: []*fixtureRecording{titled("霧笛の港 #5", harbor), titled("霧笛の港　＃４🈑", harbor), titled("霧笛の港 #2", harbor)}, want: 1,
		},
		{
			name: "話数は数値として比較し、9 話の次に 10 話を選ぶ", current: titled("霧笛の港 #9", harbor),
			others: []*fixtureRecording{titled("霧笛の港 #11", harbor), titled("霧笛の港 #10", harbor), titled("霧笛の港 #1", harbor)}, want: 1,
		},
		{
			name: "別の期のエピソードは選ばない", current: titled("霧笛の港 #3", harbor),
			others: []*fixtureRecording{titled("霧笛の港 第2期 #4", "霧笛の港第2期")}, want: -1,
		},
		{
			name: "シリーズ名のカラムを埋めていない録画も探す", current: titled("霧笛の港 #3", harbor),
			others: []*fixtureRecording{
				{name: "潮騒の宿 #4", series: nil, anime: nil, season: 0, drama: 0},
				{name: "霧笛の港 #4", series: nil, anime: nil, season: 0, drama: 0},
			},
			want: 1,
		},
		{
			name: "話数を読めない録画では探さない", current: titled("霧笛の港", harbor),
			others: []*fixtureRecording{titled("霧笛の港 #4", harbor)}, want: -1,
		},
		{
			name: "話数を読めない録画と、複数の話数を書いた録画は選ばない", current: titled("霧笛の港 #3", harbor),
			others: []*fixtureRecording{titled(harbor, harbor), titled("霧笛の港 #4~#6", harbor)}, want: -1,
		},
		{
			name: "結びつきのない録画の次は、しょぼいカレンダーに結びついた録画もシリーズ名で選ぶ", current: titled("灯台の地図 #3", lighthouse),
			others: []*fixtureRecording{matched(titled("灯台の地図 #4", lighthouse), 16)}, want: 0,
		},
		{
			name: "番組名にサブタイトルが入る作品は、サブタイトルを除いた作品名でまとめる", current: titled("霧笛の港 灯台守 #3", "霧笛の港灯台守"),
			others: []*fixtureRecording{titled("霧笛の港 #1", harbor), titled("霧笛の港 潮騒 #4", "霧笛の港潮騒"), titled("霧笛の港町 旅路 #4", "霧笛の港町旅路")}, want: 1,
		},
		{
			name: "枠の名前だけの、話数のない録画では、同じ枠の別の作品をまとめない", current: titled("連続劇場 霧の駅 #3", "連続劇場霧の駅"),
			others: []*fixtureRecording{titled("連続劇場", "連続劇場"), titled("連続劇場 別の作品 #4", "連続劇場別の作品")}, want: -1,
		},
		{
			name: "サブタイトルのないエピソードの録画の次も、サブタイトルのあるエピソードを選ぶ", current: titled("霧笛の港 #3", harbor),
			others: []*fixtureRecording{titled("霧笛の港 潮騒 #4", "霧笛の港潮騒")}, want: 0,
		},
		{
			name: "しょぼいカレンダーに結びついた録画は、番組名でなく TID と話数で探す", current: matched(titled("灯台の地図 #1", lighthouse), 13),
			others: []*fixtureRecording{
				titled("灯台の地図 #2", lighthouse), matched(titled("アニメ・灯台の地図 第3話", lighthouse), 15), matched(titled("灯台の地図 #2", lighthouse), 14),
			},
			want: 2,
		},
		{
			name: "2 話をまとめた録画は、どちらも後のエピソードのときだけ選ぶ", current: matched(titled("灯台の地図 #1", lighthouse), 1),
			others: []*fixtureRecording{matched(titled("灯台の地図", lighthouse), 1, 2), matched(titled("灯台の地図", lighthouse), 3, 4)}, want: 1,
		},
		{
			name: "話数を読めないドラマは、TMDB のシーズンとエピソードの番号で探す", current: dramaOf(1, 3),
			others: []*fixtureRecording{dramaOf(2, 1), dramaOf(1, 5), dramaOf(1, 4), dramaOf(1, 2)}, want: 2,
		},
		{
			name: "今のシーズンの後のエピソードがなければ、次のシーズンの第 1 話を選ぶ", current: dramaOf(1, 3),
			others: []*fixtureRecording{dramaOf(2, 2), dramaOf(2, 1), dramaOf(3, 1)}, want: 1,
		},
		{
			name: "次のシーズンの第 1 話がなければ、途中のエピソードは選ばない", current: dramaOf(1, 3),
			others: []*fixtureRecording{dramaOf(2, 2)}, want: -1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFindFixture(t, []*faketuner.Program{})
			add := func(r *fixtureRecording) uuid.UUID {
				recordingID := f.addRecording(t, r.name)
				f.exec(t, `UPDATE recordings SET series = $2 WHERE id = $1`, recordingID, r.series)
				if len(r.anime) > 0 {
					f.linkAnime(t, recordingID, r.anime...)
				}
				if r.drama > 0 {
					f.linkDrama(t, recordingID, dramaSeries, r.drama)
					f.exec(t, `UPDATE recording_drama_matches SET season_number = $2 WHERE recording_id = $1`, recordingID, r.season)
				}

				return recordingID
			}
			current := add(tt.current)
			ids := make([]uuid.UUID, 0, len(tt.others))
			for _, r := range tt.others {
				ids = append(ids, add(r))
			}

			got, found, err := nextepisode.FindRecorded(t.Context(), f.pool, current)
			require.NoError(t, err)
			assert.Equal(t, tt.want >= 0, found)
			if tt.want < 0 {
				assert.Nil(t, got)

				return
			}
			require.NotNil(t, got)
			assert.Equal(t, ids[tt.want], got.RecordingID)
		})
	}
}

// TestFindRecordedMissing は、ない録画では、次のエピソードを探さないことを確認する。
func TestFindRecordedMissing(t *testing.T) {
	t.Parallel()

	f := newFindFixture(t, []*faketuner.Program{})
	f.addSeriesRecording(t, "霧笛の港 #4", harbor)

	got, found, err := nextepisode.FindRecorded(t.Context(), f.pool, id.New())
	require.NoError(t, err)
	assert.False(t, found)
	assert.Nil(t, got)
}

// TestFindRecordedSkipsUnplayable は、録画中の録画と失敗した録画を、どの探し方でも選ばないことを確認する。
func TestFindRecordedSkipsUnplayable(t *testing.T) {
	t.Parallel()

	const lighthouse = "灯台の地図"
	tests := []struct {
		name string
		link func(t *testing.T, f *findFixture, recordingID uuid.UUID, number int)
	}{
		{name: "シリーズ名", link: func(*testing.T, *findFixture, uuid.UUID, int) {}},
		{name: "しょぼいカレンダー", link: func(t *testing.T, f *findFixture, recordingID uuid.UUID, number int) {
			t.Helper()

			f.linkAnime(t, recordingID, float64(number))
		}},
	}
	for _, tt := range tests {
		for _, state := range []domain.RecordingState{domain.RecordingStateRecording, domain.RecordingStateFailed} {
			t.Run(tt.name+"/"+string(state), func(t *testing.T) {
				t.Parallel()

				f := newFindFixture(t, []*faketuner.Program{})
				current := f.addRecording(t, "灯台の地図 #1")
				next := f.addRecording(t, "灯台の地図 #2")
				f.exec(t, `UPDATE recordings SET series = $1`, lighthouse)
				tt.link(t, f, current, 1)
				tt.link(t, f, next, 2)
				_, found, err := nextepisode.FindRecorded(t.Context(), f.pool, current)
				require.NoError(t, err)
				require.True(t, found)

				f.exec(t, `UPDATE recordings SET state = $2 WHERE id = $1`, next, state)
				_, found, err = nextepisode.FindRecorded(t.Context(), f.pool, current)
				require.NoError(t, err)
				assert.False(t, found)
			})
		}
	}
}
