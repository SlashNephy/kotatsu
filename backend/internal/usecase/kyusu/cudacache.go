package kyusu

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/logattr"
)

const (
	// cudaCacheVariable は、NVIDIA のドライバが、GPU 向けにコンパイルしたコードのキャッシュを置くディレクトリの環境変数。
	cudaCacheVariable = "CUDA_CACHE_PATH"
	// cudaCacheName は、作業ディレクトリの下に作る、キャッシュのディレクトリの名前。
	cudaCacheName = "cuda-cache"
)

// CUDACacheEnv は、NVENC で使う FFmpeg に渡す環境変数を返す。nil なら、Kotatsu の環境変数をそのまま引き継がせる (#3434)。
// 録画の MP4 への変換 (transcode) も使う。
//
// scale_cuda は、最初に使うときに、ドライバが GPU 向けにコンパイルするので、数秒かかる。ドライバは結果をホームディレクトリに残すが、
// ルートファイルシステムが読み取り専用のコンテナでは書けず、FFmpeg を起動するたびに (再生中のシークでも) 待つことになる。
// そこで、作業ディレクトリの下に残させる。利用者が CUDA_CACHE_PATH を設定していれば、変えない。
func CUDACacheEnv(cfg *config.Kyusu, logger *slog.Logger) []string {
	return cudaCacheEnv(cfg, os.Geteuid(), logger)
}

func cudaCacheEnv(cfg *config.Kyusu, uid int, logger *slog.Logger) []string {
	if cfg.Encoder != config.EncoderNVENC || os.Getenv(cudaCacheVariable) != "" {
		return nil
	}
	dir, err := cudaCacheDir(cfg.WorkDir, uid)
	if err != nil {
		if logger != nil {
			logger.Warn("the CUDA cache directory is unavailable; FFmpeg may take several seconds longer to start",
				logattr.String("directory", dir), logattr.Error(err))
		}

		return nil
	}

	return append(os.Environ(), cudaCacheVariable+"="+dir)
}

// cudaCacheDir は、キャッシュのディレクトリを作り、そのパスを返す。既にあれば、前に残したキャッシュを使う。
// GPU で動かすコードを置くので、ほかのユーザーが差し替えられるディレクトリなら、エラーを返す。
func cudaCacheDir(workDir string, uid int) (string, error) {
	dirs := []string{}
	if workDir == "" {
		workDir = filepath.Join(os.TempDir(), defaultWorkDirName)
		dirs = append(dirs, workDir)
	} else if err := os.MkdirAll(workDir, 0o700); err != nil {
		return workDir, fmt.Errorf("failed to create the work directory: %w", err)
	}
	dir := filepath.Join(workDir, cudaCacheName)
	for _, d := range append(dirs, dir) {
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return d, fmt.Errorf("failed to create the CUDA cache directory: %w", err)
		}
		if err := checkPrivate(d, uid); err != nil {
			return d, err
		}
	}

	return dir, nil
}
