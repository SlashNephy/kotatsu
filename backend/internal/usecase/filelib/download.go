package filelib

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/logattr"
	"github.com/SlashNephy/kotatsu/internal/lib/workdir"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// downloadName は、作業ディレクトリに置く、ダウンロードした動画の名前。
const downloadName = "video.ts"

// downloadDirs は、ダウンロードした動画を置く作業ディレクトリの種類を返す。「.」で始まる名前は、DB にないファイルの走査 (設計書 5.6) が対象にしない。
// CM の区間のジョブは cmdetect.MaxTimeLimit で打ち切られるので、その 2 倍を過ぎたら、使われていないとみなす。
func downloadDirs() workdir.Kind {
	return workdir.Kind{Prefix: ".library-download-", AbandonedAfter: 2 * cmdetect.MaxTimeLimit}
}

// downloader は、クラウドストレージの動画を何度も読むジョブのために、データディレクトリの一時ファイルに 1 回だけダウンロードする (#3449)。
type downloader struct {
	dataDir string
	clock   clock.Clock
	logger  *slog.Logger
	// freeSpace は、path を含むファイルシステムの空き容量 (バイト) を返す。
	freeSpace func(path string) (uint64, error)
	// reserve は、一時ファイルを置いた後に残す空き容量 (バイト) を返す。
	reserve func(ctx context.Context) (uint64, error)
}

// newDownloader は downloader を返す。
func newDownloader(dataDir string, db sqlc.DBTX, clk clock.Clock, logger *slog.Logger) *downloader {
	return &downloader{
		dataDir: dataDir, clock: clk, logger: logger, freeSpace: kago.FreeSpace,
		reserve: func(ctx context.Context) (uint64, error) { return downloadReserve(ctx, db) },
	}
}

// downloadReserve は、保存先プールの空き容量の閾値と、キャプチャを残した後に残す空き容量のうち、最も大きいものを返す。
// データディレクトリはプールと同じファイルシステムにあることがあり、プールの空き容量が閾値を下回ると、古い録画を自動で消すためである。
func downloadReserve(ctx context.Context, db sqlc.DBTX) (uint64, error) {
	system, err := settings.Load(ctx, db)
	if err != nil {
		return 0, err
	}
	pools, err := sqlc.New(db).ListStoragePools(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to list the storage pools: %w", err)
	}
	reserve := max(system.CaptureMinFreeBytes, 0)
	for _, pool := range pools {
		reserve = max(reserve, pool.MinFreeBytes)
	}

	return uint64(reserve), nil
}

// open は、library の大きさ size のファイル p を開く関数と、使い終えたら呼ぶ後片付けの関数を返す。
// 一時ファイルに 1 回だけダウンロードし、開くたびにそれを読む。空き容量が足りないか分からないとき、または一時ファイルを書けないときは、
// 開くたびに library から読む。
func (d *downloader) open(ctx context.Context, library medialib.Library, p string, size int64) (func() (io.ReadSeekCloser, error), func(), error) {
	direct := func() (io.ReadSeekCloser, error) { return library.Open(ctx, p) }
	workdir.RemoveAbandoned(ctx, d.dataDir, downloadDirs(), d.clock, d.logger)
	fits, err := d.fits(ctx, size)
	if err != nil {
		return nil, nil, err
	}
	if !fits {
		return direct, func() {}, nil
	}
	dir, err := workdir.Make(ctx, d.dataDir, downloadDirs(), d.clock, d.logger)
	if err != nil {
		d.logger.WarnContext(ctx, "failed to store the library file temporarily; reading it from the library each time", logattr.Error(err))

		return direct, func() {}, nil
	}
	remove := func() {
		if err := os.RemoveAll(dir); err != nil {
			d.logger.WarnContext(ctx, "failed to remove the temporary library file", logattr.String("directory", dir), logattr.Error(err))
		}
	}
	name := filepath.Join(dir, downloadName)
	err = download(ctx, library, p, size, name)
	if storeErr, ok := errors.AsType[*storeError](err); ok {
		remove()
		d.logger.WarnContext(ctx, "failed to store the library file temporarily; reading it from the library each time", logattr.Error(storeErr))

		return direct, func() {}, nil
	}
	if err != nil {
		remove()

		return nil, nil, err
	}

	return func() (io.ReadSeekCloser, error) { return os.Open(name) }, remove, nil
}

// fits は、size バイトの一時ファイルを置いても、データディレクトリに reserve の空き容量が残るかを返す。空き容量が分からなければ false を返す。
func (d *downloader) fits(ctx context.Context, size int64) (bool, error) {
	reserve, err := d.reserve(ctx)
	if err != nil {
		return false, err
	}
	free, err := d.freeSpace(d.dataDir)
	if err != nil {
		d.logger.WarnContext(ctx, "failed to check the free space before storing the library file temporarily", logattr.Error(err))

		return false, nil
	}
	if free < reserve || free-reserve < uint64(max(size, 0)) {
		d.logger.InfoContext(ctx, "not enough free space to store the library file temporarily; reading it from the library each time",
			slog.Uint64("free", free), slog.Uint64("reserve", reserve), slog.Int64("size", size))

		return false, nil
	}

	return true, nil
}

// storeError は、一時ファイルに書けなかったことを表す。ライブラリから読めなかったことと見分ける。
type storeError struct {
	err error
}

var _ error = new(storeError)

func (e *storeError) Error() string {
	return "failed to write the temporary library file: " + e.err.Error()
}

func (e *storeError) Unwrap() error { return e.err }

// storeWriter は、書けなかったときのエラーを storeError にする。
type storeWriter struct {
	w io.Writer
}

var _ io.Writer = new(storeWriter)

func (w *storeWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		return n, &storeError{err: err}
	}

	return n, nil
}

// download は、library のファイル p を name に書く。一時ファイルに書けなければ storeError を返す。
func download(ctx context.Context, library medialib.Library, p string, size int64, name string) error {
	src, err := library.Open(ctx, p)
	if err != nil {
		return fmt.Errorf("failed to open the library file: %w", err)
	}
	defer src.Close()
	dst, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return &storeError{err: err}
	}
	n, err := io.Copy(&storeWriter{w: dst}, src)
	if closeErr := dst.Close(); err == nil && closeErr != nil {
		err = &storeError{err: closeErr}
	}
	if err != nil {
		return fmt.Errorf("failed to download the library file: %w", err)
	}
	if n != size {
		return fmt.Errorf("failed to download the library file: got %d bytes, want %d", n, size)
	}

	return nil
}
