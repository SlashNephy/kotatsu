package autocaption_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/autocaption"
)

// TestMakeWorkDir は、作業ディレクトリを作るときに、前のジョブが残したものだけを片付け、使われているかもしれないものと、
// Kotatsu の作ったものでないものは消さないことを確認する。
func TestMakeWorkDir(t *testing.T) {
	t.Parallel()

	const (
		workDir = "kotatsu-captions-123"
		wav     = "0.wav"
		// limit は、最後に書いてから、使われていないとみなすまでの時間。
		limit = 2 * autocaption.JobTimeout
	)
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// dir は、前からあるディレクトリの名前。
		dir string
		// dirAge と wavAge は、ディレクトリと、その中の WAV を最後に書いてからの時間。
		dirAge   time.Duration
		wavAge   time.Duration
		wantKept bool
	}{
		{name: "前のジョブが残したものは消す", dir: workDir, dirAge: limit + time.Second, wavAge: limit + time.Second, wantKept: false},
		{name: "上限ちょうどなら残す", dir: workDir, dirAge: limit, wavAge: limit, wantKept: true},
		{name: "ジョブの時間の上限を過ぎたばかりなら残す", dir: workDir, dirAge: autocaption.JobTimeout + time.Minute, wavAge: autocaption.JobTimeout + time.Minute, wantKept: true},
		{name: "ディレクトリが古くても、WAV に書いている間は残す", dir: workDir, dirAge: limit + time.Hour, wavAge: 0, wantKept: true},
		{name: "WAV が古くても、ディレクトリが新しければ残す", dir: workDir, dirAge: 0, wavAge: limit + time.Hour, wantKept: true},
		{name: "時計が戻って、更新日時が先の時刻になっていれば残す", dir: workDir, dirAge: -48 * time.Hour, wavAge: -48 * time.Hour, wantKept: true},
		{name: "名前の先頭が違うものは残す", dir: "captions-123", dirAge: 2 * limit, wavAge: 2 * limit, wantKept: true},
		{name: "先頭が同じでも、後ろが数字でないものは残す", dir: "kotatsu-captions-backup", dirAge: 2 * limit, wavAge: 2 * limit, wantKept: true},
		{name: "後ろに何もないものは残す", dir: "kotatsu-captions-", dirAge: 2 * limit, wavAge: 2 * limit, wantKept: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			parent := t.TempDir()
			existing := filepath.Join(parent, tt.dir)
			require.NoError(t, os.Mkdir(existing, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(existing, wav), []byte("RIFF"), 0o600))
			wavAt, dirAt := now.Add(-tt.wavAge), now.Add(-tt.dirAge)
			require.NoError(t, os.Chtimes(filepath.Join(existing, wav), wavAt, wavAt))
			require.NoError(t, os.Chtimes(existing, dirAt, dirAt))

			dir, err := autocaption.MakeWorkDir(t.Context(), parent, clocktest.NewFake(now), slog.New(slog.DiscardHandler))
			require.NoError(t, err)
			assert.DirExists(t, dir)
			assert.Equal(t, parent, filepath.Dir(dir))
			if tt.wantKept {
				assert.FileExists(t, filepath.Join(existing, wav))
			} else {
				assert.NoDirExists(t, existing)
			}
		})
	}
}

// TestMakeWorkDirRemovesItsOwn は、MakeWorkDir が作ったディレクトリが残ったら、後の MakeWorkDir が消すことを確認する。
// 作る名前と、片付ける名前の形がずれると、残ったものを片付けられなくなる。
func TestMakeWorkDirRemovesItsOwn(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	clk := clocktest.NewFake(time.Now())
	abandoned, err := autocaption.MakeWorkDir(t.Context(), parent, clk, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	clk.Advance(2*autocaption.JobTimeout + time.Minute)
	_, err = autocaption.MakeWorkDir(t.Context(), parent, clk, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	assert.NoDirExists(t, abandoned)
}

// TestMakeWorkDirKeepsSymlinkTarget は、作業ディレクトリと同じ形の名前のシンボリックリンクがあっても、リンクとその先を消さないことを確認する。
func TestMakeWorkDirKeepsSymlinkTarget(t *testing.T) {
	t.Parallel()

	parent, target := t.TempDir(), t.TempDir()
	file := filepath.Join(target, "keep.txt")
	require.NoError(t, os.WriteFile(file, []byte("keep"), 0o600))
	link := filepath.Join(parent, "kotatsu-captions-123")
	require.NoError(t, os.Symlink(target, link))
	_, err := autocaption.MakeWorkDir(t.Context(), parent, clocktest.NewFake(time.Now().Add(100*autocaption.JobTimeout)), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	assert.FileExists(t, file)
	_, err = os.Lstat(link)
	assert.NoError(t, err)
}
