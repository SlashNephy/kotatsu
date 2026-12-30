package filelib

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
)

// countingLibrary は、種類を kind とし、開いた回数を数えるライブラリ。
type countingLibrary struct {
	medialib.Library

	kind  medialib.Kind
	opens atomic.Int32
	// readErr は、読んだときに返すエラー。nil なら、もとのライブラリから読む。
	readErr error
}

var _ medialib.Library = new(countingLibrary)

func (l *countingLibrary) Kind() medialib.Kind { return l.kind }

func (l *countingLibrary) Open(ctx context.Context, p string) (medialib.File, error) {
	l.opens.Add(1)
	file, err := l.Library.Open(ctx, p)
	if err != nil || l.readErr == nil {
		return file, err
	}

	return &brokenFile{File: file, err: l.readErr}, nil
}

// brokenFile は、読むと err を返すファイル。
type brokenFile struct {
	medialib.File

	err error
}

func (f *brokenFile) Read([]byte) (int, error) { return 0, f.err }

// singleLibrary は、library だけを返す LibraryProvider。
type singleLibrary struct {
	library medialib.Library
}

var _ medialib.LibraryProvider = new(singleLibrary)

func (p *singleLibrary) Libraries(context.Context) ([]medialib.Library, error) {
	return []medialib.Library{p.library}, nil
}

func (p *singleLibrary) Lookup(name string) (medialib.Library, bool) {
	return p.library, name == p.library.Name()
}

// rereadingDetector は、局ロゴの見分け方と同じく、動画を 3 回読み通す。
type rereadingDetector struct {
	name string
	err  error
	// sizes は、読むたびの大きさ。stored は、読んでいる間にあった作業ディレクトリの数。
	sizes   []int64
	stored  int
	dataDir string
}

var _ cmdetect.Detector = new(rereadingDetector)

func (d *rereadingDetector) Name() string { return d.name }

func (*rereadingDetector) Version() int32 { return 1 }

func (d *rereadingDetector) Detect(_ context.Context, input *cmdetect.Input) ([]cmdetect.Section, error) {
	dirs, err := filepath.Glob(filepath.Join(d.dataDir, downloadDirs().Prefix+"*"))
	if err != nil {
		return nil, err
	}
	d.stored = len(dirs)
	for range 3 {
		file, err := input.Open()
		if err != nil {
			return nil, err
		}
		n, err := io.Copy(io.Discard, file)
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		d.sizes = append(d.sizes, n)
	}

	return []cmdetect.Section{}, d.err
}

// TestCMWorkerDownloads は、動画を何度も読む局ロゴの見分け方で、Google Drive の動画を一時ファイルに 1 回だけダウンロードし、
// 見分け終えたら消すことを確認する (#3449)。空き容量が足りないか分からなければ、読むたびにダウンロードする。
func TestCMWorkerDownloads(t *testing.T) {
	t.Parallel()

	const reserve = 1000
	failed := errors.New("failed")
	enough := func(size uint64) (uint64, error) { return reserve + size, nil }
	tests := []struct {
		name     string
		kind     medialib.Kind
		detector string
		// free は、動画の大きさから空き容量を返す。
		free      func(size uint64) (uint64, error)
		detectErr error
		readErr   error
		wantOpens int32
		// wantStored は、見分けている間の作業ディレクトリの数。wantReads は、見分け方が動画を読み通した回数。
		wantStored int
		wantReads  int
		wantErr    error
	}{
		{name: "Google Drive の動画は 1 回だけダウンロードする", kind: medialib.KindGoogleDrive, detector: cmdetect.LogoDetectorName, free: enough, wantOpens: 1, wantStored: 1, wantReads: 3},
		{name: "見分けに失敗しても消す", kind: medialib.KindGoogleDrive, detector: cmdetect.LogoDetectorName, free: enough, detectErr: failed, wantOpens: 1, wantStored: 1, wantReads: 3, wantErr: failed},
		{name: "ダウンロードに失敗したら、書きかけを消してやり直させる", kind: medialib.KindGoogleDrive, detector: cmdetect.LogoDetectorName, free: enough, readErr: failed, wantOpens: 1, wantStored: 0, wantReads: 0, wantErr: failed},
		{
			name: "残す空き容量に 1 バイト足りなければ、読むたびにダウンロードする", kind: medialib.KindGoogleDrive, detector: cmdetect.LogoDetectorName,
			free: func(size uint64) (uint64, error) { return reserve + size - 1, nil }, wantOpens: 3, wantStored: 0, wantReads: 3,
		},
		{
			name: "空き容量が既に残す量を下回っていれば、読むたびにダウンロードする", kind: medialib.KindGoogleDrive, detector: cmdetect.LogoDetectorName,
			free: func(uint64) (uint64, error) { return reserve - 1, nil }, wantOpens: 3, wantStored: 0, wantReads: 3,
		},
		{
			name: "空き容量が分からなければ、読むたびにダウンロードする", kind: medialib.KindGoogleDrive, detector: cmdetect.LogoDetectorName,
			free: func(uint64) (uint64, error) { return 0, errors.ErrUnsupported }, wantOpens: 3, wantStored: 0, wantReads: 3,
		},
		{name: "マウントしたフォルダの動画は、そのまま読む", kind: medialib.KindFolder, detector: cmdetect.LogoDetectorName, free: enough, wantOpens: 3, wantStored: 0, wantReads: 3},
		{name: "動画を 1 回しか読まない見分け方では、保存しない", kind: medialib.KindGoogleDrive, detector: cmdetect.FFmpegDetectorName, free: enough, wantOpens: 3, wantStored: 0, wantReads: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newImagesFixture(t)
			file := f.open(t)
			local, ok := f.worker.libraries.Get(internalLibrary)
			require.True(t, ok)
			library := &countingLibrary{Library: local, kind: tt.kind, readErr: tt.readErr}
			libraries := medialib.NewSet(map[string]string{}, []string{}, map[string]string{}).WithProvider(&singleLibrary{library: library})
			dataDir := f.reader.Indexer().dataDir
			detector := &rereadingDetector{name: tt.detector, err: tt.detectErr, dataDir: dataDir}
			clk := clocktest.NewFake(time.Now())
			worker := newCMWorker(libraries, f.reader.Indexer(), clk, slog.New(slog.DiscardHandler), new(fakeProgress).saver,
				func(context.Context) (cmdetect.Detector, error) { return detector, nil }, &downloader{
					dataDir: dataDir, clock: clk, logger: slog.New(slog.DiscardHandler),
					freeSpace: func(string) (uint64, error) { return tt.free(uint64(max(file.Entry.Size, 0))) },
					reserve:   func(context.Context) (uint64, error) { return reserve, nil },
				})

			err := worker.Work(t.Context(), &river.Job[CMArgs]{JobRow: testJobRow(), Args: CMArgs{Library: internalLibrary, Path: internalShowTS, FileID: file.ID()}})

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantOpens, library.opens.Load())
			assert.Equal(t, tt.wantStored, detector.stored)
			require.Len(t, detector.sizes, tt.wantReads)
			for _, size := range detector.sizes {
				assert.Equal(t, file.Entry.Size, size)
			}
			left, err := filepath.Glob(filepath.Join(dataDir, downloadDirs().Prefix+"*"))
			require.NoError(t, err)
			assert.Empty(t, left)
		})
	}
}

// TestDownloaderFallsBack は、一時ファイルに書けなければ、ジョブを失敗にせず、ライブラリから読むことを確認する (#3449)。
func TestDownloaderFallsBack(t *testing.T) {
	t.Parallel()

	f := newImagesFixture(t)
	library, ok := f.worker.libraries.Get(internalLibrary)
	require.True(t, ok)
	size := f.open(t).Entry.Size
	d := &downloader{
		dataDir: filepath.Join(t.TempDir(), "missing"), clock: clocktest.NewFake(time.Now()), logger: slog.New(slog.DiscardHandler),
		freeSpace: func(string) (uint64, error) { return uint64(max(size, 0)), nil },
		reserve:   func(context.Context) (uint64, error) { return 0, nil },
	}

	open, remove, err := d.open(t.Context(), library, internalShowTS, size)
	require.NoError(t, err)
	defer remove()
	file, err := open()
	require.NoError(t, err)
	defer file.Close()
	n, err := io.Copy(io.Discard, file)
	require.NoError(t, err)
	assert.Equal(t, size, n)
}

// TestDownloadStoreError は、一時ファイルに書けなかったことを、ライブラリから読めなかったことと見分けることを確認する (#3449)。
func TestDownloadStoreError(t *testing.T) {
	t.Parallel()

	f := newImagesFixture(t)
	library, ok := f.worker.libraries.Get(internalLibrary)
	require.True(t, ok)
	size := f.open(t).Entry.Size
	exists := filepath.Join(t.TempDir(), downloadName)
	require.NoError(t, os.WriteFile(exists, []byte{}, 0o600))

	_, isStore := errors.AsType[*storeError](download(t.Context(), library, internalShowTS, size, exists))
	assert.True(t, isStore)
	err := download(t.Context(), library, "missing.ts", size, filepath.Join(t.TempDir(), downloadName))
	require.ErrorIs(t, err, medialib.ErrNotFound)
	_, isStore = errors.AsType[*storeError](err)
	assert.False(t, isStore)
	require.Error(t, download(t.Context(), library, internalShowTS, size+1, filepath.Join(t.TempDir(), downloadName)), "途中までしか読めなければ、エラーにする")
}

// TestDownloaderRemovesAbandoned は、プロセスが落ちて残った一時ファイルを、次に保存するときに消し、
// ほかの nekonote が読んでいるかもしれないものは消さないことを確認する (#3449)。
func TestDownloaderRemovesAbandoned(t *testing.T) {
	t.Parallel()

	f := newImagesFixture(t)
	library, ok := f.worker.libraries.Get(internalLibrary)
	require.True(t, ok)
	size := f.open(t).Entry.Size
	clk := clocktest.NewFake(time.Now())
	d := &downloader{
		dataDir: t.TempDir(), clock: clk, logger: slog.New(slog.DiscardHandler),
		freeSpace: func(string) (uint64, error) { return uint64(max(size, 0)), nil },
		reserve:   func(context.Context) (uint64, error) { return 0, nil },
	}
	store := func() {
		_, _, err := d.open(t.Context(), library, internalShowTS, size)
		require.NoError(t, err)
	}
	count := func() int {
		dirs, err := filepath.Glob(filepath.Join(d.dataDir, downloadDirs().Prefix+"*"))
		require.NoError(t, err)

		return len(dirs)
	}

	// 後片付けの関数を呼ばず、残ったままにする。
	store()
	clk.Advance(cmdetect.MaxTimeLimit)
	store()
	assert.Equal(t, 2, count(), "ジョブの時間の上限までは、読んでいるかもしれないので残す")
	clk.Advance(cmdetect.MaxTimeLimit + time.Minute)
	store()
	assert.Equal(t, 1, count(), "使われていないものを消し、今のものだけを残す")
}

// TestDownloadReserve は、一時ファイルを置いた後に残す空き容量を、保存先プールの閾値と、キャプチャを残した後に残す空き容量のうち、
// 最も大きいものにすることを確認する (#3449)。
func TestDownloadReserve(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	reserve := func() uint64 {
		got, err := downloadReserve(t.Context(), pool)
		require.NoError(t, err)

		return got
	}

	assert.Equal(t, uint64(1_000_000_000), reserve(), "プールの閾値がなければ、キャプチャの既定値を残す")
	_, err = pool.Exec(t.Context(), `INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at)
		VALUES ('large', 1, 50000000000, now()), ('small', 2, 20000000000, now())`)
	require.NoError(t, err)
	assert.Equal(t, uint64(50_000_000_000), reserve())
}

// TestDownloaderReclaimsAbandoned は、残った一時ファイルのせいで空き容量が足りないときも、先にそれを消してから空き容量を確認し、
// 一時ファイルに保存することを確認する (#3449)。
func TestDownloaderReclaimsAbandoned(t *testing.T) {
	t.Parallel()

	f := newImagesFixture(t)
	library, ok := f.worker.libraries.Get(internalLibrary)
	require.True(t, ok)
	size := f.open(t).Entry.Size
	clk := clocktest.NewFake(time.Now())
	dataDir := t.TempDir()
	dirs := func() []string {
		found, err := filepath.Glob(filepath.Join(dataDir, downloadDirs().Prefix+"*"))
		require.NoError(t, err)

		return found
	}
	d := &downloader{
		dataDir: dataDir, clock: clk, logger: slog.New(slog.DiscardHandler),
		// 一時ファイルを 1 つだけ置ける。
		freeSpace: func(string) (uint64, error) {
			if len(dirs()) > 0 {
				return 0, nil
			}

			return uint64(max(size, 0)), nil
		},
		reserve: func(context.Context) (uint64, error) { return 0, nil },
	}
	// 後片付けの関数を呼ばず、残ったままにする。
	_, _, err := d.open(t.Context(), library, internalShowTS, size)
	require.NoError(t, err)
	abandoned := dirs()
	require.Len(t, abandoned, 1)

	clk.Advance(2*cmdetect.MaxTimeLimit + time.Minute)
	_, remove, err := d.open(t.Context(), library, internalShowTS, size)
	require.NoError(t, err)
	defer remove()

	stored := dirs()
	require.Len(t, stored, 1)
	assert.NotEqual(t, abandoned, stored)
}
