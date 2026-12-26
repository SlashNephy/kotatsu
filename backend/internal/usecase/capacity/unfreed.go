package capacity

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

const (
	// growthGrace は、録画を消した後に、空きが増えるのを待つ時間の上限 (付録 A)。
	// ZFS は約 5 秒ごと、btrfs は約 30 秒ごとに書き込みを確定し、消した空きもそのときに戻る。
	growthGrace = time.Minute
	// growthPollInterval は、空きが増えるのを待つ間に計測する間隔。
	growthPollInterval = time.Second
	// maxDeletionTime は、1 回の確認で録画を消し始める時間の上限 (付録 A)。最後の 1 件の空きを待っても、ジョブの時間の上限までに終える。
	maxDeletionTime = CheckInterval - 2*growthGrace
	// countedBytesPerDeletion は、自動削除を止める判断で、1 件の削除を数える大きさの上限 (付録 A)。小さなファイルは、消した空きが
	// ほかの書き込みに紛れて見えないことがあるので、件数ではなく大きさで数える。
	countedBytesPerDeletion = 256 << 20
	// maxCountedBytes は、空きの増えない削除が続き、数えた大きさの合計がこれに達したら、自動削除を止める大きさ (付録 A)。
	// countedBytesPerDeletion より大きな録画では 3 件になる。
	maxCountedBytes = 3 * countedBytesPerDeletion
	// minRetryInterval と maxRetryInterval は、自動削除を止めている間に、録画を 1 件だけ消して空きが増えるかを試す間隔の、初めと上限 (付録 A)。
	// 誤って止めても早く戻り、空きの増えないプールでは消す録画が少なくて済むよう、増えなければ倍に延ばす。
	minRetryInterval = 30 * time.Minute
	maxRetryInterval = 6 * time.Hour
)

// unfreed は、録画を消してもプールの空きが増えなかった記録 (no-futile-deletion、設計書 6.1)。空きが増えたらゼロ値に戻す。
type unfreed struct {
	// bytes は、続けて空きが増えなかった削除で消したファイルの大きさの合計。
	bytes int64
	// counted は、bytes のうち、自動削除を止める判断に数える分。
	counted int64
	// at は、最後に消した日時。
	at *time.Time
	// freeBytes は、消し始めてから計測した空き容量のうち、最も少ないもの。ほかの書き込みで空きが減った後でも、消した分の空きが戻ったことが分かる。
	freeBytes *int64
	// pausedAt は、自動削除を止めた日時。止めていなければ nil。
	pausedAt *time.Time
}

func unfreedOf(row *sqlc.StoragePool) *unfreed {
	return &unfreed{
		bytes: row.UnfreedBytes, counted: row.UnfreedCountedBytes, at: row.UnfreedAt, freeBytes: row.UnfreedFreeBytes, pausedAt: row.DeletionPausedAt,
	}
}

func (u *unfreed) paused() bool {
	return u.pausedAt != nil
}

// returned は、増えなかった分の空きが、後から半分以上戻ったかどうかを返す。free は今の空き容量。
func (u *unfreed) returned(free int64) bool {
	return u.freeBytes != nil && grown(free-*u.freeBytes, u.bytes)
}

// waiting は、自動削除を止めていて、次に試す時刻がまだ来ていないかどうかを返す。
// 間隔は、止めてから最後に試すまでの時間と同じにするので、試すたびに倍になる。
func (u *unfreed) waiting(now time.Time) bool {
	if !u.paused() || u.at == nil {
		return false
	}
	interval := min(max(u.at.Sub(*u.pausedAt), minRetryInterval), maxRetryInterval)

	return now.Before(u.at.Add(interval))
}

// add は、大きさ size のファイルを消したことを足す。before は、消す前の空き容量。
func (u *unfreed) add(size int64, before uint64, now time.Time) {
	u.bytes += size
	u.counted += min(size, countedBytesPerDeletion)
	u.at = &now
	u.lower(clampBytes(before))
}

// lower は、空き容量 free が、これまでに計測した最も少ないものより少なければ、置き換える。置き換えたかどうかを返す。
func (u *unfreed) lower(free int64) bool {
	if u.freeBytes != nil && *u.freeBytes <= free {
		return false
	}
	u.freeBytes = &free

	return true
}

// pause は、空きの増えない削除が続いていれば、自動削除を止める。新しく止めたかどうかを返す。
func (u *unfreed) pause(now time.Time) bool {
	if u.paused() || u.counted < maxCountedBytes {
		return false
	}
	u.pausedAt = &now

	return true
}

// grown は、大きさ size のファイルを消して、空きが gain だけ増えたとき、空きが増えたとみなすかどうかを返す。
// ほかの書き込みで空きが減る分があるので、半分以上増えていればよいとする。
func grown(gain, size int64) bool {
	return gain > 0 && gain >= size-size/2
}

// waitForGrowth は、大きさ size のファイルを消した後の空き容量と、消した分の空きが増えたかどうかを返す。before は、消す前の空き容量。
// すぐに増えなければ、growthGrace まで計測し直す。録画などの書き込みは空きを減らすだけなので、計測のたびに増えた分だけを足して判断する。
func (m *Manager) waitForGrowth(ctx context.Context, poolID string, before uint64, size int64) (uint64, bool, error) {
	previous, gain := before, int64(0)
	for waited := time.Duration(0); ; waited += growthPollInterval {
		free, err := m.store.PoolFreeSpace(poolID)
		if err != nil {
			return 0, false, err
		}
		if free > previous {
			gain += clampBytes(free - previous)
		}
		previous = free
		if grown(gain, size) || waited >= growthGrace {
			return free, grown(gain, size), nil
		}
		if err := m.wait(ctx, growthPollInterval); err != nil {
			return 0, false, err
		}
	}
}

// saveUnfreed は、空きが増えなかった記録を DB に残す。nekonote を起動し直しても、止めた状態を保つためである。
func (m *Manager) saveUnfreed(ctx context.Context, row *sqlc.StoragePool, u *unfreed) error {
	err := sqlc.New(m.pool).SaveStoragePoolUnfreed(ctx, sqlc.SaveStoragePoolUnfreedParams{
		Bytes: u.bytes, CountedBytes: u.counted, At: u.at, FreeBytes: u.freeBytes, PausedAt: u.pausedAt, ID: row.ID, SettingsUpdatedAt: row.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("failed to record the deletions that did not free up the space: %w", err)
	}

	return nil
}

// clearUnfreed は、空きが増えたので、増えなかった記録を消す。自動削除を止めていれば、再開する。
func (m *Manager) clearUnfreed(ctx context.Context, row *sqlc.StoragePool, u *unfreed) error {
	if u.at == nil {
		return nil
	}
	if u.paused() {
		m.logger.InfoContext(ctx, "the free space grew; resumed deleting old recordings",
			domain.InvariantNoFutileDeletion.Attr(), slog.String("pool_id", row.ID))
	}
	*u = unfreed{bytes: 0, counted: 0, at: nil, freeBytes: nil, pausedAt: nil}

	return m.saveUnfreed(ctx, row, u)
}

// pauseIfUnfreed は、空きの増えない削除が続いていれば、自動削除を止めて記録する。
func (m *Manager) pauseIfUnfreed(ctx context.Context, row *sqlc.StoragePool, u *unfreed) error {
	if !u.pause(m.clock.Now()) {
		return nil
	}
	m.logger.WarnContext(ctx, "the free space did not grow after deleting recordings in a row; paused deleting old recordings",
		domain.InvariantNoFutileDeletion.Attr(), slog.String("pool_id", row.ID), slog.Int64("deleted_bytes", u.bytes))

	return m.saveUnfreed(ctx, row, u)
}

// settle は、確認の始めに、前の確認までに消した分の空きが戻ったかを、今の空き容量 free で判断し直す。
// 遅れて空いたか、スナップショットを消したなどで戻っていれば、数え直す。
func (m *Manager) settle(ctx context.Context, row *sqlc.StoragePool, u *unfreed, free uint64) error {
	if u.returned(clampBytes(free)) {
		return m.clearUnfreed(ctx, row, u)
	}
	if u.at != nil && u.lower(clampBytes(free)) {
		if err := m.saveUnfreed(ctx, row, u); err != nil {
			return err
		}
	}

	return m.pauseIfUnfreed(ctx, row, u)
}

// judge は、大きさ size のファイルを消した後、空きが増えたかを判断して記録し、今の空き容量と、増えたかどうかを返す。before は、消す前の空き容量。
func (m *Manager) judge(ctx context.Context, row *sqlc.StoragePool, u *unfreed, before uint64, size int64) (uint64, bool, error) {
	// 空きが増えるのを待つ間に止まっても数え漏らさないよう、増えなかったものとして先に残し、増えたら消す。
	u.add(size, before, m.clock.Now())
	if err := m.saveUnfreed(ctx, row, u); err != nil {
		return 0, false, err
	}
	free, grew, err := m.waitForGrowth(ctx, row.ID, before, size)
	if err != nil {
		return 0, false, err
	}
	if grew {
		return free, true, m.clearUnfreed(ctx, row, u)
	}
	m.logger.WarnContext(ctx, "the free space did not grow after deleting a recording; stopped deleting for now",
		slog.String("pool_id", row.ID), slog.Uint64("free_bytes", free))

	return free, false, m.pauseIfUnfreed(ctx, row, u)
}

// sleep は、d だけ待つ。ctx が終われば、待つのをやめる。
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
