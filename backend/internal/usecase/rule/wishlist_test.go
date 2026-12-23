package rule_test

import (
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/watch"
)

// enableWishlistWatch は、アニメの連携を有効にし、ユーザー userID の見たいリストに、TID 6776 の作品 (Annict の作品 10) を入れる。
// eventId 4 (12:30〜) を第 3 話、eventId 5 (13:00〜) を第 4 話に結びつけ、eventId 6 (13:30〜) を第 4 話の再放送にする。
func (f *watchFixture) enableWishlistWatch(t *testing.T, userID uuid.UUID, progress *int32) {
	t.Helper()
	f.setLinking(t, userID, true)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id) VALUES ('arm', 6776, 0, 10, NULL, NULL)`)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO anime_record_connections (user_id, destination, access_token_encrypted, account_name, connected_at)
		VALUES ($1, 'annict', '\x00', 'user', now())`, userID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO anime_wishlist_entries (user_id, destination, work_id, status, title, progress, fetched_at)
		VALUES ($1, 'annict', 10, 'watching', '作品', $2, now())`, userID, progress)
	require.NoError(t, err)
	for _, link := range []struct {
		eventID int64
		episode float64
		rerun   bool
	}{{4, 3, false}, {5, 4, false}, {6, 4, true}} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at)
			SELECT service_id, start_at, event_id, now() FROM programs WHERE service_id = $1 AND event_id = $2`, serviceID(), link.eventID)
		require.NoError(t, err)
		_, err = f.pool.Exec(t.Context(), `INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end,
			is_first, is_last, is_rerun)
			SELECT service_id, start_at, 0, 'syobocal', 6776, $3, $3, false AS is_first, false AS is_last, $4 FROM programs WHERE service_id = $1 AND event_id = $2`,
			serviceID(), link.eventID, link.episode, link.rerun)
		require.NoError(t, err)
	}
}

// setLinking は、管理者がアニメの連携を有効か無効にする。
func (f *watchFixture) setLinking(t *testing.T, actor uuid.UUID, enabled bool) {
	t.Helper()
	_, err := settings.NewStore(f.clock, audit.NewRecorder(f.clock)).Update(t.Context(), f.pool, audit.User(actor), &settings.Changes{
		Recording: nil, ArchiveRetentionDays: nil, NotificationRetentionDays: nil, Rule: nil, MCPEnabled: nil, DataBroadcastIPEnabled: nil,
		AnimeLinkingEnabled: new(enabled), DRCSReplacements: nil,
	})
	require.NoError(t, err)
}

// setNotifyWishlist は、ユーザー userID の、見たいリストの作品の放送を通知する設定を変える。
func (f *watchFixture) setNotifyWishlist(t *testing.T, userID uuid.UUID, notify bool) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_record_settings (user_id, notify_wishlist, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (user_id) DO UPDATE SET notify_wishlist = EXCLUDED.notify_wishlist`, userID, notify)
	require.NoError(t, err)
}

// wishlistReserved は、ユーザー userID の、見たいリストの通知が付けた視聴予約の eventId を返す。
func (f *watchFixture) wishlistReserved(t *testing.T, userID uuid.UUID) []int64 {
	t.Helper()
	rows, err := f.pool.Query(t.Context(), `SELECT event_id FROM watch_reservations WHERE user_id = $1 AND from_wishlist ORDER BY event_id`, userID)
	require.NoError(t, err)
	defer rows.Close()
	result := []int64{}
	for rows.Next() {
		var eventID int64
		require.NoError(t, rows.Scan(&eventID))
		result = append(result, eventID)
	}
	require.NoError(t, rows.Err())

	return result
}

// TestEngineWishlistWatch は、見たいリストの作品の放送を通知するユーザーに、見終えたエピソードより後のエピソードごとに最も早い本放送の視聴予約を付け、
// 当たらなくなったら外すことを確認する (#1234)。照合は 12:10 に行う。
func TestEngineWishlistWatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		progress *int32
		// change は、1 回目の照合の後、2 回目の照合の前に行う。nil なら 1 回だけ照合する。
		change      func(t *testing.T, f *watchFixture)
		want        []int64
		wantCreated int
		wantDeleted int
	}{
		{name: "見終えていないエピソードの本放送に付け、再放送には付けない", progress: new(int32(2)), want: []int64{4, 5}, wantCreated: 2},
		{name: "見終えたエピソードには付けない", progress: new(int32(3)), want: []int64{5}, wantCreated: 1},
		{
			name: "通知をやめたら外す", progress: nil,
			change: func(t *testing.T, f *watchFixture) {
				t.Helper()
				f.setNotifyWishlist(t, f.alice, false)
			},
			want: []int64{}, wantDeleted: 2,
		},
		{
			name: "見たいリストから外れたら外す", progress: nil,
			change: func(t *testing.T, f *watchFixture) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), `DELETE FROM anime_wishlist_entries WHERE user_id = $1`, f.alice)
				require.NoError(t, err)
			},
			want: []int64{}, wantDeleted: 2,
		},
		{
			name: "手で外した放送には付け直さない", progress: nil,
			change: func(t *testing.T, f *watchFixture) {
				t.Helper()
				require.NoError(t, watch.Cancel(t.Context(), f.pool, f.clock, f.alice, f.programKey(4)))
			},
			want: []int64{5},
		},
		{
			name: "管理者が連携を無効にしたら外す", progress: nil,
			change: func(t *testing.T, f *watchFixture) {
				t.Helper()
				f.setLinking(t, f.alice, false)
			},
			want: []int64{}, wantDeleted: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newWatchFixture(t)
			f.enableWishlistWatch(t, f.alice, tt.progress)
			f.setNotifyWishlist(t, f.alice, true)
			result := f.run(t)
			if tt.change != nil {
				tt.change(t, f)
				result = f.run(t)
			}
			assert.Equal(t, tt.want, f.wishlistReserved(t, f.alice))
			if tt.change == nil {
				assert.Equal(t, tt.wantCreated, result.WishlistCreated)
			}
			assert.Equal(t, tt.wantDeleted, result.WishlistDeleted)
			assert.Empty(t, f.wishlistReserved(t, f.bob), "other users are not notified")
		})
	}
}

// TestEngineWishlistWatchManual は、見たいリストの通知が付けた視聴予約に手で付け直したら、手で付けたものにし、
// 通知をやめても消さないことを確認する (#1234)。
func TestEngineWishlistWatchManual(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	f.enableWishlistWatch(t, f.alice, nil)
	f.setNotifyWishlist(t, f.alice, true)
	f.run(t)
	require.Equal(t, []int64{4, 5}, f.wishlistReserved(t, f.alice))

	require.NoError(t, watch.Reserve(t.Context(), f.pool, f.clock, f.alice, f.programKey(4)))
	f.setNotifyWishlist(t, f.alice, false)
	result := f.run(t)
	assert.Equal(t, 1, result.WishlistDeleted)
	assert.Empty(t, f.wishlistReserved(t, f.alice))
	assert.Equal(t, map[int64]bool{4: false}, f.watchReserved(t, f.alice), "the reservation added again by hand is kept")
}

// TestEngineWishlistWatchLaterBroadcast は、同じエピソードを後でも放送するとき、最も早い放送が始まった後の照合でも、
// 後の放送に視聴予約を付けないことを確認する (#2385)。12:10 に照合し、12:25 に通知を送り、12:31 にまた照合する。
// eventId 6 (13:30〜) を、第 4 話の再放送から第 3 話の後の放送に変える。
func TestEngineWishlistWatchLaterBroadcast(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// setup は、1 回目の照合の前に行う。
		setup func(t *testing.T, f *watchFixture)
		// change は、通知の後、2 回目の照合の前に行う。
		change func(t *testing.T, f *watchFixture)
		want   []int64
	}{
		{name: "最も早い放送が始まった後も、後の放送に付けない", want: []int64{5}},
		{
			name: "最も早い放送を過去の番組へ移した後も、後の放送に付けない",
			change: func(t *testing.T, f *watchFixture) {
				t.Helper()
				f.archiveProgram(t, 4)
			},
			want: []int64{5},
		},
		{
			name: "前の放送が再放送なら、後の本放送に付ける",
			setup: func(t *testing.T, f *watchFixture) {
				t.Helper()
				f.linkEpisode(t, 4, 3, true)
			},
			want: []int64{5, 6},
		},
		{
			name: "前の放送の終了時刻が決まっていなければ、後の放送に付ける",
			setup: func(t *testing.T, f *watchFixture) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), `UPDATE programs SET end_undecided = true WHERE service_id = $1 AND event_id = 4`, serviceID())
				require.NoError(t, err)
			},
			want: []int64{5, 6},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newWatchFixture(t)
			f.enableWishlistWatch(t, f.alice, nil)
			f.linkEpisode(t, 6, 3, false)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			f.setNotifyWishlist(t, f.alice, true)
			f.run(t)

			f.clock.Set(time.Date(2026, 10, 10, 12, 25, 0, 0, time.UTC))
			_, _, err := watch.NewNotifier(f.pool, f.clock, func(int64) string { return "" }).Notify(t.Context())
			require.NoError(t, err)
			f.clock.Set(time.Date(2026, 10, 10, 12, 31, 0, 0, time.UTC))
			if tt.change != nil {
				tt.change(t, f)
			}
			f.run(t)

			assert.Equal(t, tt.want, f.wishlistReserved(t, f.alice))
		})
	}
}

// TestEngineWishlistWatchUndecidedEnd は、視聴予約を付けた後に終了時刻が未定になっても、視聴予約を消さず、同じエピソードの後の放送にも
// 付けないことを確認する。通知を送った後と、放送が始まった後も、同じエピソードを二度通知しないよう、後の放送に付けない。
// eventId 6 (13:30〜) を、第 4 話の再放送から第 3 話の後の放送に変える。
func TestEngineWishlistWatchUndecidedEnd(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	f.enableWishlistWatch(t, f.alice, nil)
	f.linkEpisode(t, 6, 3, false)
	f.setNotifyWishlist(t, f.alice, true)
	f.run(t)
	require.Equal(t, []int64{4, 5}, f.wishlistReserved(t, f.alice))

	_, err := f.pool.Exec(t.Context(), `UPDATE programs SET end_undecided = true WHERE service_id = $1 AND event_id = 4`, serviceID())
	require.NoError(t, err)
	result := f.run(t)
	assert.Zero(t, result.WishlistDeleted)
	assert.Equal(t, []int64{4, 5}, f.wishlistReserved(t, f.alice), "the reservation is kept")

	f.clock.Set(time.Date(2026, 10, 10, 12, 25, 0, 0, time.UTC))
	_, _, err = watch.NewNotifier(f.pool, f.clock, func(int64) string { return "" }).Notify(t.Context())
	require.NoError(t, err)
	f.run(t)
	assert.Equal(t, []int64{5}, f.wishlistReserved(t, f.alice), "after the notification")

	f.clock.Set(time.Date(2026, 10, 10, 12, 31, 0, 0, time.UTC))
	f.run(t)
	assert.Equal(t, []int64{5}, f.wishlistReserved(t, f.alice), "after the broadcast started")
}

// linkEpisode は、eventId の番組に結びついたエピソードを、第 episode 話 (rerun なら再放送) に変える。
func (f *watchFixture) linkEpisode(t *testing.T, eventID int64, episode float64, rerun bool) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(), `UPDATE program_anime_episodes e SET count_start = $3, count_end = $3, is_rerun = $4
		FROM programs p WHERE p.service_id = $1 AND p.event_id = $2 AND e.service_id = p.service_id AND e.start_at = p.start_at`,
		serviceID(), eventID, episode, rerun)
	require.NoError(t, err)
}

// archiveProgram は、eventId の番組を、放送が終わったものとして過去の番組 (program_archives) へ移す。
func (f *watchFixture) archiveProgram(t *testing.T, eventID int64) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(), `WITH moved AS (DELETE FROM programs WHERE service_id = $1 AND event_id = $2 RETURNING *)
		INSERT INTO program_archives (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended, genres, related_items, audios, created_at, updated_at, archived_at)
		SELECT service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended, genres, related_items, audios, created_at, updated_at, now()
		FROM moved`, serviceID(), eventID)
	require.NoError(t, err)
}
