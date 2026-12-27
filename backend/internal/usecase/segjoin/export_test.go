package segjoin

import (
	"context"
	"io"
)

// ReaderWithContext は、readerWithContext をテストから呼べるようにする。
func ReaderWithContext(ctx context.Context, r io.Reader) io.Reader {
	return readerWithContext(ctx, r)
}

// SyncWithContext は、syncWithContext をテストから呼べるようにする。
func SyncWithContext(ctx context.Context, sync func() error) error {
	return syncWithContext(ctx, sync)
}
