package kago_test

import (
	"os"
	"path/filepath"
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

// TestCreateWhileRemovingTheLastFile は、同じディレクトリの最後のファイルを消すのと重なっても、新しいファイルを作れることを確認する。
// 消す側は、空になったディレクトリも消すので、ディレクトリを作ってからファイルを作るまでの間に、ディレクトリがなくなることがある。
func TestCreateWhileRemovingTheLastFile(t *testing.T) {
	t.Parallel()

	const poolID, dir = "pool", "番組"
	store := kago.New(map[string]string{poolID: t.TempDir()}, nil)
	repeatUntilEnd(t, func() {
		if f, rel, err := store.Create(poolID, dir, "old.m2ts"); err == nil {
			_ = f.Close()
			_ = store.Remove(poolID, rel, uuid.Nil())
		}
	})

	for range 2000 {
		f, rel, err := store.CreatePart(poolID, dir, "new.m2ts")
		require.NoError(t, err)
		require.NoError(t, f.Close())
		require.NoError(t, store.Remove(poolID, rel, uuid.Nil()))
	}
}

// TestScanWhileRemoving は、走査している間にファイルとディレクトリが消えても、残っているものをすべて返すことを確認する。
func TestScanWhileRemoving(t *testing.T) {
	t.Parallel()

	const poolID, kept = "pool", 100

	t.Run("storage pool", func(t *testing.T) {
		t.Parallel()

		mount := t.TempDir()
		store := kago.New(map[string]string{poolID: mount}, nil)
		for range kept {
			require.NoError(t, os.WriteFile(filepath.Join(mount, "keep"+uuid.New().String()+".m2ts"), nil, 0o600))
		}
		repeatUntilEnd(t, func() {
			if f, rel, err := store.Create(poolID, "番組", "old.m2ts"); err == nil {
				_ = f.Close()
				_ = store.Remove(poolID, rel, uuid.Nil())
			}
		})

		for range 300 {
			entries, err := store.Scan(poolID)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, len(entries), kept)
		}
	})

	t.Run("data directory", func(t *testing.T) {
		t.Parallel()

		data := t.TempDir()
		store := kago.New(map[string]string{poolID: t.TempDir()}, nil).WithDataDir(data)
		for range kept {
			dir := filepath.Join(data, uuid.New().String())
			require.NoError(t, os.Mkdir(dir, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, indexBody), nil, 0o600))
		}
		repeatUntilEnd(t, func() {
			id := uuid.New()
			if _, err := store.CreateSegmentDir(id); err == nil {
				_ = os.WriteFile(filepath.Join(data, id.String(), indexBody), nil, 0o600)
				_ = store.RemoveSegmentDir(id)
			}
		})

		for range 300 {
			entries, err := store.Scan(kago.DataPoolID)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, len(entries), kept)
		}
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
