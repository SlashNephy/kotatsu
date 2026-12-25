package kago_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

// TestFileSetContains は、記録と違うプールやパスで見つけたファイルも、同じディレクトリの同じ名前のファイルなら集まりにあるとし、
// 名前の同じ別のファイルはないとし、確認できなければエラーを返すことを確認する (設計書 5.6)。
func TestFileSetContains(t *testing.T) {
	t.Parallel()

	const (
		outer   = "outer"
		inner   = "inner"
		apart   = "apart"
		empty   = "empty"
		missing = "missing"
		absent  = "absent"
		file    = "番組.m2ts"
	)
	base := t.TempDir()
	for _, path := range []string{"outer/inner/" + file, "outer/" + file, "apart/" + file} {
		require.NoError(t, os.MkdirAll(filepath.Join(base, filepath.Dir(path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(base, path), []byte(path), 0o600))
	}
	require.NoError(t, os.Mkdir(filepath.Join(base, "empty"), 0o755))
	store := kago.New(map[string]string{
		outer: filepath.Join(base, "outer"), inner: filepath.Join(base, "outer/inner"), apart: filepath.Join(base, "apart"),
		empty: filepath.Join(base, "empty"), missing: filepath.Join(base, "missing"),
	}, nil)

	tests := []struct {
		name            string
		recorded, found kago.Location
		want            bool
		wantErr         error
	}{
		{name: "記録と同じ場所", recorded: kago.Location{PoolID: outer, Path: file}, found: kago.Location{PoolID: outer, Path: file}, want: true, wantErr: nil},
		{name: "記録したプールを含むプールで見つけた", recorded: kago.Location{PoolID: inner, Path: file}, found: kago.Location{PoolID: outer, Path: "inner/" + file}, want: true, wantErr: nil},
		{name: "記録したプールの中のプールで見つけた", recorded: kago.Location{PoolID: outer, Path: "inner/" + file}, found: kago.Location{PoolID: inner, Path: file}, want: true, wantErr: nil},
		{name: "重なったプールの、名前の同じ別のファイル", recorded: kago.Location{PoolID: outer, Path: file}, found: kago.Location{PoolID: inner, Path: file}, want: false, wantErr: nil},
		{name: "重ならないプールの、名前の同じ別のファイル", recorded: kago.Location{PoolID: apart, Path: file}, found: kago.Location{PoolID: outer, Path: file}, want: false, wantErr: nil},
		{name: "記録したディレクトリがない", recorded: kago.Location{PoolID: apart, Path: "ない/" + file}, found: kago.Location{PoolID: outer, Path: file}, want: false, wantErr: nil},
		{name: "設定にないプール", recorded: kago.Location{PoolID: absent, Path: file}, found: kago.Location{PoolID: outer, Path: file}, want: false, wantErr: kago.ErrPoolNotMounted},
		{name: "ディレクトリのないプール", recorded: kago.Location{PoolID: missing, Path: file}, found: kago.Location{PoolID: outer, Path: file}, want: false, wantErr: os.ErrNotExist},
		{name: "空のプール", recorded: kago.Location{PoolID: empty, Path: file}, found: kago.Location{PoolID: outer, Path: file}, want: false, wantErr: kago.ErrPoolEmpty},
		{name: "確認できないプールの、名前の違うファイル", recorded: kago.Location{PoolID: absent, Path: "別の番組.m2ts"}, found: kago.Location{PoolID: outer, Path: file}, want: false, wantErr: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := kago.NewFileSet()
			files.Add(tt.recorded)
			checker := store.NewChecker()
			defer checker.Close()

			got, err := files.Contains(checker, tt.found)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}
