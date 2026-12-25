package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/netactivity"
	"github.com/SlashNephy/kotatsu/internal/lib/password"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// errPasswordRequired は、標準入力からパスワードを読めなかったことを表す。
var errPasswordRequired = errors.New("the password must be given on the standard input")

// hibpEnabledOf は、Have I Been Pwned に照会するかどうかを、全体の設定から読む関数を返す (#1869)。
// 管理者が画面で切り替えるので、パスワードを確認するたびに読む。
func hibpEnabledOf(db sqlc.DBTX) func(ctx context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		system, err := settings.Load(ctx, db)
		if err != nil {
			return false, err
		}

		return system.HIBPEnabled, nil
	}
}

// newPasswordPolicy は、設定に従って、パスワードの規定を作る。Have I Been Pwned に照会するかは、db の全体の設定から読む。
func newPasswordPolicy(opts *Options, cfg *config.Config, db sqlc.DBTX, recorder *netactivity.Recorder) (*password.Policy, error) {
	return password.NewPolicy(&password.PolicyOptions{
		HIBP: password.NewHIBP(cfg.Auth.HIBP.URL, recorder), HIBPEnabled: hibpEnabledOf(db),
		StrengthTimeout: opts.PasswordStrengthTimeout, Estimator: nil, Logger: opts.Logger,
	})
}

// newUserCommand は kotatsu user を作る。初回セットアップ (#31) の画面ができるまで、管理者がパスワードを設定するのにも使う。
func newUserCommand(opts *Options, connect func(ctx context.Context) (*config.Config, *pgxpool.Pool, error)) *cobra.Command {
	userCmd := &cobra.Command{
		Use:   "user",
		Short: "Manage local accounts",
		Args:  cobra.NoArgs,
	}
	userCmd.AddCommand(&cobra.Command{
		Use:   "set-password <username>",
		Short: "Set the password of a local account; the password is read from the standard input",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// コマンドライン引数に渡すと、シェルの履歴やプロセスの一覧に残るので、標準入力から読む。
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			secret := strings.TrimRight(line, "\r\n")
			if secret == "" {
				if err != nil {
					return fmt.Errorf("%w: %w", errPasswordRequired, err)
				}

				return errPasswordRequired
			}

			cfg, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)
			policy, err := newPasswordPolicy(opts, cfg, pool, nil)
			if err != nil {
				return err
			}
			userID, err := auth.UserIDByUsername(cmd.Context(), pool, args[0])
			if err != nil {
				return err
			}

			err = auth.NewPasswords(opts.Clock, audit.NewRecorder(opts.Clock), policy).Set(cmd.Context(), pool, audit.System("cli"), userID, secret, nil)
			if rejected, ok := errors.AsType[*password.RejectedError](err); ok {
				return fmt.Errorf("the password was rejected: %s", rejected.Reason)
			}
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "set the password of %s\n", args[0])

			return err
		},
	})

	userCmd.AddCommand(&cobra.Command{
		Use:   "link-oidc <username> <subject>",
		Short: "Link a local account to a user of the OIDC provider (auth.oidc.issuer) by the subject (sub claim)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)
			oidc := newOIDC(opts.Clock, opts.Logger, cfg, nil, nil)
			if err := oidc.Link(cmd.Context(), pool, audit.System("cli"), args[0], args[1]); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "linked %s to %s at %s\n", args[0], args[1], cfg.Auth.OIDC.Issuer)

			return err
		},
	})

	userCmd.AddCommand(&cobra.Command{
		Use:   "reset-totp <username>",
		Short: "Delete the TOTP and the recovery codes of a local account",
		Long: "Delete the TOTP and the recovery codes of a local account that cannot pass the second factor, " +
			"for example after the device was lost or auth.secret_key was changed. " +
			"The user sets up a new TOTP at the next login with the password, unless a passkey is registered.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)
			factors, err := auth.NewSecondFactors(opts.Clock, audit.NewRecorder(opts.Clock), cfg.Auth.SecretKey.Value())
			if err != nil {
				return err
			}
			userID, err := auth.UserIDByUsername(cmd.Context(), pool, args[0])
			if err != nil {
				return err
			}
			if err := factors.DeleteTOTP(cmd.Context(), pool, audit.System("cli"), userID); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "deleted the TOTP and the recovery codes of %s\n", args[0])

			return err
		},
	})

	return userCmd
}

// newOIDC は、設定から OIDC を作る。sessions は、ログインのセッションを作るときだけ要る。
func newOIDC(clk clock.Clock, logger *slog.Logger, cfg *config.Config, sessions *auth.Sessions, recorder *netactivity.Recorder) *auth.OIDC {
	c := cfg.Auth.OIDC

	return auth.NewOIDC(&auth.OIDCOptions{
		Settings: auth.OIDCSettings{
			Issuer: c.Issuer, ClientID: c.ClientID, ClientSecret: c.ClientSecret.Value(), RedirectURL: c.RedirectURL,
			Scopes: c.Scopes, DisplayName: c.DisplayName, UsernameClaim: c.UsernameClaim,
			AutoCreate: auth.OIDCAutoCreate{
				Enabled: c.AutoCreate.Enabled, GroupsClaim: c.AutoCreate.GroupsClaim,
				AdminGroups: c.AutoCreate.AdminGroups, MemberGroups: c.AutoCreate.MemberGroups, ViewerGroups: c.AutoCreate.ViewerGroups,
			},
		},
		Clock:      clk,
		Recorder:   audit.NewRecorder(clk),
		Logger:     logger.With(slog.String("component", "oidc")),
		Sessions:   sessions,
		HTTPClient: auth.NewOIDCHTTPClient(recorder),
	})
}

// newAdminCommand は kotatsu admin を作る。
func newAdminCommand(opts *Options, connect func(ctx context.Context) (*config.Config, *pgxpool.Pool, error)) *cobra.Command {
	adminCmd := &cobra.Command{
		Use:   "admin",
		Short: "Administer the Kotatsu instance",
		Args:  cobra.NoArgs,
	}
	adminCmd.AddCommand(&cobra.Command{
		Use:   "setup-token",
		Short: "Issue a token to create the first administrator at /setup",
		Long: "Issue a token to create the first administrator at /setup. " +
			"Use this when roles run in separate processes, for example with kubectl exec. " +
			"The token is valid until an administrator is created.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, pool, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			defer closePool(pool)

			token, err := auth.NewSetup(opts.Clock, audit.NewRecorder(opts.Clock), nil, opts.Logger).IssueToken(cmd.Context(), pool)
			if errors.Is(err, auth.ErrSetupDone) {
				return errors.New("an administrator already exists; the setup is done")
			}
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), token)

			return err
		},
	})

	adminCmd.AddCommand(newReanalyzeCommand(opts, connect))
	adminCmd.AddCommand(newRedetectCMCommand(opts, connect))
	adminCmd.AddCommand(newExtractARIBCaptionsCommand(opts, connect))
	adminCmd.AddCommand(newBackupCommand(opts, connect))
	adminCmd.AddCommand(newRestoreCommand(opts, connect))
	adminCmd.AddCommand(newResetWebPushCommand(opts, connect))

	return adminCmd
}

// logSetupToken は、管理者がいなければ、セットアップトークンを発行してログに出す (設計書 9.2)。
func logSetupToken(ctx context.Context, logger *slog.Logger, clk clock.Clock, pool *pgxpool.Pool) error {
	setup := auth.NewSetup(clk, audit.NewRecorder(clk), nil, logger)
	needed, err := setup.Needed(ctx, pool)
	if err != nil || !needed {
		return err
	}
	token, err := setup.IssueToken(ctx, pool)
	if errors.Is(err, auth.ErrSetupDone) {
		return nil
	}
	if err != nil {
		return err
	}
	logger.WarnContext(ctx, "no administrator exists yet; open /setup in a browser and enter this setup token to create one",
		slog.String("setup_token", token))

	return nil
}
