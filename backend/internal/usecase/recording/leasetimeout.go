package recording

import (
	"context"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

// timeoutLeases は、DB を待つ時間を 1 回ごとに timeout で打ち切る LeaseStore。DB への接続が応答のないまま詰まると、OS が接続を切るまで
// 問い合わせが返らない。待ち続けると、Worker はその間、新しい担当を取れず、止まることもできない。
// Renew は、延長の間隔に合わせて Worker が打ち切るので、ここでは打ち切らない。
type timeoutLeases struct {
	LeaseStore

	timeout time.Duration
}

var _ LeaseStore = new(timeoutLeases)

func (l *timeoutLeases) Acquire(ctx context.Context, holder uuid.UUID, now, expiresAt time.Time, active []uuid.UUID) (*Assignment, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.Acquire(ctx, holder, now, expiresAt, active)
}

func (l *timeoutLeases) MarkHandover(ctx context.Context, clk clock.Clock, a *Assignment, holder uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.MarkHandover(ctx, clk, a, holder)
}

func (l *timeoutLeases) Release(ctx context.Context, now time.Time, a *Assignment, holder uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.Release(ctx, now, a, holder)
}

func (l *timeoutLeases) ReleaseUnrecordable(ctx context.Context, now time.Time, a *Assignment, holder uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.ReleaseUnrecordable(ctx, now, a, holder)
}

func (l *timeoutLeases) DeleteUnrecorded(ctx context.Context, a *Assignment, holder uuid.UUID) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.DeleteUnrecorded(ctx, a, holder)
}

func (l *timeoutLeases) Finish(ctx context.Context, now time.Time, a *Assignment, holder uuid.UUID) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.Finish(ctx, now, a, holder)
}

func (l *timeoutLeases) Exists(ctx context.Context, id uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.Exists(ctx, id)
}

func (l *timeoutLeases) Stream(ctx context.Context, id uuid.UUID) (*AssignmentStream, error) {
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	return l.LeaseStore.Stream(ctx, id)
}
