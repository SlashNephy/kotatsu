package backup_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/backup"
)

// racingClock は、時刻を読まれたとき (Write の途中) に、ほかの書き手として path にファイルを作る。
type racingClock struct {
	clock.Clock

	path string
}

func (c *racingClock) Now() time.Time {
	_ = os.WriteFile(c.path, []byte("other writer"), 0o600)

	return c.Clock.Now()
}

// TestWriteFileDoesNotOverwrite は、path に既にファイルがあれば、書く前からあっても、書く間にできても、上書きせずに誤りにし、
// 一時ファイルを残さないことを確認する (#2724)。
func TestWriteFileDoesNotOverwrite(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// racing は、書く前でなく、書く間にファイルを作るかどうか。
		racing bool
	}{
		{name: "書く前からある", racing: false},
		{name: "書く間にできた", racing: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := newDB(t)
			path := filepath.Join(t.TempDir(), "kotatsu-backup.age")
			opts := writeOptions(pool, kago.New(nil, nil))
			if tt.racing {
				opts.Clock = &racingClock{Clock: opts.Clock, path: path}
			} else {
				require.NoError(t, os.WriteFile(path, []byte("other writer"), 0o600))
			}

			_, err := backup.WriteFile(t.Context(), opts, path, []age.Recipient{newIdentity(t).Recipient()})

			require.Error(t, err)
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, "other writer", string(got))
			entries, err := os.ReadDir(filepath.Dir(path))
			require.NoError(t, err)
			assert.Len(t, entries, 1, "the temporary file must be removed")
		})
	}
}
