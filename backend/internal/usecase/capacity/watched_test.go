package capacity_test

import (
	"os"
	"path/filepath"
	"testing"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// user は、名前 name のユーザーを作る。
func (f *fixture) user(t *testing.T, name string) uuid.UUID {
	t.Helper()

	userID := id.New()
	f.exec(t, "INSERT INTO users (id, username, display_name, role, created_at, updated_at) VALUES ($1, $2, $2, 'member', $3, $3)", userID, name, f.clock.Now())

	return userID
}

// requested は、録画 recordingID を、ユーザー users が予約したものにする。
func (f *fixture) requested(t *testing.T, recordingID uuid.UUID, users ...uuid.UUID) {
	t.Helper()

	for _, userID := range users {
		f.exec(t, "INSERT INTO recording_requesters (recording_id, user_id) VALUES ($1, $2)", recordingID, userID)
	}
}

// watched は、録画 recordingID を、ユーザー users が見終えたものにする。
func (f *fixture) watched(t *testing.T, recordingID uuid.UUID, users ...uuid.UUID) {
	t.Helper()

	for _, userID := range users {
		f.exec(t, "INSERT INTO recording_watched (user_id, recording_id, source, watched_at) VALUES ($1, $2, 'playback', $3)", userID, recordingID, f.clock.Now())
	}
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

// TestFinderListWatchedFirst は、消す順が「視聴済みから」のプールで、予約した人の全員が見終えた録画を先に、それぞれを古い順に並べ、
// 空き容量が足りなくなったときに、その順に消すことを確認する (#3274)。既定の「古い順」では、見終えたかどうかを見ない。
func TestFinderListWatchedFirst(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	alice, bob := f.user(t, "alice"), f.user(t, "bob")
	unwatched := f.recording(t, "予約した人がまだ見ていない", "completed", false)
	f.requested(t, unwatched, alice)
	f.watched(t, unwatched, bob)
	unknown := f.recording(t, "予約した人が分からない", "completed", false)
	f.watched(t, unknown, alice, bob)
	half := f.recording(t, "予約した2人のうち1人だけが見終えた", "completed", false)
	f.requested(t, half, alice, bob)
	f.watched(t, half, alice)
	both := f.recording(t, "予約した2人とも見終えた", "completed", false)
	f.requested(t, both, alice, bob)
	f.watched(t, both, alice, bob)
	protected := f.recording(t, "見終えて保護した", "completed", true)
	f.requested(t, protected, alice)
	f.watched(t, protected, alice)
	single := f.recording(t, "予約した人が見終えた", "completed", false)
	f.requested(t, single, alice)
	f.watched(t, single, alice)

	f.configure(t, 1<<20, domain.DeletionOrderOldestFirst)
	assert.Equal(t, []uuid.UUID{unwatched, unknown, half, both, single}, f.candidateIDs(t, poolID, 10))

	// 録画ファイルは 6 つで、空き容量は 4 MiB。閾値を 6.5 MiB にすると、録画を 3 つ消せば足りる。見終えた録画は 2 つなので、残りの最も古いものも消す。
	f.configure(t, 6<<20+512<<10, domain.DeletionOrderWatchedFirst)
	assert.Equal(t, []uuid.UUID{both, single, unwatched, unknown, half}, f.candidateIDs(t, poolID, 10))

	results := f.runOnce(t)
	require.Len(t, results, 1)
	assert.Equal(t, 3, results[0].Deleted)
	assert.Equal(t, []string{"予約した人が分からない", "予約した2人のうち1人だけが見終えた", "見終えて保護した"}, f.names(t))
}

// TestFinderListWithoutRequesterAccount は、予約した人のアカウントを消すと、その人を除いて見終えたかを判断し、
// 誰も残らなければ、見終えた録画として扱わないことを確認する (#3274)。
func TestFinderListWithoutRequesterAccount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	alice, bob := f.user(t, "alice"), f.user(t, "bob")
	bobOnly := f.recording(t, "消えた人だけが予約した", "completed", false)
	f.requested(t, bobOnly, bob)
	f.watched(t, bobOnly, alice, bob)
	shared := f.recording(t, "消えた人と残る人が予約した", "completed", false)
	f.requested(t, shared, alice, bob)
	f.watched(t, shared, alice)
	f.configure(t, 1<<20, domain.DeletionOrderWatchedFirst)
	require.Equal(t, []uuid.UUID{bobOnly, shared}, f.candidateIDs(t, poolID, 10))

	f.exec(t, "DELETE FROM users WHERE id = $1", bob)

	assert.Equal(t, []uuid.UUID{shared, bobOnly}, f.candidateIDs(t, poolID, 10))
}

// TestDeleteSkipsRecordingsUnwatchedMeanwhile は、見終えたので先に消すことにした録画を、消す直前に見終えていなければ消さないことを確認する (#3274)。
// 見終えたかどうかによらず選んだ録画は、見終えていなくても消す。
func TestDeleteSkipsRecordingsUnwatchedMeanwhile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change は、候補に選んだ後に起きること。$1 は録画の ID、$2 は予約した人の ID。
		change  string
		watched bool
		want    bool
	}{
		{name: "見終えたまま", change: "", watched: true, want: true},
		{name: "視聴済みを取り消した", change: "DELETE FROM recording_watched WHERE recording_id = $1 AND user_id = $2", watched: true, want: false},
		{name: "予約した人が消えた", change: "DELETE FROM recording_requesters WHERE recording_id = $1 AND user_id = $2", watched: true, want: false},
		{name: "古い順に選んだ", change: "DELETE FROM recording_watched WHERE recording_id = $1 AND user_id = $2", watched: false, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			alice := f.user(t, "alice")
			recordingID := f.recording(t, "録画", "completed", false)
			f.requested(t, recordingID, alice)
			f.watched(t, recordingID, alice)
			if tt.change != "" {
				f.exec(t, tt.change, recordingID, alice)
			}

			deleted, err := f.manager.Delete(t.Context(), recordingID, poolID, tt.watched)
			require.NoError(t, err)
			assert.Equal(t, tt.want, deleted)
			_, err = os.Stat(filepath.Join(f.dir, "録画.m2ts"))
			if tt.want {
				assert.ErrorIs(t, err, os.ErrNotExist)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
