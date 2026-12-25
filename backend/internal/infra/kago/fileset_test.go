package kago_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		apart   = "separate"
		empty   = "empty"
		missing = "missing"
		absent  = "absent"
		file    = "番組.m2ts"
	)
	base := t.TempDir()
	for _, path := range []string{"outer/inner/" + file, "outer/" + file, "separate/" + file} {
		require.NoError(t, os.MkdirAll(filepath.Join(base, filepath.Dir(path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(base, path), []byte(path), 0o600))
	}
	require.NoError(t, os.Mkdir(filepath.Join(base, "empty"), 0o755))
	store := kago.New(map[string]string{
		outer: filepath.Join(base, "outer"), inner: filepath.Join(base, "outer/inner"), apart: filepath.Join(base, "separate"),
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

// TestFileSetContainsAlias は、見つけたファイルが、記録したファイルと別のディレクトリにあるときの扱いを確認する (設計書 5.6)。
// 実体が別に見えても、名前、大きさ、更新日時が同じなら、同じファイルかもしれないものとする。記録のパスがシンボリックリンクなら、
// リンクの先のファイルを記録したものとする。残ったハードリンクは、記録したものとはしない (設計書 4.7)。
func TestFileSetContainsAlias(t *testing.T) {
	t.Parallel()

	const (
		recorded = "番組/録画.m2ts"
		sameName = "別/録画.m2ts"
	)
	modified := time.Now().Add(-24 * time.Hour)
	write := func(t *testing.T, path, body string, at time.Time) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		require.NoError(t, os.Chtimes(path, at, at))
	}
	tests := []struct {
		name string
		// found は、見つけたファイルのパス。setup は、記録したファイル rec と、見つけたファイル path を置く。
		found   string
		setup   func(t *testing.T, rec, path string)
		want    bool
		wantErr error
	}{
		{name: "大きさと更新日時も同じ", found: sameName, setup: func(t *testing.T, rec, path string) {
			t.Helper()
			write(t, rec, "ts", modified)
			write(t, path, "ts", modified)
		}, want: false, wantErr: kago.ErrLookalike},
		{name: "更新日時が違う", found: sameName, setup: func(t *testing.T, rec, path string) {
			t.Helper()
			write(t, rec, "ts", modified)
			write(t, path, "ts", modified.Add(time.Hour))
		}, want: false, wantErr: nil},
		{name: "大きさが違う", found: sameName, setup: func(t *testing.T, rec, path string) {
			t.Helper()
			write(t, rec, "ts", modified)
			write(t, path, "tsts", modified)
		}, want: false, wantErr: nil},
		{name: "ハードリンク", found: sameName, setup: func(t *testing.T, rec, path string) {
			t.Helper()
			write(t, rec, "ts", modified)
			require.NoError(t, os.Link(rec, path))
		}, want: false, wantErr: nil},
		{name: "記録のパスのシンボリックリンクの先", found: sameName, setup: func(t *testing.T, rec, path string) {
			t.Helper()
			write(t, path, "ts", modified)
			require.NoError(t, os.Symlink(path, rec))
		}, want: true, wantErr: nil},
		{name: "記録のパスのシンボリックリンクの先で、名前も違う", found: "別/0001.m2ts", setup: func(t *testing.T, rec, path string) {
			t.Helper()
			write(t, path, "ts", modified)
			require.NoError(t, os.Symlink(path, rec))
		}, want: true, wantErr: nil},
		{name: "切れたシンボリックリンク", found: sameName, setup: func(t *testing.T, rec, path string) {
			t.Helper()
			write(t, path, "ts", modified)
			require.NoError(t, os.Symlink(path+".none", rec))
		}, want: false, wantErr: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			for _, path := range []string{recorded, tt.found} {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(path)), 0o755))
			}
			tt.setup(t, filepath.Join(dir, recorded), filepath.Join(dir, tt.found))
			files := kago.NewFileSet()
			files.Add(kago.Location{PoolID: poolMain, Path: recorded})
			checker := kago.New(map[string]string{poolMain: dir}, nil).NewChecker()
			defer checker.Close()

			got, err := files.Contains(checker, kago.Location{PoolID: poolMain, Path: tt.found})
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}

// 記録した場所の 1 つを確認できなくても、名前の違うファイルまで、記録にあるかもしれないものとして扱わない。
func TestFileSetContainsUninspectable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// recorded は、確認できない記録のパス。link があれば、そこに、自分自身を指すシンボリックリンクを置く。
		recorded string
		link     string
		wantErr  bool
		// inspected は、記録した場所をすべて確認できたとするかどうか。
		inspected bool
	}{
		{name: "開けない長さの名前", recorded: strings.Repeat("a", 300) + ".m2ts", link: "", wantErr: false, inspected: true},
		{name: "確認できないディレクトリの中", recorded: "loop/番組.m2ts", link: "loop", wantErr: false, inspected: false},
		// リンクの先は名前が違うことがあるので、どのファイルも、リンクの先でないとは言い切れない。
		{name: "先を確認できないシンボリックリンク", recorded: "番組.m2ts", link: "番組.m2ts", wantErr: true, inspected: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "別の番組.m2ts"), []byte("ts"), 0o600))
			if tt.link != "" {
				// Windows では、リンクを作るときに先がディレクトリでないと、ファイルへのリンクになり、その中はないものになる。
				// 先に置いたディレクトリへのリンクを作ってから、ディレクトリと入れ替える。
				link, temp := filepath.Join(dir, tt.link), filepath.Join(dir, "temp")
				require.NoError(t, os.Mkdir(link, 0o755))
				require.NoError(t, os.Symlink(link, temp))
				require.NoError(t, os.Remove(link))
				require.NoError(t, os.Rename(temp, link))
			}
			files := kago.NewFileSet()
			files.Add(kago.Location{PoolID: poolMain, Path: tt.recorded})
			checker := kago.New(map[string]string{poolMain: dir}, nil).NewChecker()
			defer checker.Close()

			got, err := files.Contains(checker, kago.Location{PoolID: poolMain, Path: "別の番組.m2ts"})
			assert.False(t, got)
			_, lstatErr := os.Lstat(filepath.Join(dir, filepath.FromSlash(tt.recorded)))
			assert.Equal(t, tt.inspected, files.Inspected(checker) == nil, "Lstat: %#v", lstatErr)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
