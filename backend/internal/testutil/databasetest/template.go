package databasetest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/db"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
)

const (
	// templatePrefix は、テンプレートのデータベースの名前の先頭。テストごとのデータベース (kotatsu_test_) と区別する。
	templatePrefix = "kotatsu_template_"
	// templateLockID は、テンプレートを作るときに取る advisory lock の ID。パッケージごとのプロセスが同時に作らないようにする。
	templateLockID = 2997
	// templateTimeout は、テンプレートができるまで待つ時間の上限。ほかのプロセスが作り終えるのを待つ時間も含む。
	templateTimeout = 2 * time.Minute
	// undefinedDatabase は、複製の元のデータベースがないときの、PostgreSQL のエラーコード (invalid_catalog_name)。
	undefinedDatabase = "3D000"
)

// NewMigrated は、Kotatsu と River のマイグレーションをすべて適用したデータベースを作り、その接続先を返す。
// データベースはテストの終了時に消す。
//
// マイグレーションは、テンプレートのデータベースに 1 回だけ適用し、テストごとに複製する (#2997)。
// マイグレーションそのものを確認するテストは、空のデータベースを作る New を使う。
func NewMigrated(tb testing.TB) *config.Database {
	tb.Helper()

	requireDatabase(tb)
	template, err := templateName()
	require.NoError(tb, err)
	// ほとんどのテストではテンプレートがすでにあるので、確認せずに複製し、なかったときだけ作る。
	name, err := createDatabase(tb.Context(), template)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == undefinedDatabase {
		require.NoError(tb, ensureTemplate(tb.Context(), adminURL(), template))
		name, err = createDatabase(tb.Context(), template)
	}
	require.NoError(tb, err)

	return use(tb, name)
}

// ensureTemplate は、マイグレーションを適用したテンプレートのデータベース name がなければ作る。
func ensureTemplate(ctx context.Context, adminURL, name string) error {
	ctx, cancel := context.WithTimeout(ctx, templateTimeout)
	defer cancel()

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return fmt.Errorf("failed to connect to the admin database: %w", err)
	}
	// ロックは、接続を閉じると外れる。
	defer func() {
		_ = admin.Close(context.WithoutCancel(ctx))
	}()
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock($1)", templateLockID); err != nil {
		return fmt.Errorf("failed to lock the template database: %w", err)
	}
	var exists bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		return fmt.Errorf("failed to look up the template database: %w", err)
	}
	if exists {
		return nil
	}

	// 途中で止まったものをテンプレートとして使わないよう、別の名前で作り、適用し終えてから改名する。
	building := name + "_building"
	quoted := pgx.Identifier{building}.Sanitize()
	for _, sql := range []string{"DROP DATABASE IF EXISTS " + quoted + " WITH (FORCE)", "CREATE DATABASE " + quoted} {
		if _, err := admin.Exec(ctx, sql); err != nil {
			return fmt.Errorf("failed to run %q: %w", sql, err)
		}
	}
	if err := migrate(ctx, adminURL, building); err != nil {
		return err
	}
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+quoted+" RENAME TO "+pgx.Identifier{name}.Sanitize()); err != nil {
		return fmt.Errorf("failed to rename the template database: %w", err)
	}

	return nil
}

// migrate は、データベース name に、Kotatsu と River のマイグレーションを適用する。
func migrate(ctx context.Context, adminURL, name string) error {
	cfg, err := databaseConfig(adminURL, name)
	if err != nil {
		return err
	}
	pool, err := database.Open(ctx, cfg)
	if err != nil {
		return err
	}
	// 接続が残っていると、改名も複製もできないので、終わったら閉じる。
	defer pool.Close()

	logger := slog.New(slog.DiscardHandler)
	if err := database.Migrate(ctx, logger, new(clock.Real), pool); err != nil {
		return err
	}

	return jobs.Migrate(ctx, logger, pool)
}

// templateName は、テンプレートのデータベースの名前を返す。
// 適用するマイグレーションの内容のハッシュを含めるので、内容が変われば、古いテンプレートを使わずに作り直す。
func templateName() (string, error) {
	hash := sha256.New()
	fmt.Fprintf(hash, "%d\x00", database.CompatibleSince)
	names, err := fs.Glob(db.Migrations, "migrations/*.sql")
	if err != nil {
		return "", fmt.Errorf("failed to list the migrations: %w", err)
	}
	for _, name := range names {
		content, err := fs.ReadFile(db.Migrations, name)
		if err != nil {
			return "", fmt.Errorf("failed to read the migration %s: %w", name, err)
		}
		fmt.Fprintf(hash, "%s\x00%s\x00", name, content)
	}
	migrator, err := rivermigrate.New(riverpgxv5.New(nil), nil)
	if err != nil {
		return "", fmt.Errorf("failed to load the River migrations: %w", err)
	}
	for _, version := range migrator.AllVersions() {
		fmt.Fprintf(hash, "%d\x00%s\x00", version.Version, version.SQLUp)
	}

	return templatePrefix + hex.EncodeToString(hash.Sum(nil))[:16], nil
}

// databaseConfig は、adminURL と同じサーバーのデータベース name の接続先を返す。
func databaseConfig(adminURL, name string) (*config.Database, error) {
	u, err := url.Parse(adminURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", EnvURL, err)
	}
	u.Path = "/" + name
	// 接続プールの上限の既定値は CPU の数なので、CPU の多いマシンで多くのテストを並べて走らせると、
	// PostgreSQL の接続数の上限に当たる。テストでは小さく抑える。
	query := u.Query()
	query.Set("pool_max_conns", strconv.Itoa(maxConnsPerTest))
	u.RawQuery = query.Encode()

	return &config.Database{URL: config.Secret(u.String()), Pooler: false}, nil
}
