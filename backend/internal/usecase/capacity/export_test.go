package capacity

import (
	"context"
	"time"
	"uuid"
)

// Delete は delete をテストから呼ぶ。消す候補を選んだ後に保護された録画を、消さないことを確認するのに使う。
func (m *Manager) Delete(ctx context.Context, recordingID uuid.UUID, poolID string) (bool, error) {
	return m.delete(ctx, recordingID, poolID)
}

// SetWait は、録画を消した後に空きが増えるのを待つ処理を、wait に替える。テストで実際に待たないようにする。
func (m *Manager) SetWait(wait func(ctx context.Context, d time.Duration) error) {
	m.wait = wait
}
