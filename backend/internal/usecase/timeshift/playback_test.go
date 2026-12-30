package timeshift_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// insertChunk は、地上波の 0 番目のサービスの、base から start 後に始まり end 後に終わるチャンクを記録し、その ID を返す。
// end が 0 なら、書いている途中のチャンクにする。
func insertChunk(t *testing.T, e *env, base time.Time, start, end time.Duration) uuid.UUID {
	t.Helper()

	chunkID, serviceID, started := id.New(), grService(0), base.Add(start)
	require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
		ID: chunkID, ServiceID: serviceID, Path: chunkPath(serviceID, started), Size: 0, StartedAt: started, Now: started,
	}))
	if end > 0 {
		_, err := e.q.CloseTimeshiftChunk(t.Context(), sqlc.CloseTimeshiftChunkParams{ID: chunkID, Size: 0, EndedAt: new(base.Add(end))})
		require.NoError(t, err)
	}

	return chunkID
}

// TestPlayablePrograms は、バッファの番組ごとに、再生できる範囲の始まりと、チャンクの間の途切れた区間を求めることを確認する (設計書 7.2)。
func TestPlayablePrograms(t *testing.T) {
	t.Parallel()

	// 時間は、今の 1 時間前からの時間で表す。end が 0 なら、書いている途中のチャンクか、放送中の番組。
	type period struct{ start, end time.Duration }
	type want struct {
		start        time.Duration
		playableFrom time.Duration
		gaps         []period
		fromStart    bool
	}
	tests := []struct {
		name       string
		configured bool
		chunks     []period
		programs   []period
		// sameEvent は、行の添え字から、同じイベント ID にする前の行の添え字への対応。ほかの行は、別のイベント ID にする。
		sameEvent map[int]int
		want      []want
	}{
		{
			name: "区切ったチャンクの境目は途切れない", configured: true,
			chunks:   []period{{0, 5 * time.Minute}, {5 * time.Minute, 10 * time.Minute}},
			programs: []period{{2 * time.Minute, 8 * time.Minute}},
			want:     []want{{start: 2 * time.Minute, playableFrom: 2 * time.Minute, gaps: []period{}}},
		},
		{
			name: "番組の頭のチャンクがなければ、残っているチャンクの始まりから再生する", configured: true,
			chunks:   []period{{10 * time.Minute, 15 * time.Minute}},
			programs: []period{{5 * time.Minute, 12 * time.Minute}},
			want:     []want{{start: 5 * time.Minute, playableFrom: 10 * time.Minute, gaps: []period{}}},
		},
		{
			name: "チャンクの間の穴は途切れた区間にする", configured: true,
			chunks:   []period{{0, 5 * time.Minute}, {7 * time.Minute, 10 * time.Minute}, {10 * time.Minute, 0}},
			programs: []period{{time.Minute, 0}},
			want:     []want{{start: time.Minute, playableFrom: time.Minute, gaps: []period{{5 * time.Minute, 7 * time.Minute}}}},
		},
		{
			name: "引き継ぎで重なったチャンクは途切れない", configured: true,
			chunks:   []period{{0, 5 * time.Minute}, {4 * time.Minute, 0}},
			programs: []period{{time.Minute, 0}},
			want:     []want{{start: time.Minute, playableFrom: time.Minute, gaps: []period{}}},
		},
		{
			name: "チャンクと重ならない番組は除く", configured: true,
			chunks:   []period{{20 * time.Minute, 25 * time.Minute}},
			programs: []period{{0, 10 * time.Minute}, {10 * time.Minute, 30 * time.Minute}},
			want:     []want{{start: 10 * time.Minute, playableFrom: 20 * time.Minute, gaps: []period{{25 * time.Minute, 30 * time.Minute}}}},
		},
		{
			// 録れなかった終わりの部分も、途切れた区間にする (#1414)。
			name: "最後のチャンクの終わりから番組の終わりまでは、途切れた区間にする", configured: true,
			chunks:   []period{{0, 10 * time.Minute}},
			programs: []period{{0, 20 * time.Minute}},
			want:     []want{{start: 0, playableFrom: 0, gaps: []period{{10 * time.Minute, 20 * time.Minute}}}},
		},
		{
			name: "放送中の番組で、ストリームが切れている間は、今までを途切れた区間にする", configured: true,
			chunks:   []period{{0, 10 * time.Minute}},
			programs: []period{{0, 0}},
			want:     []want{{start: 0, playableFrom: 0, gaps: []period{{10 * time.Minute, time.Hour}}}},
		},
		{
			name: "番組の終わりとチャンクの終わりが同じなら、終わりは途切れない", configured: true,
			chunks:   []period{{0, 10 * time.Minute}},
			programs: []period{{0, 10 * time.Minute}},
			want:     []want{{start: 0, playableFrom: 0, gaps: []period{}}},
		},
		{
			name: "前の番組の終わりに始まった番組だけを、頭から録れたものとする", configured: true,
			chunks:   []period{{0, 0}},
			programs: []period{{0, 5 * time.Minute}, {5 * time.Minute, 0}},
			// 録り始めたときの番組は、途中から録っている。
			want: []want{
				{start: 0, playableFrom: 0, gaps: []period{}, fromStart: false},
				{start: 5 * time.Minute, playableFrom: 5 * time.Minute, gaps: []period{}, fromStart: true},
			},
		},
		{
			name: "録り直した後の番組は、頭から録れていない", configured: true,
			chunks:   []period{{0, 5 * time.Minute}, {7 * time.Minute, 0}},
			programs: []period{{0, 5 * time.Minute}, {7 * time.Minute, 0}},
			want: []want{
				{start: 0, playableFrom: 0, gaps: []period{}, fromStart: false},
				{start: 7 * time.Minute, playableFrom: 7 * time.Minute, gaps: []period{}, fromStart: false},
			},
		},
		{
			name: "録り直して分かれた同じ番組の行は、1 つの番組にまとめる", configured: true,
			chunks:   []period{{0, 5 * time.Minute}, {5 * time.Minute, 9 * time.Minute}, {10 * time.Minute, 0}},
			programs: []period{{0, 5 * time.Minute}, {5 * time.Minute, 9 * time.Minute}, {10 * time.Minute, 0}},
			// 2 つ目と 3 つ目の行は、同じイベント ID の番組を録り直したもの。
			sameEvent: map[int]int{2: 1},
			want: []want{
				{start: 0, playableFrom: 0, gaps: []period{}, fromStart: false},
				{start: 5 * time.Minute, playableFrom: 5 * time.Minute, gaps: []period{{9 * time.Minute, 10 * time.Minute}}, fromStart: true},
			},
		},
		{
			name: "タイムシフトから外したサービスは空", configured: false,
			chunks:   []period{{0, 5 * time.Minute}},
			programs: []period{{time.Minute, 4 * time.Minute}},
			want:     []want{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			if tt.configured {
				e.configure(t, 0)
			}
			serviceID := grService(0)
			base := e.clk.Now().Add(-time.Hour)
			for _, c := range tt.chunks {
				insertChunk(t, e, base, c.start, c.end)
			}
			eventIDs := make([]int64, len(tt.programs))
			for i, p := range tt.programs {
				eventIDs[i] = int64(i + 1)
				if same, ok := tt.sameEvent[i]; ok {
					eventIDs[i] = eventIDs[same]
				}
				require.NoError(t, e.q.StartTimeshiftProgram(t.Context(), sqlc.StartTimeshiftProgramParams{
					ServiceID: serviceID, StartedAt: base.Add(p.start), EventID: eventIDs[i], Name: "番組",
				}))
				if p.end > 0 {
					_, err := e.q.EndTimeshiftProgram(t.Context(), sqlc.EndTimeshiftProgramParams{ServiceID: serviceID, EndedAt: new(base.Add(p.end))})
					require.NoError(t, err)
				}
			}

			got, err := timeshift.PlayablePrograms(t.Context(), e.pool, serviceID, e.clk.Now())
			require.NoError(t, err)
			wants := make([]want, 0, len(got))
			for _, p := range got {
				gaps := make([]period, 0, len(p.Gaps))
				for _, gap := range p.Gaps {
					gaps = append(gaps, period{start: gap.From.Sub(base), end: gap.To.Sub(base)})
				}
				wants = append(wants, want{start: p.StartedAt.Sub(base), playableFrom: p.PlayableFrom.Sub(base), gaps: gaps, fromStart: p.FromStart})
			}
			assert.Equal(t, tt.want, wants)
		})
	}
}

// TestPlayableProgramsFromStart は、番組の替わりに気づいて記録した番組でも、切れている間に替わって途中から録ったかもしれなければ、
// 頭から録れていないとすることを確認する (設計書 5.7)。続けて録っているときと、途切れが短いときは、頭から録れているとする。
func TestPlayableProgramsFromStart(t *testing.T) {
	t.Parallel()

	const (
		minute = time.Minute
		second = time.Second
	)
	// 時間は、今の 1 時間前からの時間で表す。end が 0 なら、書いている途中のチャンク。
	type period struct{ start, end time.Duration }
	tests := []struct {
		name   string
		chunks []period
		// pruned は、録った後に破棄したチャンク。
		pruned []period
		// previous は、前の番組を記録し始めた時刻。changed は、番組の替わりに気づいた時刻。
		previous, changed time.Duration
		// resumed は、mikan が録り直して、前の番組を新しい行に記録し始めた時刻。0 なら、前の番組は 1 つの行に記録されている。
		resumed time.Duration
		want    bool
	}{
		{
			name:   "長く切れて、開き直してから 3 秒で気づいた",
			chunks: []period{{0, 5 * minute}, {45 * minute, 0}}, changed: 45*minute + 3*second, want: false,
		},
		{
			name:   "長く切れて、開き直した最初のデータで気づいた",
			chunks: []period{{0, 5 * minute}, {45 * minute, 0}}, changed: 45 * minute, want: false,
		},
		{
			name:   "長く切れて、開き直した直後にまた短く切れた",
			chunks: []period{{0, 5 * minute}, {45 * minute, 45*minute + 2*second}, {45*minute + 4*second, 0}}, changed: 45*minute + 6*second, want: false,
		},
		{
			name:   "長く切れて、開き直した後の短い途切れを除くと、10 秒録れていない",
			chunks: []period{{0, 5 * minute}, {45 * minute, 45*minute + 2*second}, {45*minute + 11*second, 0}}, changed: 45*minute + 12*second, want: false,
		},
		{
			name:   "長く切れて録り直し、同じ番組を記録してから替わった",
			chunks: []period{{0, 5 * minute}, {45 * minute, 0}}, resumed: 45*minute + 2*second, changed: 45*minute + 6*second, want: true,
		},
		{
			name:   "長く切れても、開き直してから 10 秒録った後に替わった",
			chunks: []period{{0, 5 * minute}, {45 * minute, 0}}, changed: 45*minute + 10*second, want: true,
		},
		{
			name:   "番組の境目で切れたが、10 秒で開き直した",
			chunks: []period{{0, 5 * minute}, {5*minute + 10*second, 0}}, changed: 5*minute + 13*second, want: true,
		},
		{
			name:   "番組の境目で切れて、開き直すまでに 10 秒を超えた",
			chunks: []period{{0, 5 * minute}, {5*minute + 11*second, 0}}, changed: 5*minute + 13*second, want: false,
		},
		{
			name:   "番組の境目の前に短く切れて、開き直してから替わった",
			chunks: []period{{0, 5 * minute}, {5*minute + 2*second, 0}}, changed: 5*minute + 8*second, want: true,
		},
		{
			name:   "続けて録っていて、チャンクを区切った直後に替わった",
			chunks: []period{{0, 5 * minute}, {5 * minute, 0}}, changed: 5*minute + second, want: true,
		},
		{
			name:   "引き継ぎでチャンクが重なっている間に替わった",
			chunks: []period{{0, 5 * minute}, {5*minute - 3*second, 0}}, changed: 5*minute - second, want: true,
		},
		{
			name:   "録り始めてすぐに、録っていた番組が替わった",
			chunks: []period{{0, 0}}, previous: second, changed: 4 * second, want: true,
		},
		{
			name:   "直前まで続けて録ったチャンクを破棄した",
			chunks: []period{{5 * minute, 0}}, pruned: []period{{0, 5 * minute}}, changed: 5*minute + second, want: true,
		},
		{
			name:   "長く切れる前のチャンクを破棄した",
			chunks: []period{{45 * minute, 0}}, pruned: []period{{0, 5 * minute}}, changed: 45*minute + 3*second, want: false,
		},
		{
			name:   "前の番組を録ったチャンクの記録が残っていない",
			chunks: []period{{45 * minute, 0}}, changed: 45*minute + 3*second, want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			e.configure(t, 0)
			serviceID := grService(0)
			base := e.clk.Now().Add(-time.Hour)
			for _, c := range tt.chunks {
				insertChunk(t, e, base, c.start, c.end)
			}
			for _, c := range tt.pruned {
				chunkID := insertChunk(t, e, base, c.start, c.end)
				require.NoError(t, e.q.RecordPrunedTimeshiftChunk(t.Context(), sqlc.RecordPrunedTimeshiftChunkParams{GapBeforeKept: false, GapAfterKept: false, ID: chunkID}))
				_, err := e.q.DeleteTimeshiftChunk(t.Context(), chunkID)
				require.NoError(t, err)
			}
			changed := base.Add(tt.changed)
			require.NoError(t, e.q.StartTimeshiftProgram(t.Context(), sqlc.StartTimeshiftProgramParams{
				ServiceID: serviceID, StartedAt: base.Add(tt.previous), EventID: 1, Name: "前の番組",
			}))
			if tt.resumed > 0 {
				_, err := e.q.EndTimeshiftProgram(t.Context(), sqlc.EndTimeshiftProgramParams{ServiceID: serviceID, EndedAt: new(base.Add(5 * minute))})
				require.NoError(t, err)
				require.NoError(t, e.q.StartTimeshiftProgram(t.Context(), sqlc.StartTimeshiftProgramParams{
					ServiceID: serviceID, StartedAt: base.Add(tt.resumed), EventID: 1, Name: "前の番組",
				}))
			}
			_, err := e.q.EndTimeshiftProgram(t.Context(), sqlc.EndTimeshiftProgramParams{ServiceID: serviceID, EndedAt: &changed})
			require.NoError(t, err)
			require.NoError(t, e.q.StartTimeshiftProgram(t.Context(), sqlc.StartTimeshiftProgramParams{
				ServiceID: serviceID, StartedAt: changed, EventID: 2, Name: "次の番組",
			}))

			got, err := timeshift.PlayablePrograms(t.Context(), e.pool, serviceID, e.clk.Now())
			require.NoError(t, err)
			require.NotEmpty(t, got)
			program := got[len(got)-1]
			require.Equal(t, int64(2), program.EventID)
			assert.True(t, changed.Equal(program.PlayableFrom), "the program is playable from %s", program.PlayableFrom)
			assert.Equal(t, tt.want, program.FromStart)
		})
	}
}

// TestPlayableBuffer は、サービスのバッファの始まりと、今までの途切れた区間を求めることを確認する (設計書 7.2)。
func TestPlayableBuffer(t *testing.T) {
	t.Parallel()

	// 時間は、今の 1 時間前からの時間で表す。end が 0 なら、書いている途中のチャンク。
	type period struct{ start, end time.Duration }
	tests := []struct {
		name       string
		configured bool
		chunks     []period
		wantOK     bool
		wantFrom   time.Duration
		wantGaps   []period
	}{
		{
			name: "区切ったチャンクと引き継ぎで重なったチャンクは途切れない", configured: true,
			chunks: []period{{0, 5 * time.Minute}, {5 * time.Minute, 10 * time.Minute}, {9 * time.Minute, 0}},
			wantOK: true, wantFrom: 0, wantGaps: []period{},
		},
		{
			name: "チャンクの間の穴は途切れた区間にする", configured: true,
			chunks: []period{{0, 5 * time.Minute}, {7 * time.Minute, 0}},
			wantOK: true, wantFrom: 0, wantGaps: []period{{5 * time.Minute, 7 * time.Minute}},
		},
		{
			name: "今チャンクを書いていなければ、最後のチャンクの終わりから今までも途切れた区間にする", configured: true,
			chunks: []period{{10 * time.Minute, 50 * time.Minute}},
			wantOK: true, wantFrom: 10 * time.Minute, wantGaps: []period{{50 * time.Minute, time.Hour}},
		},
		{name: "チャンクがない", configured: true, chunks: []period{}, wantOK: false, wantFrom: 0, wantGaps: nil},
		{name: "タイムシフトから外したサービス", configured: false, chunks: []period{{0, 0}}, wantOK: false, wantFrom: 0, wantGaps: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t)
			if tt.configured {
				e.configure(t, 0)
			}
			serviceID := grService(0)
			base := e.clk.Now().Add(-time.Hour)
			for _, c := range tt.chunks {
				insertChunk(t, e, base, c.start, c.end)
			}

			got, ok, err := timeshift.PlayableBuffer(t.Context(), e.pool, serviceID, e.clk.Now())
			require.NoError(t, err)
			require.Equal(t, tt.wantOK, ok)
			if !ok {
				return
			}
			assert.Equal(t, tt.wantFrom, got.From.Sub(base))
			gaps := make([]period, 0, len(got.Gaps))
			for _, gap := range got.Gaps {
				gaps = append(gaps, period{start: gap.From.Sub(base), end: gap.To.Sub(base)})
			}
			assert.Equal(t, tt.wantGaps, gaps)
		})
	}
}
