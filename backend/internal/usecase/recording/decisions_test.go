package recording_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// TestExtendEnd は、番組の終了時刻が未定の間と、決まった後の、録画の終わりの延ばし方を確認する (設計書 5.1)。
func TestExtendEnd(t *testing.T) {
	t.Parallel()

	planned := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	limit := planned.Add(recording.MaxExtension)
	const margin = 10 * time.Second
	at := planned.Add
	tests := []struct {
		name string
		// undecided は終了時刻が未定か、programEnd は番組表の番組の終わり。
		undecided             bool
		programEnd            time.Time
		extendedUntil, now    time.Time
		wantEnd, wantExtended time.Time
	}{
		{name: "延長していなければ、番組が短くなっても長くなっても変えない", programEnd: at(time.Hour), now: planned, wantEnd: planned},
		{name: "未定でも、終わりが来るまでは延ばさない", undecided: true, now: at(-time.Second), wantEnd: planned},
		{
			name: "未定のまま終わりが来たら延ばす", undecided: true, now: planned,
			wantEnd: at(recording.ExtensionStep), wantExtended: at(recording.ExtensionStep),
		},
		{
			name: "延ばした終わりが来るまでは、重ねて延ばさない", undecided: true, extendedUntil: at(5 * time.Minute), now: at(5*time.Minute - time.Second),
			wantEnd: at(5 * time.Minute), wantExtended: at(5 * time.Minute),
		},
		{
			name: "延ばした終わりが来たら、また延ばす", undecided: true, extendedUntil: at(5 * time.Minute), now: at(5 * time.Minute),
			wantEnd: at(5*time.Minute + recording.ExtensionStep), wantExtended: at(5*time.Minute + recording.ExtensionStep),
		},
		{
			name: "上限を超えて延ばさない", undecided: true, extendedUntil: limit.Add(-time.Minute), now: limit.Add(-time.Minute),
			wantEnd: limit, wantExtended: limit,
		},
		{
			name: "延長の後に決まったら、番組の終わりとマージンまで録る", programEnd: at(7 * time.Minute), extendedUntil: at(10 * time.Minute), now: at(6 * time.Minute),
			wantEnd: at(7*time.Minute + margin), wantExtended: at(10 * time.Minute),
		},
		{
			name: "決まった終わりが予定の終わりより前なら、予定の終わりにする", programEnd: at(-time.Minute), extendedUntil: at(5 * time.Minute), now: at(time.Minute),
			wantEnd: planned, wantExtended: at(5 * time.Minute),
		},
		{
			name: "決まった終わりも、上限を超えない", programEnd: limit, extendedUntil: limit.Add(-time.Minute), now: limit.Add(-2 * time.Minute),
			wantEnd: limit, wantExtended: limit.Add(-time.Minute),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			end, extended := recording.ExtendEnd(
				sqlc.GetProgramEndRow{EndAt: tt.programEnd, EndUndecided: tt.undecided}, planned, tt.extendedUntil, limit, tt.now, margin,
			)
			assert.Equal(t, tt.wantEnd, end)
			assert.Equal(t, tt.wantExtended, extended)
		})
	}
}

// TestStoppedTime は、DB を待つ間に終わりを過ぎても、待った分だけ録画の終わりが遅れたり、早まったりしないことを確認する (#1073、#1549)。
func TestStoppedTime(t *testing.T) {
	t.Parallel()

	end := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name                  string
		waitedFrom, now, want time.Time
	}{
		{name: "待っていなければ、今にする", waitedFrom: end.Add(time.Second), now: end.Add(time.Second), want: end.Add(time.Second)},
		{name: "終わりの後に待ち始めたら、待ち始めた時刻にする", waitedFrom: end.Add(time.Second), now: end.Add(5 * time.Second), want: end.Add(time.Second)},
		{name: "終わりの前に待ち始めたら、終わりにする", waitedFrom: end.Add(-time.Second), now: end.Add(4 * time.Second), want: end},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, recording.StoppedTime(tt.waitedFrom, end, tt.now))
		})
	}
}

// TestRecordedBefore は、録り始めに EIT[p/f] で読んだ番組の情報で、同じエピソードを録画済みかを決めることを確認する (#1500)。
func TestRecordedBefore(t *testing.T) {
	t.Parallel()

	const service, otherService = int64(3273601024), int64(400101)
	const third, fourth = "作品 #3", "作品 #4"
	row := func(name string, episode *int32) sqlc.ListEarlierRecordedEpisodesRow {
		return sqlc.ListEarlierRecordedEpisodesRow{
			ServiceID: otherService, Name: name, Description: "", SeriesEpisode: episode, SyobocalTid: nil, AnimeCount: nil,
		}
	}
	info := func(name string, series *ts.EventSeries) *ts.EventInfo {
		return &ts.EventInfo{Name: name, Description: "", Extended: []*ts.ExtendedItem{}, Series: series}
	}
	tests := []struct {
		name string
		// epgName は番組表から読んだ番組名。epgEpisode は番組表の話数。
		epgName    string
		epgEpisode *int32
		info       *ts.EventInfo
		rows       []sqlc.ListEarlierRecordedEpisodesRow
		want       bool
	}{
		{name: "録画がない", epgName: third, info: info("", nil), rows: []sqlc.ListEarlierRecordedEpisodesRow{}, want: false},
		{name: "番組表の番組名で同じエピソード", epgName: third, info: info("", nil), rows: []sqlc.ListEarlierRecordedEpisodesRow{row(third, nil)}, want: true},
		{name: "違うエピソード", epgName: fourth, info: info("", nil), rows: []sqlc.ListEarlierRecordedEpisodesRow{row(third, nil)}, want: false},
		{
			name: "放送の番組名を、番組表の番組名より優先する", epgName: fourth, info: info(third, nil),
			rows: []sqlc.ListEarlierRecordedEpisodesRow{row(third, nil)}, want: true,
		},
		{
			name: "放送の番組名で違うエピソードと分かる", epgName: third, info: info(fourth, nil),
			rows: []sqlc.ListEarlierRecordedEpisodesRow{row(third, nil)}, want: false,
		},
		{
			name: "放送のシリーズの話数を使う", epgName: "作品", epgEpisode: new(int32(4)), info: info("", &ts.EventSeries{Episode: 3}),
			rows: []sqlc.ListEarlierRecordedEpisodesRow{row("作品", new(int32(3)))}, want: true,
		},
		{
			name: "放送のシリーズの話数が 0 なら、番組表の話数も使わない", epgName: "作品", epgEpisode: new(int32(3)), info: info("", &ts.EventSeries{Episode: 0}),
			rows: []sqlc.ListEarlierRecordedEpisodesRow{row("作品", new(int32(3)))}, want: false,
		},
		{
			name: "放送にシリーズの記述子がなければ、番組表の話数を使う", epgName: "作品", epgEpisode: new(int32(3)), info: info("", nil),
			rows: []sqlc.ListEarlierRecordedEpisodesRow{row("作品", new(int32(3)))}, want: true,
		},
		{
			name: "複数の話数を書いた放送の再放送", epgName: "作品", info: info("作品 #1~#3", nil),
			rows: []sqlc.ListEarlierRecordedEpisodesRow{row("作品 #1", nil), row("作品 第1話~第3話", nil)}, want: true,
		},
		{
			name: "複数の話数を書いた放送と、最初の話数だけの録画", epgName: "作品 #1~#3", info: info("", nil),
			rows: []sqlc.ListEarlierRecordedEpisodesRow{row("作品 #1", nil), row("作品 #1~#2", nil)}, want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
			matched, matchedService := recording.RecordedBefore(
				&sqlc.Recording{ServiceID: service, EventID: new(int64(1)), Name: tt.epgName, StartAt: start, EndAt: start.Add(30 * time.Minute)},
				&sqlc.GetRecordingEpisodeSourceRow{SeriesEpisode: tt.epgEpisode, ChannelType: "GR", SyobocalTid: nil, AnimeCount: nil},
				tt.info, tt.rows,
			)
			assert.Equal(t, tt.want, matched)
			if tt.want {
				assert.Equal(t, new(otherService), matchedService)
			} else {
				assert.Nil(t, matchedService)
			}
		})
	}
}

// TestResumesOvertime は、予定の終わりを過ぎた録画の続きを録るかを、延長で決まっている終わりと、放送と番組表の状態から決めることを確認する (設計書 5.4)。
func TestResumesOvertime(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 25, 21, 0, 0, 0, time.UTC)
	before, after := new(now.Add(-time.Minute)), new(now.Add(time.Minute))
	tests := []struct {
		name string
		row  sqlc.GetRecordingOvertimeRow
		want bool
	}{
		{name: "延長していない", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: nil, BroadcastEndedAt: nil, ProgramEndAt: before, EndUndecided: false}, want: false},
		{name: "延長していなければ、番組表の終わりが後でも録らない", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: nil, BroadcastEndedAt: nil, ProgramEndAt: after, EndUndecided: false}, want: false},
		{name: "延長した終わりの前", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: after, BroadcastEndedAt: nil, ProgramEndAt: before, EndUndecided: false}, want: true},
		{name: "延長した終わりちょうど", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: new(now), BroadcastEndedAt: nil, ProgramEndAt: before, EndUndecided: false}, want: false},
		{name: "放送が終わった後の、後ろのマージンの間", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: after, BroadcastEndedAt: before, ProgramEndAt: before, EndUndecided: false}, want: true},
		{name: "延長した終わりを過ぎ、終了時刻が未定のまま", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: before, BroadcastEndedAt: nil, ProgramEndAt: before, EndUndecided: true}, want: true},
		{name: "延長を記録する前に落ち、終了時刻が未定", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: nil, BroadcastEndedAt: nil, ProgramEndAt: before, EndUndecided: true}, want: true},
		{name: "放送が終わった後も、番組表では未定のまま", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: before, BroadcastEndedAt: before, ProgramEndAt: before, EndUndecided: true}, want: false},
		{name: "録る mikan のいない間に決まった終わりの前", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: before, BroadcastEndedAt: nil, ProgramEndAt: after, EndUndecided: false}, want: true},
		{name: "番組表から番組が消えた", row: sqlc.GetRecordingOvertimeRow{OvertimeUntil: before, BroadcastEndedAt: nil, ProgramEndAt: nil, EndUndecided: false}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, recording.ResumesOvertime(&tt.row, now))
		})
	}
}
