package kago_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"text/template"
	"unicode/utf8"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

const (
	title    = "番組名"
	untitled = "untitled"
	date     = "20261009-2100"
	channel  = "こたつテスト1"
)

func TestSanitizeName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "plain", input: "【新】番組名 #1「サブタイトル」", want: "【新】番組名 #1「サブタイトル」"},
		{name: "path separators", input: "A/B\\C", want: "ABC"},
		{name: "characters Windows cannot use", input: `番組: "A" <B> | C? *`, want: "番組 A B  C"},
		{name: "control characters", input: "番組\x00名\t\n\x7f", want: title},
		{name: "invalid UTF-8", input: "番組\xff\xfe名", want: title},
		{name: "leading dots and spaces", input: " ..hidden", want: "hidden"},
		{name: "trailing dots and ideographic spaces", input: "番組名.　", want: title},
		{name: "parent directory", input: "..", want: untitled},
		{name: "empty", input: "", want: untitled},
		{name: "only separators", input: "///", want: untitled},
		{name: "Windows reserved name", input: "con", want: "con_"},
		{name: "Windows reserved name with an extension", input: "NUL.m2ts", want: "NUL_.m2ts"},
		{name: "Windows reserved name with trailing spaces", input: "COM1 .m2ts", want: "COM1 _.m2ts"},
		{name: "Windows reserved name with a superscript digit", input: "LPT¹", want: "LPT¹_"},
		{name: "Windows console", input: "CONOUT$", want: "CONOUT$_"},
		{name: "not a Windows reserved name", input: "CONSOLE.m2ts", want: "CONSOLE.m2ts"},
		{name: "COM without a digit", input: "COM", want: "COM"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, kago.SanitizeName(tt.input))
		})
	}
}

func TestRenderName(t *testing.T) {
	t.Parallel()

	tmpl := template.Must(template.New("name").Option("missingkey=error").Parse("{{.Date}} {{.Channel}} {{.Title}}"))
	type data struct {
		Date, Channel, Title string
	}

	tests := []struct {
		name   string
		data   data
		want   string
		maxLen int
	}{
		{
			name: "plain",
			data: data{Date: date, Channel: channel, Title: title},
			want: "20261009-2100 こたつテスト1 番組名.m2ts",
		},
		{
			// 値に入っている / を取り除くのは、呼ぶ側 (reserve.RenderFileName) の役目。
			name: "slashes create directories",
			data: data{Date: date, Channel: channel, Title: "前編/後編"},
			want: "20261009-2100 こたつテスト1 前編/後編.m2ts",
		},
		{
			name: "Windows reserved names in directories",
			data: data{Date: date, Channel: channel, Title: "/AUX/PRN"},
			want: "20261009-2100 こたつテスト1/AUX_/PRN_.m2ts",
		},
		{
			// 切り詰めて末尾の空白を取り除くと予約名だけが残るときも、_ を付ける。
			name: "Windows reserved names left by cutting",
			data: data{Date: date, Channel: channel, Title: "/CON" + strings.Repeat(" ", 252) + "a/NUL" + strings.Repeat("　", 82) + "あ"},
			want: "20261009-2100 こたつテスト1/CON_/NUL_.m2ts",
		},
		{
			name: "empty, dot and dot-dot elements are dropped",
			data: data{Date: date, Channel: channel, Title: "/../a//./b/../番組"},
			want: "20261009-2100 こたつテスト1/a/b/番組.m2ts",
		},
		{
			name: "a directory named untitled is kept",
			data: data{Date: date, Channel: channel, Title: "untitled/番組"},
			want: "20261009-2100 こたつテスト1 untitled/番組.m2ts",
		},
		{
			name: "characters Windows cannot use are removed from directories too",
			data: data{Date: date, Channel: channel, Title: "A: B?/番組"},
			want: "20261009-2100 こたつテスト1 A B/番組.m2ts",
		},
		{
			name: "directories deeper than the limit are dropped",
			data: data{Date: date, Channel: channel, Title: "1/2/3/4/5/6/7/8/9/10/番組"},
			want: "20261009-2100 こたつテスト1 1/2/3/4/5/6/7/8/番組.m2ts",
		},
		{
			// 3 バイトの文字を 200 文字並べ、600 バイトにする。
			name: "a long title is cut at a character boundary",
			data: data{Date: date, Channel: channel, Title: strings.Repeat("あ", 200)},
			// 名前が確定する前は .part を付けるので (#2449)、その 5 バイトを空ける。
			maxLen: 250,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := kago.RenderName(tmpl, tt.data, ".m2ts")
			require.NoError(t, err)
			if tt.want != "" {
				assert.Equal(t, tt.want, got)
			}
			assert.True(t, utf8.ValidString(got))
			assert.True(t, strings.HasSuffix(got, ".m2ts"))
			if tt.maxLen > 0 {
				assert.LessOrEqual(t, len(got), tt.maxLen)
				assert.Greater(t, len(got), tt.maxLen-3, "only the bytes of a partial character may be left over")
			}
		})
	}

	t.Run("invalid extension", func(t *testing.T) {
		t.Parallel()

		for _, ext := range []string{"m2ts", "./m2ts", "." + strings.Repeat("x", 20)} {
			_, err := kago.RenderName(tmpl, data{Date: date, Channel: channel, Title: title}, ext)
			require.ErrorIs(t, err, kago.ErrInvalidPath, ext)
		}
	})

	t.Run("a name cut at an ideographic space can be created", func(t *testing.T) {
		t.Parallel()

		// 切る位置の直前に全角空白が来るようにする。名前の先頭 (日付とチャンネルと空白) は 34 バイトで、
		// 上限の 255 バイトから ".part" と ".m2ts" を引いた 245 バイトまでに入れる。
		// 34 + 3×69 + 3 (全角空白) = 244 バイトで、次の文字を足すと 247 バイトになるので、全角空白の直後で切れる。
		long := strings.Repeat("あ", 69) + "\u3000" + strings.Repeat("い", 20)
		name, err := kago.RenderName(tmpl, data{Date: date, Channel: channel, Title: long}, ".m2ts")
		require.NoError(t, err)
		assert.NotContains(t, name, "\u3000.m2ts", "the trailing ideographic space must be trimmed")

		store := kago.New(map[string]string{poolMain: t.TempDir()}, nil)
		f, _, err := store.Create(poolMain, "", name)
		require.NoError(t, err)
		require.NoError(t, f.Close())
	})

	t.Run("template error", func(t *testing.T) {
		t.Parallel()

		_, err := kago.RenderName(tmpl, map[string]string{}, ".m2ts")
		require.Error(t, err)
	})
}

func TestCreate(t *testing.T) {
	t.Parallel()

	// 名前の上限は、.part の 5 バイトを空けた 250 バイト (#2449)。
	longName := strings.Repeat("あ", 81) + ".m2ts"
	require.LessOrEqual(t, len(longName), 250)

	tests := []struct {
		name  string
		dir   string
		file  string
		count int
		// existingDir は、dir を先に作っておくかどうか。
		existingDir bool
		wantRel     []string
	}{
		{
			name:    "sequence numbers for the same name",
			file:    fileName,
			count:   3,
			wantRel: []string{fileName, "番組 (2).m2ts", "番組 (3).m2ts"},
		},
		{
			name:        "in a subdirectory",
			dir:         "anime",
			file:        fileName,
			count:       2,
			existingDir: true,
			wantRel:     []string{"anime/番組.m2ts", "anime/番組 (2).m2ts"},
		},
		{
			name:    "creates missing directories",
			dir:     "GR/2026-10",
			file:    fileName,
			count:   1,
			wantRel: []string{"GR/2026-10/番組.m2ts"},
		},
		{
			name:  "a long name is cut to make room for the sequence number",
			file:  longName,
			count: 2,
			wantRel: []string{
				longName,
				// 250 バイトから " (2)" と ".m2ts" の 9 バイトを引いた 241 バイトに、3 バイトの文字が 80 文字入る。
				strings.Repeat("あ", 80) + " (2).m2ts",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount := t.TempDir()
			if tt.existingDir {
				require.NoError(t, os.Mkdir(filepath.Join(mount, tt.dir), 0o755))
			}
			store := kago.New(map[string]string{poolMain: mount}, nil)

			rels := []string{}
			for range tt.count {
				f, rel, err := store.Create(poolMain, tt.dir, tt.file)
				require.NoError(t, err)
				assert.Equal(t, filepath.Join(mount, rel), f.Name())
				require.NoError(t, f.Close())
				rels = append(rels, rel)
			}
			assert.Equal(t, tt.wantRel, rels)
			for _, rel := range rels {
				assert.LessOrEqual(t, len(filepath.Base(rel)), 255)
			}
		})
	}
}

func TestCreateConcurrently(t *testing.T) {
	t.Parallel()

	store := kago.New(map[string]string{poolMain: t.TempDir()}, nil)

	const n = 20
	var wg sync.WaitGroup
	rels := make(chan string, n)
	errs := make(chan error, n)
	for range n {
		wg.Go(func() {
			f, rel, err := store.Create(poolMain, "", fileName)
			if err != nil {
				errs <- err

				return
			}
			errs <- f.Close()
			rels <- rel
		})
	}
	wg.Wait()
	close(rels)
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	seen := map[string]bool{}
	for rel := range rels {
		assert.False(t, seen[rel], "%s was created twice", rel)
		seen[rel] = true
	}
	assert.Len(t, seen, n)
}

func TestCreateRejectsUnsanitizedName(t *testing.T) {
	t.Parallel()

	store := kago.New(map[string]string{poolMain: t.TempDir()}, nil)

	tests := []struct {
		name string
		file string
	}{
		{name: "separator", file: "../番組.m2ts"},
		{name: "control character", file: "番組\n.m2ts"},
		{name: "too long", file: strings.Repeat("a", 251) + ".m2ts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, _, err := store.Create(poolMain, "", tt.file)
			require.ErrorIs(t, err, kago.ErrInvalidPath)
		})
	}
}

// TestCreateDoesNotEscapeThePool は、プールの中のシンボリックリンクをたどって、プールの外にディレクトリを作らないことを確認する。
func TestCreateDoesNotEscapeThePool(t *testing.T) {
	t.Parallel()

	mount, outside := t.TempDir(), t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(mount, "link")))
	store := kago.New(map[string]string{poolMain: mount}, nil)

	_, _, err := store.Create(poolMain, "link/sub", fileName)
	require.Error(t, err)
	_, statErr := os.Stat(filepath.Join(outside, "sub"))
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

// TestRemoveDeletesEmptyDirectories は、録画を消して空になったディレクトリを、プールの直下まで遡って消し、
// 空でないディレクトリは残すことを確認する。
func TestRemoveDeletesEmptyDirectories(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	create := func(dir string) string {
		f, rel, err := store.Create(poolMain, dir, fileName)
		require.NoError(t, err)
		require.NoError(t, f.Close())

		return rel
	}
	removed := create("GR/2026-10")
	kept := create("GR/2026-11")

	require.NoError(t, store.Remove(poolMain, removed, uuid.Nil()))
	_, err := os.Stat(filepath.Join(mount, "GR/2026-10"))
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(mount, kept))
	require.NoError(t, err)

	require.NoError(t, store.Remove(poolMain, kept, uuid.Nil()))
	entries, err := os.ReadDir(mount)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// TestRemoveDoesNotFollowSymlinksOutOfThePool は、プールの中のシンボリックリンクをたどって、プールの外のファイルや
// 空のディレクトリを消さないことを確認する (#2721)。
func TestRemoveDoesNotFollowSymlinksOutOfThePool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		rel  string
	}{
		{name: "リンクしたディレクトリの中のファイル", rel: "a/x.m2ts"},
		{name: "リンクしたディレクトリの中の、空になるディレクトリ", rel: "a/sub/x.m2ts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount, outside := t.TempDir(), t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(outside, "sub"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(outside, "x.m2ts"), []byte("keep"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(outside, "sub", "x.m2ts"), []byte("keep"), 0o600))
			require.NoError(t, os.Symlink(outside, filepath.Join(mount, "a")))
			store := kago.New(map[string]string{poolMain: mount}, nil)

			err := store.Remove(poolMain, tt.rel, uuid.Nil())

			assert.FileExists(t, filepath.Join(outside, strings.TrimPrefix(tt.rel, "a/")))
			assert.DirExists(t, filepath.Join(outside, "sub"))
			require.Error(t, err)
		})
	}
}

// TestRemoveKeepsLinkedDirectories は、録画のあったディレクトリがプールの中を指すシンボリックリンクなら、リンクを消さないことを確認する (#3281)。
// リンクの先に残った録画を、リンクを通したパスで開けなくなるため。
func TestRemoveKeepsLinkedDirectories(t *testing.T) {
	t.Parallel()

	const target, link = "disk2", "link"
	tests := []struct {
		name string
		// link は、target を指すリンク。files は、置く録画ファイル。そのうち最初のものを消す。
		link  string
		files []string
		// wantGone は、消えるディレクトリ。
		wantGone string
	}{
		{name: "リンクの先にほかの録画が残る", link: link, files: []string{"link/a.m2ts", "link/b.m2ts"}},
		{name: "リンクの先が空になる", link: link, files: []string{"link/a.m2ts"}},
		{name: "リンクの下のディレクトリが空になる", link: link, files: []string{"link/sub/a.m2ts", "link/b.m2ts"}, wantGone: "link/sub"},
		{name: "リンクがディレクトリの中にある", link: "GR/link", files: []string{"GR/link/a.m2ts"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount := t.TempDir()
			linkDirectory(t, mount, target, tt.link)
			for _, file := range tt.files {
				require.NoError(t, os.MkdirAll(filepath.Join(mount, filepath.Dir(file)), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(mount, file), []byte("recording"), 0o600))
			}
			store := kago.New(map[string]string{poolMain: mount}, nil)

			require.NoError(t, store.Remove(poolMain, tt.files[0], uuid.Nil()))

			assert.NoFileExists(t, filepath.Join(mount, tt.files[0]))
			assertLinkedDirectory(t, mount, target, tt.link)
			for _, file := range tt.files[1:] {
				assert.FileExists(t, filepath.Join(mount, file))
			}
			if tt.wantGone != "" {
				assert.NoDirExists(t, filepath.Join(mount, tt.wantGone))
			}
		})
	}
}

// linkDirectory は、プール mount の中に、ディレクトリ target と、それを指す相対パスのシンボリックリンク link を作る。
func linkDirectory(t *testing.T, mount, target, link string) {
	t.Helper()

	require.NoError(t, os.Mkdir(filepath.Join(mount, target), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(mount, filepath.Dir(link)), 0o755))
	rel, err := filepath.Rel(filepath.Dir(link), target)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(rel, filepath.Join(mount, link)))
}

// assertLinkedDirectory は、プール mount の中の link が、ディレクトリ target を指すシンボリックリンクのままであることを確認する。
func assertLinkedDirectory(t *testing.T, mount, target, link string) {
	t.Helper()

	info, err := os.Lstat(filepath.Join(mount, link))
	require.NoError(t, err)
	assert.Equal(t, os.ModeSymlink, info.Mode().Type())
	want, err := os.Stat(filepath.Join(mount, target))
	require.NoError(t, err)
	got, err := os.Stat(filepath.Join(mount, link))
	require.NoError(t, err)
	assert.True(t, os.SameFile(want, got))
}

// TestCheckRemovable は、Remove で消せないファイルを、消す前に見分けることを確認する。
func TestCheckRemovable(t *testing.T) {
	t.Parallel()

	if os.Geteuid() <= 0 {
		t.Skip("the permissions of a directory do not restrict root, and Windows does not have them")
	}
	mount := t.TempDir()
	for name, mode := range map[string]os.FileMode{"writable": 0o755, "read-only": 0o555, "not-searchable": 0o600} {
		dir := filepath.Join(mount, name)
		require.NoError(t, os.Mkdir(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "x.m2ts"), []byte("x"), 0o600))
		require.NoError(t, os.Chmod(dir, mode))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(mount, "outside")))
	store := kago.New(map[string]string{poolMain: mount}, nil)

	tests := []struct {
		dir     string
		wantErr bool
	}{
		{dir: "writable", wantErr: false},
		{dir: "read-only", wantErr: true},
		{dir: "not-searchable", wantErr: true},
		{dir: "outside", wantErr: true},
	}
	for _, tt := range tests {
		err := store.CheckRemovable(poolMain, tt.dir+"/x.m2ts")
		assert.Equal(t, tt.wantErr, err != nil, "%s: %v", tt.dir, err)
	}
}

// TestRemoveWithoutPoolDirectory は、プールのディレクトリがなくても、ファイルがないものとして、生成ファイルのディレクトリを消すことを確認する。
func TestRemoveWithoutPoolDirectory(t *testing.T) {
	t.Parallel()

	dataRoot := t.TempDir()
	store := kago.New(map[string]string{poolMain: filepath.Join(t.TempDir(), "missing")}, nil).WithDataDir(dataRoot)
	fileID := uuid.New()
	segmentDir, err := store.CreateSegmentDir(fileID)
	require.NoError(t, err)

	require.NoError(t, store.Remove(poolMain, "GR/"+fileName, fileID))
	_, err = os.Stat(filepath.Join(dataRoot, segmentDir.Path))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// TestRemoveKeepsDirectoriesInTheSegmentDir は、生成ファイルのディレクトリの中にディレクトリがあれば、
// 生成ファイルのディレクトリではないとみなし、内容ごと消さないことを確認する。
func TestRemoveKeepsDirectoriesInTheSegmentDir(t *testing.T) {
	t.Parallel()

	mount, dataRoot := t.TempDir(), t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil).WithDataDir(dataRoot)
	f, rel, err := store.Create(poolMain, "", fileName)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	fileID := uuid.New()
	other := filepath.Join(dataRoot, fileID.String(), "sub", "other.m2ts")
	require.NoError(t, os.MkdirAll(filepath.Dir(other), 0o755))
	require.NoError(t, os.WriteFile(other, []byte("x"), 0o600))

	require.ErrorIs(t, store.Remove(poolMain, rel, fileID), kago.ErrInvalidPath)
	_, err = os.Stat(other)
	assert.NoError(t, err)
}

// TestRemoveDoesNotFollowSymlinksInTheSegmentDir は、生成ファイルのディレクトリの中のシンボリックリンクをたどらず、リンクだけを消すことを確認する。
func TestRemoveDoesNotFollowSymlinksInTheSegmentDir(t *testing.T) {
	t.Parallel()

	mount, dataRoot, outside := t.TempDir(), t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "keep.txt")
	require.NoError(t, os.WriteFile(target, []byte("x"), 0o600))
	store := kago.New(map[string]string{poolMain: mount}, nil).WithDataDir(dataRoot)
	f, rel, err := store.Create(poolMain, "", fileName)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	fileID := uuid.New()
	segmentDir, err := store.CreateSegmentDir(fileID)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(target, filepath.Join(dataRoot, segmentDir.Path, "link")))

	require.NoError(t, store.Remove(poolMain, rel, fileID))
	_, err = os.Stat(target)
	require.NoError(t, err)
	_, err = os.Lstat(filepath.Join(dataRoot, segmentDir.Path))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// TestBeginRename は、録画ファイルを移し、移す先に同じ名前があれば連番を付け、元のディレクトリが空になれば消すことを確認する。
func TestBeginRename(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	create := func(dir, name string) string {
		f, rel, err := store.Create(poolMain, dir, name)
		require.NoError(t, err)
		require.NoError(t, f.Close())

		return rel
	}
	from := create("old", fileName)
	create("GR", "新しい名前.m2ts")

	move, err := store.BeginRename(poolMain, from, "GR", "新しい名前.m2ts", 1)
	require.NoError(t, err)
	got := move.To()
	assert.Equal(t, "GR/新しい名前 (2).m2ts", got)
	require.NoError(t, move.Finish())
	_, err = os.Stat(filepath.Join(mount, "old"))
	require.ErrorIs(t, err, os.ErrNotExist, "the emptied directory is removed")

	same, err := store.BeginRename(poolMain, got, "GR", "新しい名前.m2ts", 2)
	require.NoError(t, err)
	assert.Equal(t, got, same.To())
	require.NoError(t, same.Finish())
	assert.FileExists(t, filepath.Join(mount, got), "renaming to the same name keeps the file")

	_, err = store.BeginRename(poolMain, got, "../outside", fileName, 1)
	require.ErrorIs(t, err, kago.ErrInvalidPath)
}

// TestRestore は、付け直しで移したファイルを、元のパスへ戻すことを確認する (#917)。
// 元の名前は、今の整え方で使えない文字を含むことがあるので、整え直さずに戻す。
func TestRestore(t *testing.T) {
	t.Parallel()

	const (
		// unsanitized は、整え方を変える前に付いた名前。今の SanitizeName は先頭の空白を取り除く。
		// 半角の : のような Windows で使えない文字は、Windows ではファイルを置けないので使わない。
		unsanitized = "old/ 古い名前.m2ts"
		moved       = "GR/新しい名前.m2ts"
	)
	tests := []struct {
		name string
		// occupied は、戻す前に、元のパスに別のファイルを置くかどうか。
		occupied bool
		wantErr  bool
	}{
		{name: "今の整え方で使えない文字を含む元の名前に戻し、消えた元のディレクトリを作り直す", occupied: false, wantErr: false},
		{name: "元のパスに別のファイルがあれば、上書きせずに失敗する", occupied: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount := t.TempDir()
			store := kago.New(map[string]string{poolMain: mount}, nil)
			require.NoError(t, os.MkdirAll(filepath.Join(mount, "GR"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(mount, moved), []byte("recording"), 0o600))
			if tt.occupied {
				require.NoError(t, os.MkdirAll(filepath.Join(mount, "old"), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(mount, unsanitized), []byte("other"), 0o600))
			}

			err := store.Restore(poolMain, moved, unsanitized)
			if tt.wantErr {
				require.Error(t, err)
				got, err := os.ReadFile(filepath.Join(mount, unsanitized))
				require.NoError(t, err)
				assert.Equal(t, "other", string(got), "the existing file is not overwritten")
				_, err = os.Stat(filepath.Join(mount, moved))
				require.NoError(t, err, "the moved file stays")

				return
			}
			require.NoError(t, err)
			got, err := os.ReadFile(filepath.Join(mount, unsanitized))
			require.NoError(t, err)
			assert.Equal(t, "recording", string(got))
			_, err = os.Stat(filepath.Join(mount, "GR"))
			require.ErrorIs(t, err, os.ErrNotExist, "the emptied directory is removed")
		})
	}

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	require.ErrorIs(t, store.Restore(poolMain, moved, "../outside.m2ts"), kago.ErrInvalidPath)

	// 元と同じパスなら、何もしない。
	require.NoError(t, os.WriteFile(filepath.Join(mount, "same.m2ts"), []byte("recording"), 0o600))
	require.NoError(t, store.Restore(poolMain, "same.m2ts", "./same.m2ts"))
	_, err := os.Stat(filepath.Join(mount, "same.m2ts"))
	require.NoError(t, err)
}

// TestRestoreToTheSameFileWithAnotherName は、大文字と小文字や正規化だけを変えた付け直しを戻すとき、元のパスが自分自身として見つかっても、
// ふさがっているとみなさずに戻すことを確認する (#1095)。大文字と小文字を区別するファイルシステムでは、その代わりに、ハードリンクを置く。
func TestRestoreToTheSameFileWithAnotherName(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	store := kago.New(map[string]string{poolMain: mount}, nil)
	require.NoError(t, os.WriteFile(filepath.Join(mount, "NEW.m2ts"), []byte("recording"), 0o600))
	linkIfDistinct(t, filepath.Join(mount, "NEW.m2ts"), filepath.Join(mount, "new.m2ts"))

	require.NoError(t, store.Restore(poolMain, "NEW.m2ts", "new.m2ts"))
	got, err := os.ReadFile(filepath.Join(mount, "new.m2ts"))
	require.NoError(t, err)
	assert.Equal(t, "recording", string(got))
}

// linkIfDistinct は、name を target と同じファイルにする。大文字と小文字や正規化を区別しないファイルシステムで、name が
// すでに target と同じファイルを指すなら、何もしない。区別するファイルシステムでは、ハードリンクを置いて、同じことを起こす。
func linkIfDistinct(t *testing.T, target, name string) {
	t.Helper()

	if _, err := os.Stat(name); err == nil {
		return
	}
	require.NoError(t, os.Link(target, name))
}

// partName と sequencedPartName は、名前が確定する前の録画ファイルの名前 (#2449)。
const (
	partName          = fileName + kago.PartSuffix
	sequencedPartName = "番組 (2).m2ts" + kago.PartSuffix
)

// TestCreatePart は、名前が確定する前の録画ファイルを .part を付けて作り、.part の付いた名前と付かない名前の
// どちらかがあれば、次の連番にすることを確認する (#2449)。
func TestCreatePart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// existing は、先に置いておくファイル。
		existing []string
		want     string
	}{
		{
			name:     "no file with the name",
			existing: []string{},
			want:     partName,
		},
		{
			name:     "a settled file takes the name",
			existing: []string{fileName},
			want:     sequencedPartName,
		},
		{
			name:     "a file being written takes the name",
			existing: []string{partName},
			want:     sequencedPartName,
		},
		{
			name:     "both forms take their names",
			existing: []string{fileName, sequencedPartName},
			want:     "番組 (3).m2ts.part",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount := t.TempDir()
			for _, name := range tt.existing {
				require.NoError(t, os.WriteFile(filepath.Join(mount, name), nil, 0o600))
			}
			store := kago.New(map[string]string{poolMain: mount}, nil)

			f, rel, err := store.CreatePart(poolMain, "", fileName)
			require.NoError(t, err)
			require.NoError(t, f.Close())
			assert.Equal(t, tt.want, rel)
			assert.Equal(t, filepath.Join(mount, rel), f.Name())
			entries, err := os.ReadDir(mount)
			require.NoError(t, err)
			assert.Len(t, entries, len(tt.existing)+1, "no other file is left behind")
		})
	}
}

// TestSettle は、.part を外して確定した名前に移し、確定した名前がふさがっていれば次の連番に移すことを確認する (#2449)。
func TestSettle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		existing []string
		rel      string
		want     string
		wantErr  error
	}{
		{
			name:     "removes the suffix",
			existing: []string{"GR/番組.m2ts.part"},
			rel:      "GR/番組.m2ts.part",
			want:     "GR/番組.m2ts",
		},
		{
			name:     "a settled file is not overwritten",
			existing: []string{partName, fileName},
			rel:      partName,
			want:     "番組 (2).m2ts",
		},
		{
			name:     "a name another recording is writing is skipped",
			existing: []string{partName, fileName, sequencedPartName},
			rel:      partName,
			want:     "番組 (3).m2ts",
		},
		{
			name:     "a path without the suffix is kept",
			existing: []string{fileName},
			rel:      fileName,
			want:     fileName,
		},
		{
			// 確定した名前のファイルは、ほかの録画のものかもしれないので、自分のものとみなさない。
			name:     "a settled file of the same name is not taken as the missing file",
			existing: []string{fileName},
			rel:      partName,
			wantErr:  os.ErrNotExist,
		},
		{
			name:     "a missing file",
			existing: []string{},
			rel:      partName,
			wantErr:  os.ErrNotExist,
		},
		{
			name:     "a path outside the pool",
			existing: []string{},
			rel:      "../番組.m2ts.part",
			wantErr:  kago.ErrInvalidPath,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mount := t.TempDir()
			for _, name := range tt.existing {
				require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(mount, name)), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(mount, name), []byte(name), 0o600))
			}
			store := kago.New(map[string]string{poolMain: mount}, nil)

			got, err := store.Settle(poolMain, tt.rel)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			body, err := os.ReadFile(filepath.Join(mount, got))
			require.NoError(t, err)
			if kago.IsPart(tt.rel) && slices.Contains(tt.existing, tt.rel) {
				assert.Equal(t, tt.rel, string(body), "the file being written is the one moved")
				_, err = os.Stat(filepath.Join(mount, tt.rel))
				require.ErrorIs(t, err, os.ErrNotExist)
			}
		})
	}
}

// TestBeginRenameSkipsANameBeingWritten は、移す先の名前で、ほかの録画が .part を付けて書いている途中なら、次の連番に移すことを確認する (#2449)。
func TestBeginRenameSkipsANameBeingWritten(t *testing.T) {
	t.Parallel()

	mount := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(mount, "古い名前.m2ts"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(mount, "新しい名前.m2ts.part"), nil, 0o600))
	store := kago.New(map[string]string{poolMain: mount}, nil)

	move, err := store.BeginRename(poolMain, "古い名前.m2ts", "", "新しい名前.m2ts", 1)
	require.NoError(t, err)
	assert.Equal(t, "新しい名前 (2).m2ts", move.To())
}
