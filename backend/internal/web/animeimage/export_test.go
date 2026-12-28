package animeimage

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

// NewHandlerWithClient は、画像を取ってくるクライアントを差し替えた Handler を返す。テストの TLS のサーバーは LAN の中にあるため。
func NewHandlerWithClient(pool *pgxpool.Pool, clk clock.Clock, logger *slog.Logger, client *http.Client) *Handler {
	return newHandler(pool, clk, logger, client)
}

// CacheKeys は、大きさの上限 maxBytes の cache に、大きさ sizes の画像を順にキャッシュさせ、キャッシュしている画像のキーを、キャッシュした順に返す。
func CacheKeys(maxBytes int, sizes []int) []string {
	c := newCache(maxBytes)
	for i, size := range sizes {
		c.put(string(rune('a'+i)), &image{data: make([]byte, size), contentType: "image/png"})
	}

	return append([]string{}, c.order...)
}
