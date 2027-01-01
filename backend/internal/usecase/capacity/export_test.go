package capacity

import (
	"context"
	"time"
	"uuid"
)

// Delete は delete をテストから呼ぶ。消す候補を選んだ後に、保護されるか、視聴済みを取り消された録画を、消さないことを確認するのに使う。
// watched は、予約した人が見終えた録画として選んだかどうか。
func (m *Manager) Delete(ctx context.Context, recordingID uuid.UUID, poolID string, watched bool) (bool, error) {
	return m.delete(ctx, &Candidate{RecordingID: recordingID, Size: 0, Watched: watched, skip: nil}, poolID)
}

// SetWait は、録画を消した後に空きが増えるのを待つ処理を、wait に替える。テストで実際に待たないようにする。
func (m *Manager) SetWait(wait func(ctx context.Context, d time.Duration) error) {
	m.wait = wait
}
