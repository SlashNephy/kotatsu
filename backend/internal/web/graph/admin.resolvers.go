package graph

import (
	"context"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// AddTunerServerDowntime is the resolver for the addTunerServerDowntime field.
func (r *mutationResolver) AddTunerServerDowntime(ctx context.Context, startAt time.Time, endAt time.Time) (*model.TunerServerDowntime, error) {
	return r.addTunerServerDowntime(ctx, startAt, endAt)
}

// RemoveTunerServerDowntime is the resolver for the removeTunerServerDowntime field.
func (r *mutationResolver) RemoveTunerServerDowntime(ctx context.Context, id string) (string, error) {
	return r.removeTunerServerDowntime(ctx, id)
}

// ResetRecordingFailureCounts is the resolver for the resetRecordingFailureCounts field.
func (r *mutationResolver) ResetRecordingFailureCounts(ctx context.Context, reasons []domain.RecordingFailureReason) ([]*model.RecordingFailureCount, error) {
	return r.resetRecordingFailureCounts(ctx, reasons)
}

// TunerServerDowntimes is the resolver for the tunerServerDowntimes field.
func (r *queryResolver) TunerServerDowntimes(ctx context.Context) ([]*model.TunerServerDowntime, error) {
	return r.tunerServerDowntimes(ctx)
}

// AuditEvents is the resolver for the auditEvents field.
func (r *queryResolver) AuditEvents(ctx context.Context, first int, after *string, filter *model.AuditEventFilter) (*model.AuditEventConnection, error) {
	return r.listAuditEvents(ctx, first, after, filter)
}

// SystemStatus is the resolver for the systemStatus field.
func (r *queryResolver) SystemStatus(ctx context.Context) (*model.SystemStatus, error) {
	return r.systemStatus(ctx)
}

// TunerServerHealth is the resolver for the tunerServerHealth field.
func (r *queryResolver) TunerServerHealth(ctx context.Context) (*model.TunerServerHealth, error) {
	return r.tunerServerHealth(ctx)
}

// StoragePoolNames is the resolver for the storagePoolNames field.
func (r *queryResolver) StoragePoolNames(ctx context.Context) ([]string, error) {
	return r.storagePoolNames(ctx)
}
