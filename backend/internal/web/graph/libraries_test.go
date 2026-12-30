package graph_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/googledrive"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/googletest"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	librariesQuery         = `{ libraries { name kind } }`
	libraryDirectoryQuery  = `query($library: String!, $path: String!) { libraryDirectory(library: $library, path: $path) { path names library { name } entries { name path directory size playable } } }`
	libraryFileQuery       = `query($library: String!, $path: String!) { libraryFile(library: $library, path: $path) { id fileId name size videoFormat watchPositionMs streamUrl hlsUrl jikkyoCommentsUrl thumbnailUrl previewUrl cmSections { startSeconds endSeconds } autoCaptions { startSeconds endSeconds text } autoCaptionsStatus { state model count progress { ratio remainingSeconds } } broadcast { networkId serviceId serviceName service { name } jikkyoChannelId recordedFrom program { eventId name endAt } } quality { drops } index { complete seekableSeconds durationSeconds } } }`
	generateLibraryCaps    = `mutation($id: ID!) { generateLibraryCaptions(id: $id) { id autoCaptionsStatus { state } } }`
	saveLibraryPosition    = `mutation($id: ID!, $positionMs: Int64!) { saveLibraryWatchPosition(id: $id, positionMs: $positionMs) { id watchPositionMs } }`
	libraryTestFileContent = "../../../testdata/ts/test.ts"
	// animeLibrary は、テストのフォルダのライブラリの名前。discM2TS と episodePath は、その中のファイルのパス。
	animeLibrary = "anime"
	discM2TS     = "disc.m2ts"
	episodePath  = "show/ep1.ts"
	episodeName  = "ep1.ts"
	showDir      = "show"
	// varLibrary と varPath は、ライブラリとパスを渡す変数の名前。
	varLibrary = "library"
	varPath    = "path"
	// disconnectedDrive は、接続が切れた Google Drive のライブラリの名前。
	disconnectedDrive = "drive"
	// varQuery は、検索の語を渡す変数の名前。
	varQuery = "query"
)

type libraryFileResult struct {
	LibraryFile struct {
		ID                string  `json:"id"`
		FileID            string  `json:"fileId"`
		Name              string  `json:"name"`
		Size              int64   `json:"size"`
		VideoFormat       string  `json:"videoFormat"`
		WatchPositionMs   *int64  `json:"watchPositionMs"`
		StreamURL         string  `json:"streamUrl"`
		HlsURL            string  `json:"hlsUrl"`
		JikkyoCommentsURL string  `json:"jikkyoCommentsUrl"`
		ThumbnailURL      *string `json:"thumbnailUrl"`
		PreviewURL        *string `json:"previewUrl"`
		AutoCaptions      []struct {
			StartSeconds float64 `json:"startSeconds"`
			EndSeconds   float64 `json:"endSeconds"`
			Text         string  `json:"text"`
		} `json:"autoCaptions"`
		AutoCaptionsStatus struct {
			State    string  `json:"state"`
			Model    *string `json:"model"`
			Count    int     `json:"count"`
			Progress *struct {
				Ratio            float64 `json:"ratio"`
				RemainingSeconds *int    `json:"remainingSeconds"`
			} `json:"progress"`
		} `json:"autoCaptionsStatus"`
		CMSections []struct {
			StartSeconds float64 `json:"startSeconds"`
			EndSeconds   float64 `json:"endSeconds"`
		} `json:"cmSections"`
		Broadcast *struct {
			NetworkID   *int                   `json:"networkId"`
			ServiceID   int                    `json:"serviceId"`
			ServiceName string                 `json:"serviceName"`
			Service     *struct{ Name string } `json:"service"`
			Program     *struct {
				EventID int        `json:"eventId"`
				Name    string     `json:"name"`
				EndAt   *time.Time `json:"endAt"`
			} `json:"program"`
		} `json:"broadcast"`
		Quality *struct {
			Drops int64 `json:"drops"`
		} `json:"quality"`
		Index struct {
			Complete        bool     `json:"complete"`
			SeekableSeconds float64  `json:"seekableSeconds"`
			DurationSeconds *float64 `json:"durationSeconds"`
		} `json:"index"`
	} `json:"libraryFile"`
}

// loadLibraryTS は、testdata/ts/test.ts を返す。
func loadLibraryTS(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.FromSlash(libraryTestFileContent))
	require.NoError(t, err)

	return data
}

// libraryParts は、ライブラリのテストで、サーバーの外から触る部品。
type libraryParts struct {
	// dir は、ライブラリ anime のディレクトリ。
	dir string
	// images は、画像を作るジョブを入れる代わりに、入れたジョブを記録する。
	images *fakeImages
	// indexer は、インデックスと画像の保存先を読み書きする。
	indexer *filelib.Indexer
	// dataDir は、データディレクトリ。
	dataDir string
}

// newLibraryFixture は、保存先プール main と、フォルダのライブラリ anime を持つ GraphQL のサーバーを立てる。
// anime には、番組の TS (show/ep1.ts)、再生できないファイル、隠しファイル、Blu-ray の .m2ts (disc.m2ts) を置く。
func newLibraryFixture(t *testing.T) (*fixture, *libraryParts) {
	t.Helper()

	poolDir, libraryDir, dataDir := t.TempDir(), t.TempDir(), t.TempDir()
	data := loadLibraryTS(t)
	require.NoError(t, os.MkdirAll(filepath.Join(libraryDir, showDir), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(libraryDir, showDir, episodeName), data, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(libraryDir, "notes.txt"), []byte("notes"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(libraryDir, ".hidden.ts"), data, 0o600))
	bdav := make([]byte, 192*64)
	for k := range 64 {
		bdav[k*192+4] = 0x47
	}
	require.NoError(t, os.WriteFile(filepath.Join(libraryDir, discM2TS), bdav, 0o600))
	// 接続していない Google Drive は、一覧に出さず、開けない (#1902)。
	disconnected := medialib.NewDrive(googledrive.NewClient(nil, "http://127.0.0.1:9", nil),
		&googletest.Scope{Disconnected: true, Selected: []*medialib.DriveFolder{{ID: "folder", DriveID: "", Library: disconnectedDrive}}}, time.Now)
	libraries := medialib.NewSet(map[string]string{poolMain: poolDir}, []string{poolMain}, map[string]string{animeLibrary: libraryDir}).
		WithProvider(disconnected)
	// 置いたばかりのファイルは書いている途中とみなされるので、時計を進めておく。
	indexer := filelib.NewIndexer(dataDir, libraries, clocktest.NewFake(time.Now().Add(time.Hour)), slog.New(slog.DiscardHandler), true)
	// テストを終えるときに、インデックスを作る処理を止めてから一時ディレクトリを消させる。
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		assert.NoError(t, indexer.Run(ctx))
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	images := new(fakeImages)

	f := newFixture(t, &graph.Options{Libraries: libraries, LibrarySource: filelib.NewSource(libraries, indexer), LibraryJobs: images})

	return f, &libraryParts{dir: libraryDir, images: images, indexer: indexer, dataDir: dataDir}
}

// TestLibraries は、保存先プールとフォルダをライブラリとして返し、ディレクトリの内容は、ディレクトリと再生できるファイルだけを返すことを確認する (#1734)。
func TestLibraries(t *testing.T) {
	t.Parallel()

	f, _ := newLibraryFixture(t)
	viewer := f.as(t, "viewer", domain.RoleViewer)
	var libraries struct {
		Libraries []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"libraries"`
	}
	require.Empty(t, viewer.query(t, librariesQuery, map[string]any{}, &libraries), "視聴者ロールのユーザーも使える")
	require.Len(t, libraries.Libraries, 2)
	assert.Equal(t, poolMain, libraries.Libraries[0].Name)
	assert.Equal(t, "POOL", libraries.Libraries[0].Kind)
	assert.Equal(t, animeLibrary, libraries.Libraries[1].Name)
	assert.Equal(t, "FOLDER", libraries.Libraries[1].Kind)

	type entry struct {
		Name      string `json:"name"`
		Path      string `json:"path"`
		Directory bool   `json:"directory"`
		Size      int64  `json:"size"`
		Playable  bool   `json:"playable"`
	}
	tests := []struct {
		name      string
		library   string
		path      string
		wantCodes []string
		want      []entry
	}{
		{
			name: "root", library: animeLibrary, path: "",
			// ディレクトリを先に、再生できるファイルを後に並べる。再生できないファイルと隠しファイルは返さない。
			want: []entry{{Name: showDir, Path: showDir, Directory: true}, {Name: discM2TS, Path: discM2TS, Size: 192 * 64, Playable: true}},
		},
		{name: "subdirectory", library: animeLibrary, path: showDir, want: []entry{{Name: episodeName, Path: episodePath, Size: 1125744, Playable: true}}},
		{name: "outside", library: animeLibrary, path: "..", wantCodes: []string{codeBadUserInput}},
		{name: "missing directory", library: animeLibrary, path: "missing", wantCodes: []string{codeNotFound}},
		{name: "missing library", library: "missing", path: "", wantCodes: []string{codeNotFound}},
		{name: "disconnected Google Drive", library: disconnectedDrive, path: "", wantCodes: []string{codeNotFound}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got struct {
				LibraryDirectory struct {
					Path    string   `json:"path"`
					Names   []string `json:"names"`
					Entries []entry  `json:"entries"`
				} `json:"libraryDirectory"`
			}
			codes := f.query(t, libraryDirectoryQuery, map[string]any{varLibrary: tt.library, varPath: tt.path}, &got)
			assert.Equal(t, tt.wantCodes, nonNil(codes))
			if len(tt.wantCodes) == 0 {
				assert.Equal(t, tt.path, got.LibraryDirectory.Path)
				assert.Equal(t, tt.want, got.LibraryDirectory.Entries)
				// フォルダのライブラリでは、パンくずの名前は、パスの階層そのもの。
				wantNames := []string{}
				if tt.path != "" {
					wantNames = strings.Split(tt.path, "/")
				}
				assert.Equal(t, wantNames, got.LibraryDirectory.Names)
			}
		})
	}
}

// TestLibrarySearch は、フォルダのライブラリで、名前の部分一致でディレクトリの下を探せることを確認する (#1902)。
func TestLibrarySearch(t *testing.T) {
	t.Parallel()

	f, _ := newLibraryFixture(t)
	viewer := f.as(t, "viewer", domain.RoleViewer)
	const search = `query($library: String!, $path: String!, $query: String!) {
		librarySearch(library: $library, path: $path, query: $query) { truncated hits { folderNames entry { name path playable } } } }`
	type result struct {
		LibrarySearch struct {
			Truncated bool `json:"truncated"`
			Hits      []struct {
				FolderNames []string `json:"folderNames"`
				Entry       struct {
					Name     string `json:"name"`
					Path     string `json:"path"`
					Playable bool   `json:"playable"`
				} `json:"entry"`
			} `json:"hits"`
		} `json:"librarySearch"`
	}
	tests := []struct {
		name      string
		library   string
		path      string
		query     string
		wantPaths []string
		wantCodes []string
	}{
		{name: "root", library: animeLibrary, path: "", query: "EP1", wantPaths: []string{episodePath}},
		{name: "folder", library: animeLibrary, path: showDir, query: "ts", wantPaths: []string{episodePath}},
		{name: "no match", library: animeLibrary, path: "", query: "notes", wantPaths: []string{}},
		{name: "empty query", library: animeLibrary, path: "", query: "  ", wantCodes: []string{codeBadUserInput}},
		{name: "parent", library: animeLibrary, path: "..", query: "ts", wantCodes: []string{codeBadUserInput}},
		{name: "disconnected Google Drive", library: disconnectedDrive, path: "", query: "ts", wantCodes: []string{codeNotFound}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got result
			codes := viewer.query(t, search, map[string]any{varLibrary: tt.library, varPath: tt.path, varQuery: tt.query}, &got)
			assert.Equal(t, tt.wantCodes, nonNil(codes))
			if len(tt.wantCodes) > 0 {
				return
			}
			paths := []string{}
			for _, hit := range got.LibrarySearch.Hits {
				paths = append(paths, hit.Entry.Path)
				assert.True(t, hit.Entry.Playable)
				// フォルダの名前は、パスの階層そのもの。
				assert.Equal(t, []string{showDir}, hit.FolderNames)
			}
			assert.Equal(t, tt.wantPaths, paths)
			assert.False(t, got.LibrarySearch.Truncated)
		})
	}
}

// nonNil は、空のエラーコードの一覧を nil にそろえる。
func nonNil(codes []string) []string {
	if len(codes) == 0 {
		return nil
	}

	return codes
}

// TestLibraryFile は、ファイルを開くとインデックスを作り始め、作り終えたらシークできる所と長さを返し、再生位置をユーザーごとに保存することを確認する (#1734)。
func TestLibraryFile(t *testing.T) {
	t.Parallel()

	f, parts := newLibraryFixture(t)
	libraryDir, images, indexer := parts.dir, parts.images, parts.indexer
	variables := map[string]any{varLibrary: animeLibrary, varPath: episodePath}
	var file libraryFileResult
	require.Eventually(t, func() bool {
		require.Empty(t, f.query(t, libraryFileQuery, variables, &file))

		return file.LibraryFile.Index.Complete
	}, 10*time.Second, 20*time.Millisecond)
	encoded := filelib.Ref{Library: animeLibrary, Path: episodePath}.Encode()
	info, err := os.Stat(filepath.Join(libraryDir, filepath.FromSlash(episodePath)))
	require.NoError(t, err)
	fileID := filelib.FileID(filelib.Ref{Library: animeLibrary, Path: episodePath}, info.Size(), info.ModTime())
	assert.Equal(t, graph.GlobalID("LibraryFile", fileID+"."+encoded), file.LibraryFile.ID)
	assert.Equal(t, fileID, file.LibraryFile.FileID, "端末に保存するときの名前に使う、パスを含まない ID")
	assert.Equal(t, episodeName, file.LibraryFile.Name)
	assert.Equal(t, "HD", file.LibraryFile.VideoFormat)
	assert.Equal(t, "/internal/streams/library/"+encoded, file.LibraryFile.StreamURL)
	assert.Positive(t, file.LibraryFile.Index.SeekableSeconds)
	require.NotNil(t, file.LibraryFile.Index.DurationSeconds)
	assert.GreaterOrEqual(t, *file.LibraryFile.Index.DurationSeconds, file.LibraryFile.Index.SeekableSeconds)
	assert.Nil(t, file.LibraryFile.WatchPositionMs)
	// 放送の情報と実況の過去ログの URL (#1734 の 2 段階目)。局は Kotatsu にないので、service は null で、SDT の名前を返す。
	assert.Equal(t, "/internal/media/library/"+encoded+"/jikkyo.json", file.LibraryFile.JikkyoCommentsURL)
	// 画像はまだないので null で、インデックスを作り終えたファイルを取得すると、作るジョブを入れる。
	assert.Nil(t, file.LibraryFile.ThumbnailURL)
	assert.Nil(t, file.LibraryFile.PreviewURL)
	assert.Contains(t, images.kinds(), "library_images_generate")
	// CM の区間も、まだ見分けていないので null で、見分けるジョブを入れる。
	assert.Nil(t, file.LibraryFile.CMSections)
	assert.Contains(t, images.kinds(), "library_cm_detect")
	// 画像を作り終えたら、ファイルの ID を付けた URL を返す。プレビュー画像を作っていなければ、代表画像だけを返す。
	ref := filelib.Ref{Library: animeLibrary, Path: episodePath}
	dir, err := indexer.ImageDir(ref)
	require.NoError(t, err)
	require.NoError(t, filelib.WriteFile(dir, filelib.ThumbnailFileName, []byte("jpeg")))
	require.NoError(t, indexer.MarkImages(ref, fileID))
	var made libraryFileResult
	require.Empty(t, f.query(t, libraryFileQuery, variables, &made))
	assert.Equal(t, new("/internal/media/library/"+encoded+"/thumbnail.jpg?v="+fileID), made.LibraryFile.ThumbnailURL)
	assert.Nil(t, made.LibraryFile.PreviewURL)
	require.NoError(t, filelib.WriteFile(dir, filelib.PreviewFileName, []byte("jpeg")))
	require.Empty(t, f.query(t, libraryFileQuery, variables, &made))
	assert.Equal(t, new("/internal/media/library/"+encoded+"/preview.jpg?v="+fileID), made.LibraryFile.PreviewURL)
	// 見分けたら、区間を再生の 0 秒からの秒で返す。
	require.NoError(t, indexer.WriteCM(ref, &filelib.CMResult{
		FileID: fileID, Detector: "ffmpeg", Version: 1, Note: "",
		Sections: []*filelib.CMSection{{Start: 1500 * time.Millisecond, End: 16500 * time.Millisecond}},
	}))
	require.Empty(t, f.query(t, libraryFileQuery, variables, &made))
	require.Len(t, made.LibraryFile.CMSections, 1)
	assert.InDelta(t, 1.5, made.LibraryFile.CMSections[0].StartSeconds, 1e-9)
	assert.InDelta(t, 16.5, made.LibraryFile.CMSections[0].EndSeconds, 1e-9)

	// 字幕の自動生成は、頼まれたときだけ。視聴者ロールのユーザーは頼めない。
	assert.Empty(t, made.LibraryFile.AutoCaptions)
	assert.Equal(t, "NOT_GENERATED", made.LibraryFile.AutoCaptionsStatus.State)
	assert.Equal(t, []string{codeForbidden},
		f.as(t, "captions-viewer", domain.RoleViewer).query(t, generateLibraryCaps, map[string]any{"id": made.LibraryFile.ID}, nil))
	require.Empty(t, f.query(t, generateLibraryCaps, map[string]any{"id": made.LibraryFile.ID}, nil))
	assert.Contains(t, images.kinds(), "library_auto_captions")
	// 生成している間は、今の試行の進み具合を返す。
	assert.Nil(t, made.LibraryFile.AutoCaptionsStatus.Progress)
	jobArgs, err := json.Marshal(&filelib.CaptionsArgs{Library: animeLibrary, Path: episodePath, FileID: fileID})
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `WITH job AS (
		INSERT INTO river_job (args, kind, max_attempts, queue, state, attempt, attempted_at)
		VALUES ($1, 'library_auto_captions', 3, 'captions', 'running', 1, $2) RETURNING id
	) INSERT INTO job_progress (job_id, attempt, ratio, remaining_ms, updated_at) SELECT id, 1, 0.25, 74600, $2 FROM job`, jobArgs, testNow())
	require.NoError(t, err)
	require.Empty(t, f.query(t, libraryFileQuery, variables, &made))
	assert.Equal(t, "RUNNING", made.LibraryFile.AutoCaptionsStatus.State)
	require.NotNil(t, made.LibraryFile.AutoCaptionsStatus.Progress)
	assert.InDelta(t, 0.25, made.LibraryFile.AutoCaptionsStatus.Progress.Ratio, 1e-9)
	assert.Equal(t, new(75), made.LibraryFile.AutoCaptionsStatus.Progress.RemainingSeconds)
	_, err = f.pool.Exec(t.Context(), "DELETE FROM river_job WHERE kind = 'library_auto_captions'")
	require.NoError(t, err)
	require.NoError(t, indexer.WriteCaptions(ref, &filelib.CaptionsResult{
		FileID: fileID, Model: "ggml-model.bin", GeneratedAt: time.Now(),
		Cues: []*filelib.CaptionCue{{Start: 2 * time.Second, End: 3500 * time.Millisecond, Text: "こんにちは"}},
	}))
	require.Empty(t, f.query(t, libraryFileQuery, variables, &made))
	require.Len(t, made.LibraryFile.AutoCaptions, 1)
	assert.InDelta(t, 2, made.LibraryFile.AutoCaptions[0].StartSeconds, 1e-9)
	assert.InDelta(t, 3.5, made.LibraryFile.AutoCaptions[0].EndSeconds, 1e-9)
	assert.Equal(t, "こんにちは", made.LibraryFile.AutoCaptions[0].Text)
	assert.Equal(t, "GENERATED", made.LibraryFile.AutoCaptionsStatus.State)
	assert.Equal(t, 1, made.LibraryFile.AutoCaptionsStatus.Count)
	require.NotNil(t, file.LibraryFile.Broadcast)
	assert.Equal(t, new(0x7FE0), file.LibraryFile.Broadcast.NetworkID)
	assert.Equal(t, 0x0400, file.LibraryFile.Broadcast.ServiceID)
	assert.Equal(t, "こたつテスト１", file.LibraryFile.Broadcast.ServiceName)
	assert.Nil(t, file.LibraryFile.Broadcast.Service)
	require.NotNil(t, file.LibraryFile.Broadcast.Program)
	assert.Equal(t, "テスト番組", file.LibraryFile.Broadcast.Program.Name)
	require.NotNil(t, file.LibraryFile.Broadcast.Program.EndAt)
	require.NotNil(t, file.LibraryFile.Quality)
	assert.Equal(t, int64(0), file.LibraryFile.Quality.Drops)

	var saved struct {
		SaveLibraryWatchPosition struct {
			WatchPositionMs *int64 `json:"watchPositionMs"`
		} `json:"saveLibraryWatchPosition"`
	}
	require.Empty(t, f.query(t, saveLibraryPosition, map[string]any{"id": file.LibraryFile.ID, varPositionMs: 4500}, &saved))
	require.NotNil(t, saved.SaveLibraryWatchPosition.WatchPositionMs)
	assert.Equal(t, int64(4500), *saved.SaveLibraryWatchPosition.WatchPositionMs)
	// 見ている間にファイルを書き換えたら、前のファイルの ID での保存は、書き換えた後のファイルの位置にしない。
	later := info.ModTime().Add(time.Minute)
	require.NoError(t, os.Chtimes(filepath.Join(libraryDir, filepath.FromSlash(episodePath)), later, later))
	var stale struct {
		SaveLibraryWatchPosition struct {
			ID              string `json:"id"`
			WatchPositionMs *int64 `json:"watchPositionMs"`
		} `json:"saveLibraryWatchPosition"`
	}
	require.Empty(t, f.query(t, saveLibraryPosition, map[string]any{"id": file.LibraryFile.ID, varPositionMs: 9000}, &stale))
	assert.NotEqual(t, file.LibraryFile.ID, stale.SaveLibraryWatchPosition.ID)
	assert.Nil(t, stale.SaveLibraryWatchPosition.WatchPositionMs)
	// 書き換えた後のファイルに、前のファイルの ID で字幕の生成は頼めない。
	assert.Equal(t, []string{codeConflict}, f.query(t, generateLibraryCaps, map[string]any{"id": file.LibraryFile.ID}, nil))
	// ほかのユーザーには、その再生位置を返さない。
	var other libraryFileResult
	require.Empty(t, f.as(t, "other", domain.RoleMember).query(t, libraryFileQuery, variables, &other))
	assert.Nil(t, other.LibraryFile.WatchPositionMs)

	tests := []struct {
		name      string
		query     string
		variables map[string]any
		wantCodes []string
	}{
		{name: "Blu-ray", query: libraryFileQuery, variables: map[string]any{varLibrary: animeLibrary, varPath: discM2TS}, wantCodes: []string{codeBadUserInput}},
		{name: "not playable", query: libraryFileQuery, variables: map[string]any{varLibrary: animeLibrary, varPath: "notes.txt"}, wantCodes: []string{codeNotFound}},
		{name: "outside", query: libraryFileQuery, variables: map[string]any{varLibrary: animeLibrary, varPath: "../ep1.ts"}, wantCodes: []string{codeBadUserInput}},
		{name: "directory", query: libraryFileQuery, variables: map[string]any{varLibrary: animeLibrary, varPath: showDir}, wantCodes: []string{codeNotFound}},
		{name: "invalid ID", query: saveLibraryPosition, variables: map[string]any{"id": graph.GlobalID("Recording", encoded), varPositionMs: 1}, wantCodes: []string{codeBadUserInput}},
		{name: "negative position", query: saveLibraryPosition, variables: map[string]any{"id": file.LibraryFile.ID, varPositionMs: -1}, wantCodes: []string{codeBadUserInput}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.wantCodes, f.query(t, tt.query, tt.variables, nil))
		})
	}
}

// fakeImages は、ライブラリのファイルの画像や CM の区間のジョブを入れる代わりに、入れたジョブの種類を記録する。
type fakeImages struct {
	mu   sync.Mutex
	args []river.JobArgs
}

func (f *fakeImages) Insert(_ context.Context, args river.JobArgs, _ *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.args = append(f.args, args)

	return &rivertype.JobInsertResult{Job: nil, UniqueSkippedAsDuplicate: false}, nil
}

func (f *fakeImages) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	kinds := make([]string, 0, len(f.args))
	for _, args := range f.args {
		kinds = append(kinds, args.Kind())
	}

	return kinds
}

// TestContinueWatchingLibraryFiles は、続きから見るに、途中まで見たライブラリのファイルを録画と混ぜて、最後に見た新しい順に返すことを確認する (#2297)。
// 録画と同じく、少しだけ見たものと見終えたものは外し、長さが分からないものは外さない。開けないファイル (今はないライブラリのもの、
// ライブラリとパスを持つ前に保存したもの) も返さない。一覧から外すと、自分の再生位置だけを消す。
func TestContinueWatchingLibraryFiles(t *testing.T) {
	t.Parallel()

	const (
		continueQuery = `{ continueWatching { __typename ... on Recording { name } ... on ContinueWatchingLibraryFile { id fileId library path name watchPositionMs durationMs thumbnailUrl } } }`
		clearLibrary  = `mutation($fileId: String!) { clearLibraryWatchPosition(fileId: $fileId) }`
		halfHourMs    = 30 * 60_000
		libraryItem   = "ContinueWatchingLibraryFile"
		varFileID     = "fileId"
	)
	type item struct {
		Typename        string `json:"__typename"`
		ID              string `json:"id"`
		FileID          string `json:"fileId"`
		Library         string `json:"library"`
		Path            string `json:"path"`
		Name            string `json:"name"`
		WatchPositionMs int64  `json:"watchPositionMs"`
		DurationMs      *int64 `json:"durationMs"`
		ThumbnailURL    string `json:"thumbnailUrl"`
	}
	list := func(t *testing.T, f *fixture) []item {
		t.Helper()

		var got struct {
			ContinueWatching []item `json:"continueWatching"`
		}
		require.Empty(t, f.query(t, continueQuery, nil, &got))

		return got.ContinueWatching
	}

	f, _ := newLibraryFixture(t)
	f.syncEPG(t)

	// プレイヤーが保存すると、開き直すためのライブラリ、パス、名前と、長さを一緒に保存する。
	var file libraryFileResult
	variables := map[string]any{varLibrary: animeLibrary, varPath: episodePath}
	require.Eventually(t, func() bool {
		require.Empty(t, f.query(t, libraryFileQuery, variables, &file))

		return file.LibraryFile.Index.Complete
	}, 10*time.Second, 20*time.Millisecond)
	require.Empty(t, f.query(t, saveLibraryPosition, map[string]any{"id": file.LibraryFile.ID, varPositionMs: 1000}, nil))
	var savedLibrary, savedPath, savedName string
	var savedDuration *int64
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT library, path, name, duration_ms FROM library_watch_progress WHERE file_id = $1`,
		file.LibraryFile.FileID).Scan(&savedLibrary, &savedPath, &savedName, &savedDuration))
	assert.Equal(t, []string{animeLibrary, episodePath, episodeName}, []string{savedLibrary, savedPath, savedName})
	require.NotNil(t, savedDuration)
	require.NotNil(t, file.LibraryFile.Index.DurationSeconds)
	assert.InDelta(t, *file.LibraryFile.Index.DurationSeconds*1000, float64(*savedDuration), 1)
	// テストの TS は短いので、少しだけ見たものとして外れる。
	assert.Empty(t, list(t, f))

	now := f.clock.Now()
	_, err := f.pool.Exec(t.Context(), `UPDATE library_watch_progress SET position_ms = 60000, duration_ms = $1, updated_at = $2`, halfHourMs, now.Add(-time.Minute))
	require.NoError(t, err)
	insert := func(fileID string, library *string, positionMs int64, durationMs *int64, ago time.Duration) {
		t.Helper()

		var name *string
		if library != nil {
			name = new(fileID[:4] + ".ts")
		}
		_, err := f.pool.Exec(t.Context(), `INSERT INTO library_watch_progress (user_id, file_id, position_ms, updated_at, library, path, name, duration_ms)
			VALUES ($1, $2, $3, $4, $5, $6, $6, $7)`, f.userID, fileID, positionMs, now.Add(-ago), library, name, durationMs)
		require.NoError(t, err)
	}
	insert("11111111111111111111111111111111", new(animeLibrary), 120_000, nil, 3*time.Minute)
	// 見終えたもの (長さの 90% 以上) と、今はないライブラリのものと、ライブラリとパスを持つ前に保存したものは返さない。
	insert("22222222222222222222222222222222", new(animeLibrary), 28*60_000, new(int64(halfHourMs)), 0)
	insert("33333333333333333333333333333333", new("removed"), 120_000, nil, 0)
	insert("44444444444444444444444444444444", nil, 120_000, nil, 0)
	// 録画は、2 つのファイルの間に見たものにする。
	recordingID := f.addRecording(t, t.TempDir(), "録画", "completed", time.Hour)
	_, raw, err := graph.ParseGlobalID(recordingID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO watch_progress (user_id, recording_id, position_ms, updated_at) VALUES ($1, $2, 60000, $3)`,
		f.userID, raw, now.Add(-2*time.Minute))
	require.NoError(t, err)

	got := list(t, f)
	require.Len(t, got, 3)
	assert.Equal(t, []string{libraryItem, "Recording", libraryItem},
		[]string{got[0].Typename, got[1].Typename, got[2].Typename})
	encoded := filelib.Ref{Library: animeLibrary, Path: episodePath}.Encode()
	assert.Equal(t, item{
		Typename: libraryItem, ID: graph.GlobalID(libraryItem, file.LibraryFile.FileID), FileID: file.LibraryFile.FileID,
		Library: animeLibrary, Path: episodePath, Name: episodeName, WatchPositionMs: 60_000, DurationMs: new(int64(halfHourMs)),
		ThumbnailURL: "/internal/media/library/" + encoded + "/thumbnail.jpg?v=" + file.LibraryFile.FileID,
	}, got[0])
	assert.Equal(t, "録画", got[1].Name)
	assert.Equal(t, "11111111111111111111111111111111", got[2].FileID)
	assert.Nil(t, got[2].DurationMs, "長さが分からないものは外さない")
	// first 件までにする。
	var first struct {
		ContinueWatching []item `json:"continueWatching"`
	}
	require.Empty(t, f.query(t, `{ continueWatching(first: 2) { __typename } }`, nil, &first))
	assert.Len(t, first.ContinueWatching, 2)

	// ほかのユーザーには返さず、ほかのユーザーが外しても、自分の再生位置は消えない。
	other := f.as(t, "other", domain.RoleViewer)
	assert.Empty(t, list(t, other))
	require.Empty(t, other.query(t, clearLibrary, map[string]any{varFileID: file.LibraryFile.FileID}, nil))
	assert.Len(t, list(t, f), 3)
	// 外すと、一覧から外れる。ファイルを開かないので、ファイルがなくても外せる。
	require.Empty(t, f.query(t, clearLibrary, map[string]any{varFileID: file.LibraryFile.FileID}, nil))
	require.Empty(t, f.query(t, clearLibrary, map[string]any{varFileID: "11111111111111111111111111111111"}, nil))
	got = list(t, f)
	require.Len(t, got, 1)
	assert.Equal(t, "Recording", got[0].Typename)
	assert.Equal(t, []string{codeBadUserInput}, f.query(t, clearLibrary, map[string]any{varFileID: "../etc"}, nil))
}

// TestLibraryFileGuideAvailable は、放送当時の番組表を出せるかを、Kotatsu のサービスと、録った範囲に重なる番組の有無で決めることを確認する (#2933)。
func TestLibraryFileGuideAvailable(t *testing.T) {
	t.Parallel()

	// serviceID は、テストの TS のサービス (ネットワーク 0x7FE0、サービス ID 0x0400) の Kotatsu のサービスの ID。
	const serviceID = 0x7FE0*100_000 + 0x0400
	const guideQuery = `query($library: String!, $path: String!) { libraryFile(library: $library, path: $path) {
		index { complete } broadcast { recordedFrom recordedUntil service { name } guideAvailable } } }`
	type result struct {
		LibraryFile struct {
			Index     struct{ Complete bool } `json:"index"`
			Broadcast *struct {
				RecordedFrom   *time.Time             `json:"recordedFrom"`
				RecordedUntil  *time.Time             `json:"recordedUntil"`
				Service        *struct{ Name string } `json:"service"`
				GuideAvailable bool                   `json:"guideAvailable"`
			} `json:"broadcast"`
		} `json:"libraryFile"`
	}

	tests := []struct {
		name string
		// service は、Kotatsu にテストの TS のサービスを置くかどうか。
		service bool
		// program は、録った範囲に重なる番組を置くかどうか。archived なら、過去の番組 (program_archives) に置く。
		program  bool
		archived bool
		// offset は、置く番組の始まりを、録った範囲の始まりからずらす時間。
		offset time.Duration
		// collapsed は、録り終わりを録り始めと同じにするかどうか。短いファイルでは、TOT を 1 度しか読めずにこうなる。
		collapsed bool
		want      bool
	}{
		{name: "service not received", service: false, want: false},
		{name: "no programs", service: true, want: false},
		{name: "program in the guide", service: true, program: true, want: true},
		{name: "program in the archive", service: true, program: true, archived: true, want: true},
		{name: "single TOT at the start of a program", service: true, program: true, collapsed: true, want: true},
		{name: "program outside the recorded range", service: true, program: true, archived: true, offset: 24 * time.Hour, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f, parts := newLibraryFixture(t)
			variables := map[string]any{varLibrary: animeLibrary, varPath: episodePath}
			var got result
			require.Eventually(t, func() bool {
				require.Empty(t, f.query(t, guideQuery, variables, &got))

				return got.LibraryFile.Index.Complete
			}, 10*time.Second, 20*time.Millisecond)
			require.NotNil(t, got.LibraryFile.Broadcast)
			from, until := got.LibraryFile.Broadcast.RecordedFrom, got.LibraryFile.Broadcast.RecordedUntil
			require.NotNil(t, from)
			require.NotNil(t, until)
			if tt.collapsed {
				collapseRecordedRange(t, parts.dataDir)
				until = from
			}

			if tt.service {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO channel_types (type, display_name, sort_order, enabled)
					VALUES ('GR', '地上波', 0, true) ON CONFLICT DO NOTHING`)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel,
					created_at, updated_at) VALUES ($1, $2, $3, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', now(), now())`, serviceID, 0x7FE0, 0x0400)
				require.NoError(t, err)
			}
			if tt.program {
				start := from.Add(tt.offset)
				// 過去の番組は、アーカイブへ移した日時 (archived_at) も持つ。programs にはないカラムなので、programs に入れてから移す。
				_, err := f.pool.Exec(t.Context(), `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
					name, description, name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at)
					VALUES ($1, 1, 0, $2, $3, false, true, 'テスト番組', '', 'テスト番組', '', '{}', '[]', '[]', now(), now())`,
					serviceID, start, start.Add(until.Sub(*from)+time.Minute))
				require.NoError(t, err)
				if tt.archived {
					_, err = f.pool.Exec(t.Context(), `WITH moved AS (DELETE FROM programs WHERE service_id = $1 RETURNING *)
						INSERT INTO program_archives SELECT (jsonb_populate_record(NULL::program_archives,
						  to_jsonb(moved) || jsonb_build_object('archived_at', now()))).* FROM moved`, serviceID)
					require.NoError(t, err)
				}
			}

			require.Empty(t, f.query(t, guideQuery, variables, &got))
			assert.Equal(t, tt.service, got.LibraryFile.Broadcast.Service != nil)
			assert.Equal(t, tt.want, got.LibraryFile.Broadcast.GuideAvailable)
		})
	}
}

// collapseRecordedRange は、データディレクトリ dataDir のインデックスの記録 (source.json) の録り終わりを、録り始めと同じにする。
func collapseRecordedRange(t *testing.T, dataDir string) {
	t.Helper()

	root, err := os.OpenRoot(dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	found := 0
	require.NoError(t, fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Name() != "source.json" {
			return err
		}
		data, err := root.ReadFile(path)
		require.NoError(t, err)
		// 大きさと更新日時を float64 にして丸めると、別のファイルの記録とみなされるので、数のまま読む。
		var record map[string]any
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		require.NoError(t, decoder.Decode(&record))
		broadcast, ok := record["broadcast"].(map[string]any)
		require.True(t, ok)
		broadcast["recordedUntil"] = broadcast["recordedFrom"]
		data, err = json.Marshal(record)
		require.NoError(t, err)
		found++

		return root.WriteFile(path, data, 0o600)
	}))
	require.Equal(t, 1, found)
}

// TestLibraryFileCapture は、ライブラリのファイルで撮ったキャプチャが、撮ったファイルが今も同じときだけ current を返すことを確認する (#2931)。
func TestLibraryFileCapture(t *testing.T) {
	t.Parallel()

	f, parts := newLibraryFixture(t)
	info, err := os.Stat(filepath.Join(parts.dir, filepath.FromSlash(episodePath)))
	require.NoError(t, err)
	ref := filelib.Ref{Library: animeLibrary, Path: episodePath}
	fileID := filelib.FileID(ref, info.Size(), info.ModTime())
	captureOf := func(id, library, path, file string) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), `INSERT INTO captures (id, user_id, position_ms, service_name, service_name_normalized,
			program_name_normalized, broadcast_at, taken_at, size, created_at, library_name, library_path, library_file_id)
			VALUES ($1, $2, 90000, 'こたつテスト1', 'こたつテスト1', '', $6, $6, 1, $6, $3, $4, $5)`, id, f.userID, library, path, file, time.Now())
		require.NoError(t, err)
	}
	captureOf("0192f000-0000-7000-8000-000000000001", animeLibrary, episodePath, fileID)
	captureOf("0192f000-0000-7000-8000-000000000002", animeLibrary, episodePath, "changed-file")
	captureOf("0192f000-0000-7000-8000-000000000003", animeLibrary, "show/missing.ts", fileID)

	const query = `{ captures(first: 10) { edges { node { id position libraryFile { library path current } } } } }`
	var got struct {
		Captures struct {
			Edges []struct {
				Node struct {
					ID          string   `json:"id"`
					Position    *float64 `json:"position"`
					LibraryFile *struct {
						Library string `json:"library"`
						Path    string `json:"path"`
						Current bool   `json:"current"`
					} `json:"libraryFile"`
				} `json:"node"`
			} `json:"edges"`
		} `json:"captures"`
	}
	require.Empty(t, f.query(t, query, nil, &got))
	current := map[string]bool{}
	for _, edge := range got.Captures.Edges {
		require.NotNil(t, edge.Node.LibraryFile)
		require.NotNil(t, edge.Node.Position)
		assert.InDelta(t, 90, *edge.Node.Position, 1e-9)
		assert.Equal(t, animeLibrary, edge.Node.LibraryFile.Library)
		current[edge.Node.ID] = edge.Node.LibraryFile.Current
	}
	assert.Equal(t, map[string]bool{
		graph.CaptureID(uuid.MustParse("0192f000-0000-7000-8000-000000000001")): true,
		// 撮った後にファイルを書き換えたか、消したものは、撮った場面へは移れない。
		graph.CaptureID(uuid.MustParse("0192f000-0000-7000-8000-000000000002")): false,
		graph.CaptureID(uuid.MustParse("0192f000-0000-7000-8000-000000000003")): false,
	}, current)
}
