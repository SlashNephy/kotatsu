package animerecord_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
)

// TestRetryAfter は、Retry-After の秒と日時を今からの長さにし、読めない値と過去の日時を 0 にすることを確認する。
func TestRetryAfter(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		value string
		want  time.Duration
	}{
		{name: "秒", value: "120", want: 2 * time.Minute},
		{name: "前後の空白を除く", value: " 120 ", want: 2 * time.Minute},
		{name: "日時", value: now.Add(5 * time.Minute).Format(http.TimeFormat), want: 5 * time.Minute},
		{name: "過去の日時", value: now.Add(-time.Minute).Format(http.TimeFormat), want: 0},
		{name: "負の秒", value: "-1", want: 0},
		{name: "空", value: "", want: 0},
		{name: "読めない値", value: "soon", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, animerecord.RetryAfter(tt.value, now))
		})
	}
}

// TestSeasonName は、秋を表す Annict の AUTUMN と AniList の FALL を同じ時期にし、知らない名前を空にすることを確認する。
func TestSeasonName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		season *string
		want   string
	}{
		{name: "Annict の秋", season: new("AUTUMN"), want: animerecord.SeasonAutumn},
		{name: "AniList の秋", season: new("FALL"), want: animerecord.SeasonAutumn},
		{name: "知らない名前", season: new("winter"), want: ""},
		{name: "時期がない", season: nil, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, animerecord.SeasonName(tt.season))
		})
	}
}

// TestFollowingDue は、フォローしている人の視聴状況を問い合わせる時期を、間隔の境目で確認する。
func TestFollowingDue(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { return new(now.Add(-d)) }
	failed := new("the GraphQL endpoint returned 429")
	tests := []struct {
		name                 string
		checkedAt, fetchedAt *time.Time
		reason               *string
		retryAt              *time.Time
		want                 bool
	}{
		{name: "まだ問い合わせていない", want: true},
		{name: "取り込めてから間隔がたった", checkedAt: ago(animerecord.FollowingRefreshInterval), fetchedAt: ago(animerecord.FollowingRefreshInterval), want: true},
		{name: "取り込めてから間隔がたっていない", checkedAt: ago(0), fetchedAt: ago(animerecord.FollowingRefreshInterval - time.Second), want: false},
		{name: "問い合わせたが、一度も取り込めていない", checkedAt: ago(0), want: true},
		{name: "失敗し、問い合わせ直す日時になった", checkedAt: ago(0), reason: failed, retryAt: ago(0), want: true},
		{
			name: "失敗し、問い合わせ直す日時の前なら、前に取り込めたのが古くても待つ", checkedAt: ago(time.Hour), fetchedAt: ago(30 * 24 * time.Hour),
			reason: failed, retryAt: ago(-time.Second), want: false,
		},
		{name: "失敗し、日時の指定がなく、間隔がたった", checkedAt: ago(animerecord.WishlistRetryInterval), reason: failed, want: true},
		{name: "失敗し、日時の指定がなく、間隔がたっていない", checkedAt: ago(animerecord.WishlistRetryInterval - time.Second), reason: failed, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, animerecord.FollowingDue(tt.checkedAt, tt.fetchedAt, tt.reason, tt.retryAt, now))
		})
	}
}

// TestWishlistStale は、画面を開いたときに見たいリストを取り込み直すかどうかを、間隔の境目で確認する。
func TestWishlistStale(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { return new(now.Add(-d)) }
	failed := new("the GraphQL endpoint returned 500")
	tests := []struct {
		name string
		row  *sqlc.AnimeRecordConnection
		want bool
	}{
		{name: "まだ問い合わせていない", row: new(sqlc.AnimeRecordConnection), want: true},
		{name: "間隔がたった", row: &sqlc.AnimeRecordConnection{WishlistCheckedAt: ago(animerecord.WishlistOpenInterval)}, want: true},
		{name: "間隔がたっていない", row: &sqlc.AnimeRecordConnection{WishlistCheckedAt: ago(animerecord.WishlistOpenInterval - time.Second)}, want: false},
		{
			name: "失敗し、問い合わせ直す日時の前なら、間隔がたっていても待つ",
			row:  &sqlc.AnimeRecordConnection{WishlistCheckedAt: ago(24 * time.Hour), WishlistError: failed, WishlistRetryAt: ago(-time.Second)}, want: false,
		},
		{name: "失敗し、問い合わせ直す日時になった", row: &sqlc.AnimeRecordConnection{WishlistCheckedAt: ago(0), WishlistError: failed, WishlistRetryAt: ago(0)}, want: true},
		{name: "失敗し、日時の指定がなく、間隔がたった", row: &sqlc.AnimeRecordConnection{WishlistCheckedAt: ago(animerecord.WishlistRetryInterval), WishlistError: failed}, want: true},
		{name: "失敗し、日時の指定がなく、間隔がたっていない", row: &sqlc.AnimeRecordConnection{WishlistCheckedAt: ago(animerecord.WishlistRetryInterval - time.Second), WishlistError: failed}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, animerecord.WishlistStale(tt.row, now))
		})
	}
}

// TestAniListCursor は、フォローしている人の視聴中の作品を取得する cursor が、読んで書き直すと元に戻り、形の違うものを拒むことを確認する。
func TestAniListCursor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cursor  string
		wantErr bool
	}{
		{name: "人の 1 ページ目", cursor: "users:12:1:"},
		{name: "人の続きのページ", cursor: "users:12:2:34,56"},
		{name: "視聴中のページ", cursor: "list:12:3:34"},
		{name: "空", cursor: "", wantErr: true},
		{name: "区切りが足りない", cursor: "users:12:1", wantErr: true},
		{name: "知らないフェーズ", cursor: "unknown:12:1:", wantErr: true},
		{name: "自分の ID が数でない", cursor: "users:x:1:", wantErr: true},
		{name: "ページの番号が数でない", cursor: "users:12:x:", wantErr: true},
		{name: "ページの番号が 0", cursor: "users:12:0:", wantErr: true},
		{name: "人の ID が数でない", cursor: "users:12:1:34,x", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := animerecord.ReformatAniListCursor(tt.cursor)
			if tt.wantErr {
				require.Error(t, err)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.cursor, got)
		})
	}
}

// TestAniListViewing は、AniList のリストの項目のうち、分からない値を持たないまま視聴状況にすることを確認する。
func TestAniListViewing(t *testing.T) {
	t.Parallel()

	const name = "mikan"
	viewing := func(modify func(v *animerecord.FollowingViewing)) *animerecord.FollowingViewing {
		v := &animerecord.FollowingViewing{Destination: animerecord.DestinationAniList, Username: name, Name: name, Status: animerecord.FollowingWatching}
		modify(v)

		return v
	}
	tests := []struct {
		name string
		raw  string
		want *animerecord.FollowingViewing
	}{
		{
			name: "すべての値がある",
			raw: `{"status": "CURRENT", "progress": 3, "score": 8.5, "notes": " おもしろい ", "media": {"episodes": 12},
				"user": {"name": "mikan", "avatar": {"large": " https://anilist.example/a.png "}}}`,
			want: viewing(func(v *animerecord.FollowingViewing) {
				v.Progress, v.EpisodesCount, v.Score = new(int32(3)), new(int32(12)), new(8.5)
				v.Notes, v.AvatarURL = "おもしろい", "https://anilist.example/a.png"
			}),
		},
		{
			name: "0 話、0 点、0 話の作品は、分からないとみなす",
			raw:  `{"status": "CURRENT", "progress": 0, "score": 0, "media": {"episodes": 0}, "user": {"name": "mikan", "avatar": null}}`,
			want: viewing(func(*animerecord.FollowingViewing) {}),
		},
		{name: "知らない状態", raw: `{"status": "UNKNOWN", "user": {"name": "mikan"}}`, want: nil},
		{name: "ユーザーがいない", raw: `{"status": "CURRENT", "user": null}`, want: nil},
		{name: "項目がない", raw: `null`, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := animerecord.AniListViewing(tt.raw)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestEpisodeNumbers は、一挙放送のすべてのエピソードを 1 話ずつに分け、誤った範囲では上限で止めることを確認する (設計書 3.8、#3392)。
func TestEpisodeNumbers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		start, end *float64
		wantLen    int
		wantLast   *float64
	}{
		{name: "no episode number", start: nil, end: nil, wantLen: 1, wantLast: nil},
		{name: "single episode", start: new(5.0), end: nil, wantLen: 1, wantLast: new(5.0)},
		{name: "two episodes", start: new(1.0), end: new(2.0), wantLen: 2, wantLast: new(2.0)},
		{name: "marathon of 53 episodes", start: new(1.0), end: new(53.0), wantLen: 53, wantLast: new(53.0)},
		{name: "at the limit", start: new(101.0), end: new(200.0), wantLen: 100, wantLast: new(200.0)},
		{name: "over the limit", start: new(1.0), end: new(101.0), wantLen: 100, wantLast: new(100.0)},
		{name: "end before start", start: new(8.0), end: new(1.0), wantLen: 1, wantLast: new(8.0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			numbers := animerecord.EpisodeNumbers(&anime.Episode{CountStart: tt.start, CountEnd: tt.end})
			require.Len(t, numbers, tt.wantLen)
			assert.Equal(t, tt.start, numbers[0])
			assert.Equal(t, tt.wantLast, numbers[len(numbers)-1])
		})
	}
}
