package kago_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

// repeatUntilEnd は、テストが終わるまで、裏で action を少しずつ間を空けて繰り返す。
func repeatUntilEnd(t *testing.T, action func()) {
	t.Helper()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Microsecond):
				action()
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
	})
}

// entryPaths は、走査して見つけたもののパスを返す。
func entryPaths(entries []*kago.Entry) []string {
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}

	return paths
}

// TestCreateWhileRemovingTheLastFile は、同じディレクトリの最後のファイルを消すのと重なっても、新しいファイルを作れることを確認する。
// 消す側は、空になったディレクトリも消すので、ディレクトリを作ってからファイルを作るまでの間に、ディレクトリがなくなることがある。
func TestCreateWhileRemovingTheLastFile(t *testing.T) {
	t.Parallel()

	const poolID, dir = "pool", "GR/2026-10/番組"
	store := kago.New(map[string]string{poolID: t.TempDir()}, nil)
	repeatUntilEnd(t, func() {
		if f, rel, err := store.Create(poolID, dir, "old.m2ts"); err == nil {
			_ = f.Close()
			_ = store.Remove(poolID, rel, uuid.Nil())
		}
	})

	// Windows では、消えかけのディレクトリへの作成が続けて拒否され、作り直す回数の上限を超えることがまれにある。
	// 繰り返すほど CI で落ちやすくなるので、回数を減らす。
	attempts := 2000
	if runtime.GOOS == "windows" {
		attempts = 200
	}
	for range attempts {
		f, rel, err := store.CreatePart(poolID, dir, "new.m2ts")
		require.NoError(t, err)
		require.NoError(t, f.Close())
		require.NoError(t, store.Remove(poolID, rel, uuid.Nil()))
	}
}

// TestScanWhileRemoving は、走査している間にファイルとディレクトリが消えても、残っているものをすべて返すことを確認する。
// ScanOwn は、ディレクトリごとに、ほかのプールと同じかを確認するので、確認するときに消えていることもある。
func TestScanWhileRemoving(t *testing.T) {
	t.Parallel()

	const poolID, nested, kept = "pool", "nested", 100
	// scanBoth は、Scan と ScanOwn で走査し、どちらも paths をすべて返すことを確認する。
	scanBoth := func(t *testing.T, store *kago.Store, pool string, paths []string) {
		t.Helper()
		for range 300 {
			for _, scan := range []func(string) (*kago.ScanResult, error){store.Scan, store.ScanOwn} {
				scanned, err := scan(pool)
				require.NoError(t, err)
				assert.Subset(t, entryPaths(scanned.Entries), paths)
			}
		}
	}

	t.Run("storage pool", func(t *testing.T) {
		t.Parallel()

		mount := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(mount, nested), 0o755))
		store := kago.New(map[string]string{poolID: mount, nested: filepath.Join(mount, nested)}, nil)
		// 消えるディレクトリより、名前の順で前と後ろに残すファイルを置く。
		paths := make([]string, 0, kept)
		for i := range kept {
			name := []string{"a", "録画"}[i%2] + uuid.New().String() + ".m2ts"
			require.NoError(t, os.WriteFile(filepath.Join(mount, name), nil, 0o600))
			paths = append(paths, name)
		}
		repeatUntilEnd(t, func() {
			if f, rel, err := store.Create(poolID, "番組", "old.m2ts"); err == nil {
				_ = f.Close()
				_ = store.Remove(poolID, rel, uuid.Nil())
			}
		})

		scanBoth(t, store, poolID, paths)
	})

	t.Run("data directory", func(t *testing.T) {
		t.Parallel()

		data := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(data, nested), 0o755))
		store := kago.New(map[string]string{poolID: filepath.Join(data, nested)}, nil).WithDataDir(data)
		paths := make([]string, 0, kept)
		for range kept {
			id := uuid.New().String()
			paths = append(paths, id)
			dir := filepath.Join(data, id)
			require.NoError(t, os.Mkdir(dir, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, kago.IndexFileName), nil, 0o600))
		}
		repeatUntilEnd(t, func() {
			id := uuid.New()
			if _, err := store.CreateSegmentDir(id); err == nil {
				_ = os.WriteFile(filepath.Join(data, id.String(), kago.IndexFileName), nil, 0o600)
				_ = store.RemoveSegmentDir(id)
			}
		})

		scanBoth(t, store, kago.DataPoolID, paths)
	})
}

// TestScanMissingMount は、プールのディレクトリがなければ、空の結果ではなくエラーを返すことを確認する。
// 空の結果を返すと、プールが外れているのに、ファイルが 1 つもないとみなしてしまう。
func TestScanMissingMount(t *testing.T) {
	t.Parallel()

	store := kago.New(map[string]string{"pool": filepath.Join(t.TempDir(), "missing")}, nil)
	_, err := store.Scan("pool")
	require.ErrorIs(t, err, os.ErrNotExist)
}
