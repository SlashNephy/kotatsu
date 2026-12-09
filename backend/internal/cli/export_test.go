package cli

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"filippo.io/age"

	"github.com/SlashNephy/kotatsu/internal/usecase/google"
	"github.com/SlashNephy/kotatsu/internal/usecase/logreport"
)

// RunAlongside は、テストから runAlongside を呼ぶために公開する。
func RunAlongside(ctx context.Context, logger *slog.Logger, main, side func(context.Context) error) error {
	return runAlongside(ctx, logger, main, side)
}

// AdvertiseAddress は、テストから advertiseAddress を呼ぶために公開する。
func AdvertiseAddress(listen, advertiseHost string) (string, error) {
	return advertiseAddress(listen, advertiseHost)
}

// SourceWithPassword は、テストから sourceWithPassword を呼ぶために公開する。
func SourceWithPassword(source string, env map[string]string) (string, error) {
	return sourceWithPassword(source, func(key string) (string, bool) {
		value, ok := env[key]

		return value, ok
	})
}

// ParseRecipients は、テストから parseRecipients を呼ぶために公開する。
func ParseRecipients(keys []string, file string) ([]age.Recipient, error) {
	return parseRecipients(keys, file)
}

// ErrSourcePassword は、テストから errSourcePassword と比較するために公開する。
var ErrSourcePassword = errSourcePassword

// Traceable は、テストから traceable を呼ぶために公開する。
func Traceable(r *http.Request) bool {
	return traceable(r)
}

// NewLogReport は、テストから newLogReport を呼ぶために公開する。DB に暗号化して持つ秘密を扱う部品は、deps から作る。
func NewLogReport(deps *Deps, googleService *google.Service) (*logreport.Service, error) {
	sealed, err := newSealedStores(deps, slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, err
	}

	return newLogReport(deps, sealed, googleService, time.UTC, nil), nil
}
