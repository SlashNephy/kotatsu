package segjoin

import "context"

// SyncWithContext は、syncWithContext をテストから呼べるようにする。
func SyncWithContext(ctx context.Context, sync func() error) error {
	return syncWithContext(ctx, sync)
}
