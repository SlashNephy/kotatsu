package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// UpdateBackupSettings is the resolver for the updateBackupSettings field.
func (r *mutationResolver) UpdateBackupSettings(ctx context.Context, input model.BackupSettingsInput) (*model.BackupStatus, error) {
	return r.updateBackupSettings(ctx, input)
}

// AddBackupRecipient is the resolver for the addBackupRecipient field.
func (r *mutationResolver) AddBackupRecipient(ctx context.Context, recipient string) (*model.BackupStatus, error) {
	return r.addBackupRecipient(ctx, recipient)
}

// RemoveBackupRecipient is the resolver for the removeBackupRecipient field.
func (r *mutationResolver) RemoveBackupRecipient(ctx context.Context, recipient string) (*model.BackupStatus, error) {
	return r.removeBackupRecipient(ctx, recipient)
}

// RunBackup is the resolver for the runBackup field.
func (r *mutationResolver) RunBackup(ctx context.Context) (*model.BackupStatus, error) {
	return r.runBackup(ctx)
}

// Backup is the resolver for the backup field.
func (r *queryResolver) Backup(ctx context.Context) (*model.BackupStatus, error) {
	return r.backupStatus(ctx)
}
