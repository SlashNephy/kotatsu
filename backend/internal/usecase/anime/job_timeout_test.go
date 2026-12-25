package anime_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/nicolog"
	"github.com/SlashNephy/kotatsu/internal/infra/syobocal"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
)

// deadlines は、問い合わせを受けたときに、ジョブの時間の上限まで残っていた時間を保存する。
type deadlines struct{ remaining []time.Duration }

func (d *deadlines) record(ctx context.Context) {
	if deadline, ok := ctx.Deadline(); ok {
		d.remaining = append(d.remaining, time.Until(deadline))
	}
}

type deadlineSyobocal struct {
	*fakeSyobocal
	*deadlines
}

var _ anime.SyobocalClient = new(deadlineSyobocal)

func (s *deadlineSyobocal) ProgLookup(ctx context.Context, channelIDs []int32, from, to time.Time) ([]*syobocal.Program, error) {
	s.record(ctx)

	return s.fakeSyobocal.ProgLookup(ctx, channelIDs, from, to)
}

func (s *deadlineSyobocal) ProgLookupByTID(ctx context.Context, tid int32) ([]*syobocal.Program, error) {
	s.record(ctx)

	return s.fakeSyobocal.ProgLookupByTID(ctx, tid)
}

type deadlineNicolog struct {
	*fakeNicolog
	*deadlines
}

var _ anime.NicologClient = new(deadlineNicolog)

func (n *deadlineNicolog) List(ctx context.Context, path string) ([]*nicolog.Entry, error) {
	n.record(ctx)

	return n.fakeNicolog.List(ctx, path)
}

// TestJobTimeout は、1 回のジョブで上限まで問い合わせ、どの問い合わせも 1 回の時間の上限 (30 秒) までかかっても、
// ジョブを途中で打ち切らないことを確認する。問い合わせの間は 2 秒空ける (付録 A)。
func TestJobTimeout(t *testing.T) {
	t.Parallel()

	const perRequest = 30*time.Second + 2*time.Second

	tests := []struct {
		name string
		// requests は、1 回のジョブで問い合わせる回数の上限。
		requests int
		work     func(t *testing.T, recorded *deadlines) *rivertest.WorkResult
	}{
		{
			name: "anime_match", requests: 20,
			work: func(t *testing.T, recorded *deadlines) *rivertest.WorkResult {
				t.Helper()

				db, clk, client, _ := newMatchFixture(t)
				matcher := anime.NewMatcher(db, clk, &deadlineSyobocal{fakeSyobocal: client, deadlines: recorded}, slog.New(slog.DiscardHandler))
				tx, err := db.Begin(t.Context())
				require.NoError(t, err)
				result, err := rivertest.NewWorker(t, riverpgxv5.New(nil), new(river.Config), anime.NewMatchWorker(matcher)).
					Work(t.Context(), t, tx, anime.MatchArgs{Mode: anime.MatchModeHorizon, Library: nil, Request: ""}, nil)
				require.NoError(t, err)
				require.NoError(t, tx.Commit(t.Context()))

				return result
			},
		},
		{
			// 作品の一覧に 1 回と、録画 20 件の作品ごとに 1 回。
			name: "anime_nicolog", requests: 21,
			work: func(t *testing.T, recorded *deadlines) *rivertest.WorkResult {
				t.Helper()

				db, client, _, _ := nicologFixture(t)
				matcher := anime.NewNicologMatcher(db, clocktest.NewFake(testNow()), &deadlineNicolog{fakeNicolog: client, deadlines: recorded}, 0, slog.New(slog.DiscardHandler))
				tx, err := db.Begin(t.Context())
				require.NoError(t, err)
				result, err := rivertest.NewWorker(t, riverpgxv5.New(nil), new(river.Config), anime.NewNicologWorker(matcher)).
					Work(t.Context(), t, tx, anime.NicologArgs{}, nil)
				require.NoError(t, err)
				require.NoError(t, tx.Commit(t.Context()))

				return result
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recorded := &deadlines{remaining: []time.Duration{}}
			result := tt.work(t, recorded)

			assert.Equal(t, river.EventKindJobCompleted, result.EventKind)
			require.NotEmpty(t, recorded.remaining)
			// 準備にかかった時間を見込み、上限の回数より 1 回少ない分が残っていれば足りるとする。
			assert.Greater(t, recorded.remaining[0], time.Duration(tt.requests-1)*perRequest)
		})
	}
}
