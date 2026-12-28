package dramarecord_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/dramarecord"
)

// TestRefreshTokens は、Simkl にトークンの更新を問い合わせている間、連携の行をロックしないことと (#2320)、
// 2 つのプロセスが同時に更新しようとしても、Simkl に更新を問い合わせるのは 1 回だけであることを確認する。
// 引き受けた期限の切れた更新は引き受け直し、更新の最中に連携し直されたら、連携し直したトークンを上書きしない。
func TestRefreshTokens(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// advance は、連携してから取り込むまでに進める時間。
		advance time.Duration
		// expire なら、Kotatsu の知る期限によらず、Simkl でアクセストークンを切らす。
		expire bool
		// concurrent なら、更新の問い合わせの最中に、別のプロセスでも取り込む。
		concurrent bool
		// staleClaim なら、止まったプロセスが引き受けたまま期限の切れた更新を、連携に残しておく。
		staleClaim bool
		// reconnect なら、更新の問い合わせの最中に連携し直す。
		reconnect bool
	}{
		{name: "a token close to its expiry", advance: 6*24*time.Hour + time.Hour},
		{name: "a rejected token", expire: true},
		{name: "a token close to its expiry in two processes", advance: 6*24*time.Hour + time.Hour, concurrent: true},
		{name: "a rejected token in two processes", expire: true, concurrent: true},
		{name: "a claim left by a stopped process expires", advance: 6*24*time.Hour + time.Hour, staleClaim: true},
		{name: "connecting again during a refresh", advance: 6*24*time.Hour + time.Hour, reconnect: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.connect(t, f.alice)
			f.clock.Advance(tt.advance)
			if tt.expire {
				f.simkl.ExpireAccessTokens()
			}
			if tt.staleClaim {
				f.exec(t, `UPDATE drama_record_connections SET token_refresh_claimed_until = $1 WHERE user_id = $2`,
					f.clock.Now().Add(-time.Second), f.alice.UserID)
			}
			other := f.newService(t)
			// 更新の問い合わせは Simkl のハンドラーのゴルーチンで受けるので、結果はチャネルで受け取る。
			locked := make(chan error, 1)
			otherDone := make(chan error, 1)
			// reconnected は、連携し直したときの、暗号化した更新のトークン。
			var reconnected []byte
			var once sync.Once
			f.simkl.Lock()
			f.simkl.OnRefresh = func() {
				once.Do(func() {
					locked <- f.lockConnectionNoWait(t, f.alice)
					if tt.reconnect {
						// f.service は更新の問い合わせの最中で、次の問い合わせを待たせるので、別のプロセスで連携し直す。
						f.connectWith(t, other, f.alice)
						reconnected = f.refreshTokenEncrypted(t, f.alice)
					}
					if !tt.concurrent {
						return
					}
					go func() {
						otherDone <- other.ImportWatchlist(t.Context(), f.pool, f.alice.UserID, dramarecord.DestinationSimkl)
					}()
					// 別のプロセスが更新を待ち始めるまで待つ。
					time.Sleep(time.Second)
				})
			}
			f.simkl.Unlock()

			require.NoError(t, f.service.ImportWatchlist(t.Context(), f.pool, f.alice.UserID, dramarecord.DestinationSimkl))
			if tt.concurrent {
				require.NoError(t, <-otherDone)
			}

			require.NoError(t, <-locked, "the connection is not locked while asking Simkl to refresh the token")
			f.simkl.Lock()
			refreshes := f.simkl.Refreshes
			f.simkl.Unlock()
			assert.Equal(t, 1, refreshes)
			var failure *string
			var claimedUntil *time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(),
				`SELECT watchlist_error, token_refresh_claimed_until FROM drama_record_connections WHERE user_id = $1`, f.alice.UserID).
				Scan(&failure, &claimedUntil))
			assert.Nil(t, failure)
			assert.Nil(t, claimedUntil, "the claim is released")
			if tt.reconnect {
				assert.Equal(t, reconnected, f.refreshTokenEncrypted(t, f.alice), "the tokens of the new connection are not overwritten")
			}
		})
	}
}
