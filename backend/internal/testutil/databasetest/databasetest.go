// Package databasetest は、本物の PostgreSQL を使うテストのために、テストごとにデータベースを用意する。
//
// 接続先は環境変数 KOTATSU_TEST_DATABASE_URL で与える。データベースを作れる権限が要る。
// 未設定なら、ローカルではテストを飛ばし、CI (環境変数 CI がある) では失敗させる。
// CI で黙って飛ばすと、DB を使うテストが一度も走らないまま通ってしまうからである。
package databasetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
)

const (
	// EnvURL は、テストに使う PostgreSQL の接続先を与える環境変数。
	EnvURL = "KOTATSU_TEST_DATABASE_URL"
	// EnvSkip は、CI でも、DB の接続先がなければ、DB を使うテストを飛ばすようにする環境変数。
	// DB のサービスコンテナーを動かせない、Linux 以外のランナーで使う (#1099)。CI では、ふつうは接続先がないと失敗にする。
	EnvSkip = "KOTATSU_TEST_SKIP_DATABASE"
	// maxConnsPerTest は、1 つのテストの接続プールの上限。
	maxConnsPerTest = 4
)

// MustRunInCI は、DB の接続先がないときに、DB を使うテストを飛ばさずに失敗にするかを返す。
// CI では、接続先の渡し忘れで、テストを飛ばしたまま通らないよう、失敗にする。EnvSkip を設定したランナーでは飛ばす。
func MustRunInCI() bool {
	_, inCI := os.LookupEnv("CI")

	return inCI && os.Getenv(EnvSkip) == ""
}

// New は空のデータベースを作り、その接続先を返す。データベースはテストの終了時に消す。
// マイグレーションを適用したデータベースが要るテストは、NewMigrated を使う。
func New(tb testing.TB) *config.Database {
	tb.Helper()

	requireDatabase(tb)

	name, err := createDatabase(tb.Context(), "")
	require.NoError(tb, err)

	return use(tb, name)
}

// adminURL は、データベースを作る権限のある接続先を返す。未設定なら空を返す。
func adminURL() string {
	return os.Getenv(EnvURL)
}

// requireDatabase は、DB の接続先がなければ、テストを飛ばすか、失敗にする。
func requireDatabase(tb testing.TB) {
	tb.Helper()

	if adminURL() != "" {
		return
	}
	if MustRunInCI() {
		tb.Fatalf("%s must be set in CI", EnvURL)
	}
	tb.Skipf("%s is not set; skipping a test that needs PostgreSQL", EnvURL)
}

// createDatabase は、テスト用のデータベースを作り、その名前を返す。template が空でなければ、そのデータベースを複製する。
func createDatabase(ctx context.Context, template string) (string, error) {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return "", fmt.Errorf("failed to generate a database name: %w", err)
	}
	name := "kotatsu_test_" + hex.EncodeToString(suffix)
	sql := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if template != "" {
		sql += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}

	return name, execAdmin(ctx, adminURL(), sql)
}

// dropTimeout は、テスト用のデータベースを消し終えるまで待つ時間の上限。PostgreSQL は、消す前にチェックポイントを待つ。
// テストを並行に繰り返すと、ディスクの同期に 10 秒以上かかるチェックポイントが続くので、長めに待つ。
const dropTimeout = 2 * time.Minute

// use は、テスト用のデータベース name の接続先を返す。データベースはテストの終了時に消す。
func use(tb testing.TB, name string) *config.Database {
	tb.Helper()

	tb.Cleanup(func() {
		// tb.Context() はクリーンアップの時点で終わっているので、別の context を使う。
		ctx, cancel := context.WithTimeout(context.Background(), dropTimeout)
		defer cancel()
		if err := execAdmin(ctx, adminURL(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			tb.Errorf("failed to drop the test database %s: %v", name, err)
		}
	})
	cfg, err := databaseConfig(adminURL(), name)
	require.NoError(tb, err)

	return cfg
}

// execAdmin は、管理用の接続で sql を実行し、接続を閉じる。
// 接続は、作るときと消すときだけつなぐ。テストの間つなぎっぱなしにすると、並行に走るテストの数だけ接続を使い、
// PostgreSQL の接続数の上限に当たる。
func execAdmin(ctx context.Context, adminURL, sql string) error {
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return fmt.Errorf("failed to connect to the admin database: %w", err)
	}
	defer func() {
		_ = admin.Close(context.WithoutCancel(ctx))
	}()
	if _, err := admin.Exec(ctx, sql); err != nil {
		return fmt.Errorf("failed to run %q: %w", sql, err)
	}

	return nil
}
