package transcode_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/transcode"
)

// TestPlace は、書き終えた MP4 を、ハードリンクを作れないファイルシステムでも置けることと、
// ほかのファイルが先にあれば、上書きせずに取りやめることを確認する (設計書 6.1)。
func TestPlace(t *testing.T) {
	t.Parallel()

	// unsupported は、ハードリンクを作れないファイルシステムを模す。
	unsupported := func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: errors.ErrUnsupported}
	}
	const encoded, other = "encoded", "other"
	tests := []struct {
		name string
		link func(oldname, newname string) error
		// existing は、置く先に前からあるファイルの内容。空なら、ファイルを置かない。
		existing string
		ours     bool
		// wantCancel なら、ジョブを取りやめる。
		wantCancel  bool
		wantCreated bool
		want        string
	}{
		{name: "hard link", link: os.Link, wantCreated: true, want: encoded},
		{name: "hard link: another file exists", link: os.Link, existing: other, wantCancel: true, want: other},
		{name: "no hard links", link: unsupported, wantCreated: true, want: encoded},
		{name: "no hard links: another file exists", link: unsupported, existing: other, wantCancel: true, want: other},
		{name: "no hard links: replace the previous MP4", link: unsupported, existing: other, ours: true, want: encoded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			partial, out := filepath.Join(dir, "transcode.part"), filepath.Join(dir, "foo.720p.mp4")
			require.NoError(t, os.WriteFile(partial, []byte(encoded), 0o600))
			if tt.existing != "" {
				require.NoError(t, os.WriteFile(out, []byte(tt.existing), 0o600))
			}

			created, err := transcode.Place(tt.link, partial, out, tt.ours)
			if tt.wantCancel {
				var cancel *river.JobCancelError
				require.ErrorAs(t, err, &cancel)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantCreated, created)
			placed, err := os.ReadFile(out)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(placed))
		})
	}
}
