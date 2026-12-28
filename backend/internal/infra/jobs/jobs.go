// Package jobs は、River によるジョブの投入と実行を扱う (設計書 1.3、2.1)。
//
// ジョブは、ドメインの書き込みと同じトランザクションで Client.InsertTx を使って投入する。
// トランザクションをロールバックすれば、ジョブも投入されない。
// ジョブを実行するのは nekonote だけで、他のロールは投入だけを行う。
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
)

// Client は River のクライアント。トランザクションには pgx.Tx を使う。
type Client = river.Client[pgx.Tx]

const (
	// maxWorkers は、nekonote が既定のキューで同時に実行するジョブの数の上限。
	maxWorkers = 10
	// QueueMedia は、FFmpeg で動画を読むような重いジョブのキュー。
	// EPGStation から多くの録画をインポートしたときも、CPU とディスクを使い切らないよう、1 つずつ実行する。
	QueueMedia = "media"
	// QueueCM は、録画の CM の区間を見分けるジョブのキュー (#479)。録画を読み通して FFmpeg を動かすので、1 つずつ実行する。
	// 代表画像やセグメントをつなぐジョブ (QueueMedia) を、見分け終わるまで待たせないよう、別のキューにする。
	QueueCM = "cm"
	// QueueAnimeFollowing は、フォロー中のユーザーの視聴状況を取得するジョブのキュー (#1372)。問い合わせは間を空けて 1 つずつ送るので、
	// 順番を待つジョブが既定のキューの枠を埋めないよう、1 つずつ実行する。
	QueueAnimeFollowing = "anime_following"
	// QueueTranscode は、録画を終えた後に録画を変換するジョブのキュー (#1253)。録画を読み通して FFmpeg でエンコードするので、1 つずつ実行する。
	QueueTranscode = "transcode"
	// QueueCaptions は、録画の音声から字幕を自動生成するジョブのキュー (#1682)。音声の認識は録画の尺の数割の時間がかかるので、1 つずつ実行し、
	// CM の区間の見分け (QueueCM) や変換 (QueueTranscode) を待たせないよう、別のキューにする。
	QueueCaptions = "captions"
	// QueueBackup は、バックアップするジョブのキュー (#1926)。定期のものと頼まれたものを、1 つずつバックアップする。
	QueueBackup = "backup"
	// PriorityImported は、インポートした録画のためのジョブの優先度 (River の 1〜4 のうち、最も低い 4)。
	// 大量にインポートしても、新しく録った録画の解析やサムネイルが、インポートした分の後ろで待たないようにする (#551)。
	PriorityImported = 4
	// PriorityDefault は、River の既定の優先度 (最も高い 1)。既定で低い優先度のジョブを、頼まれて動かすときに使う。
	PriorityDefault = 1
	// rescueStuckJobsAfter は、実行中のまま止まったとみなして、ほかのクライアントに渡すまでの時間。
	// River は、ジョブの時間の上限を過ぎるまでは救出を見送る。そのため、上限がこれより長いジョブ (変換と字幕の自動生成の
	// 6 時間) は、上限を過ぎてから渡す (#3028)。
	rescueStuckJobsAfter = 3 * time.Hour
)

// Options は NewClient の設定。
type Options struct {
	// PollOnly は、LISTEN/NOTIFY を使わずにポーリングだけでジョブを取るかどうか。
	// PgBouncer などのトランザクションプーリングを経由するときは true にする。
	PollOnly bool
	// Workers は、このクライアントで実行するジョブの Worker。nil なら投入だけを行うクライアントになる。
	Workers *river.Workers
	// PeriodicJobs は定期ジョブ。River のリーダーになったクライアントだけが投入する。Workers が nil なら使わない。
	PeriodicJobs []*river.PeriodicJob
	// Middleware は、ジョブを実行するときに通すミドルウェア (後処理の時間帯、#2613 など)。Workers が nil なら使わない。
	Middleware []rivertype.Middleware
}

// NewClient は River のクライアントを作る。ジョブを実行するには、Workers を与えて Start を呼ぶ。
func NewClient(pool *pgxpool.Pool, logger *slog.Logger, opts *Options) (*Client, error) {
	config := &river.Config{
		Logger:               logger,
		PollOnly:             opts.PollOnly,
		RescueStuckJobsAfter: rescueStuckJobsAfter,
	}
	if opts.Workers != nil {
		config.Workers = opts.Workers
		config.Queues = map[string]river.QueueConfig{
			river.QueueDefault:  {MaxWorkers: maxWorkers},
			QueueMedia:          {MaxWorkers: 1},
			QueueCM:             {MaxWorkers: 1},
			QueueTranscode:      {MaxWorkers: 1},
			QueueCaptions:       {MaxWorkers: 1},
			QueueAnimeFollowing: {MaxWorkers: 1},
			QueueBackup:         {MaxWorkers: 1},
		}
		config.PeriodicJobs = opts.PeriodicJobs
		config.Middleware = opts.Middleware
	}

	client, err := river.NewClient(riverpgxv5.New(pool), config)
	if err != nil {
		return nil, fmt.Errorf("failed to create the River client: %w", err)
	}

	return client, nil
}

// Migrate は River のテーブルのマイグレーションを適用する。適用済みなら何もしない。
func Migrate(ctx context.Context, logger *slog.Logger, pool *pgxpool.Pool) error {
	migrator, err := newMigrator(pool, logger)
	if err != nil {
		return err
	}

	result, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if err != nil {
		return fmt.Errorf("failed to apply River migrations: %w", err)
	}
	// 適用したマイグレーションは、rivermigrate が 1 つずつログに出す。
	logger.InfoContext(ctx, "River schema is up to date", slog.Int("applied", len(result.Versions)))

	return nil
}

// CheckSchema は、River のマイグレーションがすべて適用されているかを確認する。
// 適用されていなければ database.ErrSchemaOutdated を返す。
func CheckSchema(ctx context.Context, pool *pgxpool.Pool) error {
	migrator, err := newMigrator(pool, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}

	result, err := migrator.Validate(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to validate River migrations: %w", err)
	}
	if !result.OK {
		return fmt.Errorf("%w (River: %v)", database.ErrSchemaOutdated, result.Messages)
	}

	return nil
}

func newMigrator(pool *pgxpool.Pool, logger *slog.Logger) (*rivermigrate.Migrator[pgx.Tx], error) {
	migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: logger})
	if err != nil {
		return nil, fmt.Errorf("failed to create the River migrator: %w", err)
	}

	return migrator, nil
}
