package fileimport_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestApplyUnreadableDirectory は、指定したディレクトリの外の読めないディレクトリには影響を受けず、中の読めないディレクトリは、
// 飛ばしたことを結果に残して、ほかのファイルをインポートすることを確認する (設計書 6.5)。
func TestApplyUnreadableDirectory(t *testing.T) {
	t.Parallel()

	if os.Geteuid() <= 0 {
		t.Skip("the permissions of a directory do not restrict root, and Windows does not have them")
	}
	tests := []struct {
		name   string
		hidden string
		want   []string
	}{
		{name: "指定したディレクトリの外", hidden: "読めない", want: []string{}},
		{name: "指定したディレクトリの中", hidden: "import/読めない", want: []string{"import/読めない"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newApplyFixture(t, knownServiceID)
			f.write(t, fileA, loadTestTS(t), time.Hour)
			f.write(t, tt.hidden+"/b.ts", loadTestTS(t), time.Hour)
			hidden := filepath.Join(f.dir, tt.hidden)
			require.NoError(t, os.Chmod(hidden, 0))
			t.Cleanup(func() { _ = os.Chmod(hidden, 0o700) })

			result := f.apply(t, false)
			require.Len(t, result.Imported, 1)
			assert.Equal(t, fileA, result.Imported[0].Path)
			got := make([]string, 0, len(result.UnreadableDirs))
			for _, dir := range result.UnreadableDirs {
				got = append(got, dir.Path)
				assert.Contains(t, dir.Reason, "permission denied")
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
