package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/usecase/webpush"
)

// newResetWebPushCommand は kotatsu admin reset-web-push を作る。
// アプリの秘密キーを変えて復号できなくなった VAPID のキーと、全ユーザーの購読を消す。キーは、次に使うときに作り直す。
func newResetWebPushCommand(opts *Options, connect func(ctx context.Context) (*config.Config, *pgxpool.Pool, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "reset-web-push",
		Short: "Delete the Web Push keys that the current secret key cannot decrypt",
		Long: "Delete the Web Push (VAPID) keys and all subscriptions after auth.secret_key was changed or lost. " +
			"Kotatsu creates new keys when they are needed, and users have to enable Web Push again on each device. " +
			"Nothing is deleted if the current secret key can decrypt the keys.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)

			service, err := webpush.NewService(opts.Clock, cfg.Auth.SecretKey.Value())
			if err != nil {
				return err
			}
			deleted, err := service.Reset(cmd.Context(), pool)
			if errors.Is(err, webpush.ErrKeysReadable) {
				return errors.New("the current secret key can decrypt the Web Push keys; nothing was deleted")
			}
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "reset the Web Push keys and deleted %d subscriptions\n", deleted)

			return err
		},
	}
}
