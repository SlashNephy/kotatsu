package clock_test

import (
	"crypto/sha256"
	"sync/atomic"
	"testing"
	"time"
)

// TestFlaky は、CI が不安定なテストを見つけることを確認するための、マージしないテスト。
// 裏の処理が終わるのを、固定の時間で待つ。
func TestFlaky(t *testing.T) {
	t.Parallel()

	var done atomic.Bool
	go func() {
		sum := sha256.Sum256(nil)
		for range 200000 {
			sum = sha256.Sum256(sum[:])
		}
		done.Store(true)
	}()
	time.Sleep(100 * time.Millisecond)
	if !done.Load() {
		t.Fatal("the result has not arrived")
	}
}
