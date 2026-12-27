package graph

import (
	"context"
	"errors"

	"github.com/SlashNephy/kotatsu/internal/usecase/backup"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// onlyAdminsBackup は、管理者でないときの誤りの文。
const onlyAdminsBackup = "only administrators can manage backups"

// backupStatus は、定期のバックアップの設定と、最後のバックアップの結果を返す (#1926)。管理者だけが使える。
func (r *Resolver) backupStatus(ctx context.Context) (*model.BackupStatus, error) {
	if _, _, err := r.administratorActor(ctx, onlyAdminsBackup); err != nil {
		return nil, err
	}

	return r.loadBackupStatus(ctx)
}

func (r *Resolver) loadBackupStatus(ctx context.Context) (*model.BackupStatus, error) {
	settings, err := backup.LoadSettings(ctx, r.db)
	if err != nil {
		return nil, err
	}
	status := &model.BackupStatus{
		Settings: &model.BackupSettings{
			Recipients: settings.Recipients, IntervalHours: settings.IntervalHours, Generations: settings.Generations, UpdatedAt: settings.UpdatedAt,
		},
		LatestRun: nil,
	}
	run, err := backup.LatestRun(ctx, r.db)
	if errors.Is(err, backup.ErrNoRuns) {
		return status, nil
	}
	if err != nil {
		return nil, err
	}
	status.LatestRun = &model.BackupRun{
		Manual: run.Manual, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, FileName: run.FileName, Size: run.SizeBytes, Error: run.Error,
	}

	return status, nil
}

// updateBackupSettings は、定期のバックアップの設定を変え、監査ログに残す (#1926)。省いた項目は変えない。
func (r *Resolver) updateBackupSettings(ctx context.Context, input model.BackupSettingsInput) (*model.BackupStatus, error) {
	_, actor, err := r.administratorActor(ctx, onlyAdminsBackup)
	if err != nil {
		return nil, err
	}
	update := &backup.SettingsUpdate{Recipients: input.Recipients, IntervalHours: input.IntervalHours, Generations: input.Generations}

	return r.changedBackupStatus(ctx, backup.UpdateSettings(ctx, r.db, r.recorder, actor, r.clock.Now(), update))
}

// addBackupRecipient は、暗号化する公開鍵に recipient を足す。
func (r *Resolver) addBackupRecipient(ctx context.Context, recipient string) (*model.BackupStatus, error) {
	_, actor, err := r.administratorActor(ctx, onlyAdminsBackup)
	if err != nil {
		return nil, err
	}

	return r.changedBackupStatus(ctx, backup.AddRecipient(ctx, r.db, r.recorder, actor, r.clock.Now(), recipient))
}

// removeBackupRecipient は、暗号化する公開鍵から recipient を消す。
func (r *Resolver) removeBackupRecipient(ctx context.Context, recipient string) (*model.BackupStatus, error) {
	_, actor, err := r.administratorActor(ctx, onlyAdminsBackup)
	if err != nil {
		return nil, err
	}

	return r.changedBackupStatus(ctx, backup.RemoveRecipient(ctx, r.db, r.recorder, actor, r.clock.Now(), recipient))
}

// changedBackupStatus は、設定を変えた結果 err から、変えた後の設定か、呼び出し元に返すエラーを作る。
func (r *Resolver) changedBackupStatus(ctx context.Context, err error) (*model.BackupStatus, error) {
	if errors.Is(err, backup.ErrInvalidSettings) {
		return nil, NewError(CodeBadUserInput, err.Error())
	}
	if err != nil {
		return nil, err
	}

	return r.loadBackupStatus(ctx)
}

// runBackup は、今すぐバックアップを作成するジョブを入れ、監査ログに残す (#1926)。
func (r *Resolver) runBackup(ctx context.Context) (*model.BackupStatus, error) {
	_, actor, err := r.administratorActor(ctx, onlyAdminsBackup)
	if err != nil {
		return nil, err
	}
	if r.jobs == nil {
		return nil, errJobsUnavailable
	}
	err = backup.RequestManual(ctx, r.db, r.jobs, r.recorder, actor)
	switch {
	case errors.Is(err, backup.ErrNoPublicKey):
		return nil, NewError(CodeBadUserInput, err.Error())
	case errors.Is(err, backup.ErrAlreadyRequested):
		return nil, NewError(CodeConflict, err.Error())
	case err != nil:
		return nil, err
	}

	return r.loadBackupStatus(ctx)
}
