package graph

import (
	"context"
	"errors"
	"log/slog"

	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// libraryArtifacts は、データディレクトリの、ライブラリのファイルの生成ファイルの量を返す。
func (r *Resolver) libraryArtifacts(ctx context.Context) (*model.LibraryArtifacts, error) {
	if err := administer(ctx); err != nil {
		return nil, err
	}
	usage, err := r.librarySource.Indexer().Artifacts()
	if errors.Is(err, filelib.ErrNoDataDir) {
		return nil, NewError(CodeConflict, "the data directory is not configured")
	}
	if err != nil {
		return nil, err
	}

	return &model.LibraryArtifacts{Size: usage.Size, Files: usage.Files}, nil
}

// clearLibraryArtifacts は、データディレクトリの、ライブラリのファイルの生成ファイルを丸ごと消す (設計書 5.8、#1896)。
// 同じデータディレクトリをマウントした tenban が消す。nekonote のジョブにしないのは、この tenban が作っている途中のインデックスを、
// 取りやめてから消すためである。まだ動いていないライブラリのジョブの行も消す。
// 家族の中で完結する管理の操作なので、再認証は求めない (設計書 9.5)。
func (r *Resolver) clearLibraryArtifacts(ctx context.Context) (*model.LibraryArtifacts, error) {
	_, actor, err := r.administratorActor(ctx, "only administrators can clear the library artifacts")
	if err != nil {
		return nil, err
	}
	indexer := r.librarySource.Indexer()
	usage, err := indexer.ClearArtifactsWithAudit(ctx, r.db, r.recorder, actor)
	switch {
	case errors.Is(err, filelib.ErrNoDataDir):
		return nil, NewError(CodeConflict, "the data directory is not configured")
	case errors.Is(err, filelib.ErrClearing):
		return nil, NewError(CodeConflict, "the library artifacts are being cleared")
	case err != nil:
		return nil, err
	}
	// 保存先は移したので、使われない。消しきれなければ、次に片付けるときに消す。
	if err := indexer.PurgeDetached(); err != nil {
		r.logger.WarnContext(ctx, "failed to remove the detached library artifacts", slog.Any("error", err))
	}

	return &model.LibraryArtifacts{Size: usage.Size, Files: usage.Files}, nil
}
