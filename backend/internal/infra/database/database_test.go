package database_test

import (
	"context"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
)

func TestCompatibleSinceIsEmbeddedMigration(t *testing.T) {
	t.Parallel()

	// 下限を上げ忘れた、あるいは存在しないバージョンを書いた、という誤りを検出する。
	assert.Contains(t, database.MigrationVersions(), database.CompatibleSince)
	assert.LessOrEqual(t, database.CompatibleSince, database.LatestVersion())
}

func TestMigrateAppliesToEmptyDatabase(t *testing.T) {
	t.Parallel()

	pool := open(t, databasetest.New(t))

	require.ErrorIs(t, database.CheckSchema(t.Context(), pool), database.ErrSchemaOutdated, "an empty database must be rejected")

	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
	require.NoError(t, database.CheckSchema(t.Context(), pool))

	// 2 回目は何も適用しない。
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
	require.NoError(t, database.CheckSchema(t.Context(), pool))

	var applied int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM goose_db_version WHERE version_id > 0").Scan(&applied))
	assert.Equal(t, len(database.MigrationVersions()), applied)
}

// TestMigrateTo は、指定したバージョンで止め、そこから Migrate で最新まで上げられることと、
// 知らないバージョンや、今より古いバージョンを拒むことを確認する (#1926)。
func TestMigrateTo(t *testing.T) {
	t.Parallel()

	versions := database.MigrationVersions()
	middle := versions[len(versions)/2]
	tests := []struct {
		name    string
		prepare func(t *testing.T, pool *pgxpool.Pool)
		version int64
		wantErr bool
	}{
		{name: "stops at the version", prepare: func(*testing.T, *pgxpool.Pool) {}, version: middle, wantErr: false},
		{name: "rejects an unknown version", prepare: func(*testing.T, *pgxpool.Pool) {}, version: middle + 1, wantErr: true},
		{
			name: "rejects a version older than the database",
			prepare: func(t *testing.T, pool *pgxpool.Pool) {
				t.Helper()
				require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
			},
			version: middle, wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := open(t, databasetest.New(t))
			tt.prepare(t, pool)
			err := database.MigrateTo(t.Context(), slog.New(slog.DiscardHandler), pool, tt.version)
			if tt.wantErr {
				require.Error(t, err)

				return
			}
			require.NoError(t, err)
			var current int64
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT max(version_id) FROM goose_db_version").Scan(&current))
			assert.Equal(t, tt.version, current)
			require.ErrorIs(t, database.CheckSchema(t.Context(), pool), database.ErrSchemaOutdated)

			require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
			require.NoError(t, database.CheckSchema(t.Context(), pool))
		})
	}
}

// TestMigrateRenormalizesDashVariants は、正規化で波ダッシュとダッシュの類をそろえる前の書き方が残る、正規化したカラムを、
// kotatsu migrate が書き直すことを確認する (#2041)。そろえる前に書いた行と、ローリング更新の間に古いバイナリが書いた行に当たる。
// そろえる文字を含まない行は変えない。
func TestMigrateRenormalizesDashVariants(t *testing.T) {
	t.Parallel()

	pool := open(t, databasetest.New(t))
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
	now := time.Now()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := pool.Exec(t.Context(), query, args...)
		require.NoError(t, err)
	}
	exec("INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	// そろえる前の正規化 (NFKC だけ) で書いた行。
	exec(`INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES (3273601024, 32736, 1024, 'こたつ―テレビ', 'こたつ―テレビ', 1, 'GR', '27', $1, $1)`, now)
	const (
		programsTable = "programs"
		plainName     = "揃える文字を含まない名前"
		wantExtended  = "出演者\n山田~太郎\n"
	)
	insertProgram := func(eventID int64, name, description, extended string) {
		t.Helper()
		exec(`INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
			name, description, name_normalized, description_normalized, extended, extended_normalized, genres, related_items, search_grams, created_at, updated_at)
			VALUES (3273601024, $1, $1, $2, $2, false, true, $3, $4, $3, $4, $5::jsonb, '', '[]', '[]', '{x}', $2, $2)`,
			eventID, now, name, description, extended)
	}
	const staleExtended = `{"出演者": "山田〜太郎"}`
	insertProgram(1, "作品名〜副題〜", "", staleExtended)
	insertProgram(2, plainName, "", staleExtended)
	insertProgram(3, "作品名－副題－", "", staleExtended)
	insertProgram(4, plainName, "あらすじ―後編―", "{}")
	// そろえる文字をどこにも含まない番組は、書き直さない。
	insertProgram(5, plainName, "あらすじ", "{}")
	// 詳細の正規化したカラムは、そろえる前の書き方にしておく。
	exec("UPDATE programs SET extended_normalized = $1 WHERE extended::text <> '{}'", "出演者\n山田〜太郎\n")
	// 過去の番組は、番組表から移したものとして作る。
	exec(`WITH moved AS (DELETE FROM programs WHERE event_id = 3 RETURNING *)
		INSERT INTO program_archives (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended, extended_normalized, genres, related_items, audios, search_grams, created_at, updated_at, archived_at)
		SELECT service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended, extended_normalized, genres, related_items, audios, search_grams, created_at, updated_at, $1
		FROM moved`, now)
	userID := id.New()
	exec("INSERT INTO users (id, username, display_name, role, created_at, updated_at) VALUES ($1, 'u', 'u', 'admin', $2, $2)", userID, now)
	captureID := id.New()
	exec(`INSERT INTO captures (id, user_id, position_ms, service_name, program_name, service_name_normalized, program_name_normalized,
		caption, caption_normalized, broadcast_at, taken_at, size, created_at)
		VALUES ($1, $2, 0, 'こたつ―テレビ', NULL, 'こたつ―テレビ', '', '山田〜太郎', '山田〜太郎', $3, $3, 1, $3)`, captureID, userID, now)
	recordingID := id.New()
	exec(`INSERT INTO recordings (id, service_id, name, description, name_normalized, description_normalized, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, 3273601024, '作品名〜副題〜', '', '作品名〜副題〜', '', $2, $2, 'completed', $2, $2, $2)`, recordingID, now)

	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	var serviceName string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT name_normalized FROM services").Scan(&serviceName))
	assert.Equal(t, "こたつ-テレビ", serviceName)
	tests := []struct {
		table, where    string
		wantName        string
		wantDescription string
		wantExtended    string
		wantGramsReset  bool
	}{
		{table: programsTable, where: "event_id = 1", wantName: "作品名~副題~", wantDescription: "", wantExtended: wantExtended, wantGramsReset: true},
		// 名前には揃える文字がなくても、詳細にあれば書き直す。
		{table: programsTable, where: "event_id = 2", wantName: plainName, wantDescription: "", wantExtended: wantExtended, wantGramsReset: true},
		{table: programsTable, where: "event_id = 4", wantName: plainName, wantDescription: "あらすじ-後編-", wantExtended: "", wantGramsReset: true},
		{table: programsTable, where: "event_id = 5", wantName: plainName, wantDescription: "あらすじ", wantExtended: "", wantGramsReset: false},
		{table: "program_archives", where: "event_id = 3", wantName: "作品名-副題-", wantDescription: "", wantExtended: wantExtended, wantGramsReset: true},
	}
	for _, tt := range tests {
		t.Run(tt.table+" "+tt.where, func(t *testing.T) {
			t.Parallel()

			var name, description, extended string
			var grams []string
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT name_normalized, description_normalized, extended_normalized, search_grams FROM "+tt.table+" WHERE "+tt.where).
				Scan(&name, &description, &extended, &grams))
			assert.Equal(t, tt.wantName, name)
			assert.Equal(t, tt.wantDescription, description)
			assert.Equal(t, tt.wantExtended, extended)
			assert.Equal(t, tt.wantGramsReset, grams == nil)
		})
	}
	// キャプチャの名前は書き直し、字幕は空に戻して、同じ migrate の中で埋め直す。番組名がなければ空のまま。
	var captureService, captureProgram, captureCaption string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT service_name_normalized, program_name_normalized, caption_normalized FROM captures WHERE id = $1", captureID).
		Scan(&captureService, &captureProgram, &captureCaption))
	assert.Equal(t, []string{"こたつ-テレビ", "", "山田~太郎"}, []string{captureService, captureProgram, captureCaption})

	// 録画は空に戻し、同じ migrate の中で埋め直す。
	var recordingName string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT name_normalized FROM recordings WHERE id = $1", recordingID).Scan(&recordingName))
	assert.Equal(t, "作品名~副題~", recordingName)
}

// TestMigrateRematchesOffsetAnime は、StOffset を重ねて足して誤って結びつけた番組と録画を、照合し直す対象に戻すことを確認する。
// 正しい結びつきと、繰り下げのない放送の結びつきは残す。
func TestMigrateRematchesOffsetAnime(t *testing.T) {
	t.Parallel()

	const version = 20261226135955
	versions := database.MigrationVersions()
	pool := open(t, databasetest.New(t))
	logger := slog.New(slog.DiscardHandler)
	require.NoError(t, database.MigrateTo(t.Context(), logger, pool, versions[slices.Index(versions, version)-1]))
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := pool.Exec(t.Context(), query, args...)
		require.NoError(t, err)
	}
	const serviceID = 3273601024
	base := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	exec("INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	exec(`INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'テレビ', 'テレビ', 1, 'GR', '27', $2, $2)`, serviceID, base)
	// PID 1 は 1 時間繰り下げた放送、PID 2 は繰り下げのない放送。
	exec(`INSERT INTO anime_episode_broadcasts (pid, tid, channel_id, start_at, end_at, offset_seconds, episode_count) VALUES
		(1, 10, 5, $1, $1::timestamptz + interval '30 minutes', 3600, 26), (2, 20, 5, $1, $1::timestamptz + interval '30 minutes', 0, 1)`, base)
	exec("INSERT INTO syobocal_lookups (channel_id, day_start, fetched_at) VALUES (5, now() - interval '60 hours', now()), (5, now() - interval '1 hour', now())")

	tests := []struct {
		name string
		// start は、base からの番組の始まり。
		start time.Duration
		// pid は、結びついた放送。0 なら、どの作品にも結びついていない。
		pid int32
		// program は、番組の結びつきを持つかどうか。持たなければ、録画の結びつきだけを持つ。
		program bool
		// imported は、インポートした録画かどうか。
		imported bool
		// rematch は、照合し直す対象に戻すかどうか。history は、録画履歴のエピソードを残すかどうか。
		rematch bool
		history bool
	}{
		{name: "1 時間後の別の番組に結びついた、番組のあるインポートした録画", start: time.Hour + 2*time.Minute, pid: 1, program: true, imported: true, rematch: true, history: false},
		{name: "1 時間後の別の番組に結びついた番組", start: time.Hour, pid: 1, program: true, imported: false, rematch: true, history: false},
		{name: "1 時間後の別の番組に結びついた、番組のない録画", start: time.Hour + time.Minute, pid: 1, program: false, imported: false, rematch: true, history: false},
		{name: "繰り下げた放送の時刻で、結びつかなかった番組", start: 0, pid: 0, program: true, imported: false, rematch: true, history: true},
		{name: "繰り下げた放送に正しく結びついた番組", start: 5 * time.Minute, pid: 1, program: true, imported: false, rematch: false, history: true},
		{name: "繰り下げのない放送に、後で放送が移って重ならなくなった番組", start: 3 * time.Hour, pid: 2, program: true, imported: false, rematch: false, history: true},
		{name: "放送のない時刻の、結びつかなかった番組", start: 4 * time.Hour, pid: 0, program: true, imported: false, rematch: false, history: true},
	}
	recordings := make([]uuid.UUID, len(tests))
	for i, tt := range tests {
		start, end := base.Add(tt.start), base.Add(tt.start+30*time.Minute)
		recordings[i] = id.New()
		exec(`INSERT INTO recordings (id, service_id, event_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			VALUES ($1, $2, $3, 'テスト', '', $4, $5, 'completed', $4, $4, $4)`, recordings[i], serviceID, i, start, end)
		exec(`INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at, recording_id, syobocal_tid, anime_count)
			VALUES ($1, $2, 'テスト', 'テスト', $3, $4, $3, $5, 10, 26)`, id.New(), serviceID, start, end, recordings[i])
		exec("INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, $2)", recordings[i], start)
		if tt.program {
			exec(`INSERT INTO program_archives (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
				name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at, archived_at)
				VALUES ($1, $2, $2, $3, $4, false, true, 'テスト', '', 'テスト', '', '{}', '[]', '[]', $3, $3, $3)`, serviceID, i, start, end)
			exec("INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at, finalized_at) VALUES ($1, $2, $3, $2, $2)", serviceID, start, i)
		}
		if tt.imported {
			exec("INSERT INTO import_sources (source, kind, source_id, target_id, created_at) VALUES ('epgstation', 'recorded', '1', $1, $2)", recordings[i], start)
		}
		exec("INSERT INTO library_anime_matches (service_id, start_at, matched_at) VALUES ($1, $2, $2)", serviceID, start)
		if tt.pid == 0 {
			continue
		}
		exec(`INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, syobocal_pid, is_first, is_last)
			VALUES ($1, 0, 'syobocal', 10, $2, false, false)`, recordings[i], tt.pid)
		exec(`INSERT INTO library_anime_episodes (service_id, start_at, position, source, syobocal_tid, syobocal_pid, is_first, is_last)
			VALUES ($1, $2, 0, 'syobocal', 10, $3, false, false)`, serviceID, start, tt.pid)
		if tt.program {
			exec(`INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, syobocal_pid, is_first, is_last)
				VALUES ($1, $2, 0, 'syobocal', 10, $3, false, false)`, serviceID, start, tt.pid)
		}
	}

	require.NoError(t, database.MigrateTo(t.Context(), logger, pool, version))

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var finalized, matched, history, library bool
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT
				EXISTS (SELECT 1 FROM program_anime_matches WHERE service_id = $1 AND start_at = $2 AND finalized_at IS NOT NULL),
				EXISTS (SELECT 1 FROM recording_anime_matches WHERE recording_id = $3),
				EXISTS (SELECT 1 FROM recording_history WHERE recording_id = $3 AND syobocal_tid IS NOT NULL),
				EXISTS (SELECT 1 FROM library_anime_matches WHERE service_id = $1 AND start_at = $2)`,
				serviceID, base.Add(tt.start), recordings[i]).Scan(&finalized, &matched, &history, &library))
			assert.Equal(t, tt.program && !tt.rematch, finalized)
			assert.Equal(t, (tt.program && !tt.imported) || !tt.rematch, matched, "the recording of a program is rewritten when the program is matched again")
			assert.Equal(t, tt.history, history)
			assert.Equal(t, !tt.rematch, library)
		})
	}
	var lookups int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM syobocal_lookups").Scan(&lookups))
	assert.Equal(t, 1, lookups)
}

// TestMigrateFillsRecordingRequesters は、更新の前に始めた録画に、分かる範囲で予約した人を残すことを確認する (#3274)。
// 予約が残っていれば予約から、消えていれば録画に残したルールから求め、どちらもなければ残さない。
func TestMigrateFillsRecordingRequesters(t *testing.T) {
	t.Parallel()

	const version = 20270101150000
	const alice, bob = "alice", "bob"
	versions := database.MigrationVersions()
	pool := open(t, databasetest.New(t))
	logger := slog.New(slog.DiscardHandler)
	require.NoError(t, database.MigrateTo(t.Context(), logger, pool, versions[slices.Index(versions, version)-1]))
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := pool.Exec(t.Context(), query, args...)
		require.NoError(t, err)
	}
	const serviceID = 3273601024
	base := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	exec("INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	exec(`INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'テレビ', 'テレビ', 1, 'GR', '27', $2, $2)`, serviceID, base)
	users, rules := map[string]uuid.UUID{}, map[string]uuid.UUID{}
	for _, name := range []string{alice, bob} {
		users[name], rules[name] = id.New(), id.New()
		exec("INSERT INTO users (id, username, display_name, role, created_at, updated_at) VALUES ($1, $2, $2, 'member', $3, $3)", users[name], name, base)
		exec(`INSERT INTO rules (id, name, memo, enabled, conditions, settings, avoid_duplicates, follow_event_relay, created_at, created_by, updated_at)
			VALUES ($1, 'ルール', '', true, '{"version":1,"conditions":{}}', '{}', false, true, $2, $3, $2)`, rules[name], base, users[name])
	}

	tests := []struct {
		name string
		// kind は、残っている予約の種類。空なら、予約は消えている。
		kind string
		// createdBy は、残っている予約を作ったユーザー。matched は、残っている予約に一致したルールを作ったユーザー。
		createdBy string
		matched   []string
		// rule は、録画に残したルールを作ったユーザー。空なら、ルールを残していない。
		rule string
		want []string
	}{
		{name: "手動予約が残っている", kind: "program", createdBy: alice, matched: []string{}, rule: "", want: []string{alice}},
		{name: "ルール予約が残っている", kind: "rule", createdBy: "", matched: []string{alice, bob}, rule: alice, want: []string{alice, bob}},
		{name: "予約が消えたルールの録画", kind: "", createdBy: "", matched: []string{}, rule: bob, want: []string{bob}},
		{name: "予約が消えた手動予約の録画", kind: "", createdBy: "", matched: []string{}, rule: "", want: []string{}},
	}
	find := func(ids map[string]uuid.UUID, name string) *uuid.UUID {
		if v, ok := ids[name]; ok {
			return &v
		}

		return nil
	}
	recordings := make([]uuid.UUID, len(tests))
	for i, tt := range tests {
		start := base.Add(time.Duration(i) * time.Hour)
		var reservationID *uuid.UUID
		if tt.kind != "" {
			reservationID = new(id.New())
			exec(`INSERT INTO reservations (id, kind, service_id, event_id, start_at, end_at, name, description, extended, genres, settings, created_at, created_by, updated_at)
				VALUES ($1, $2, $3, $4, $5, $5::timestamptz + interval '30 minutes', '番組', '', '{}', '[]', '{}', $5, $6, $5)`,
				reservationID, tt.kind, serviceID, i+1, start, find(users, tt.createdBy))
			for _, creator := range tt.matched {
				exec("INSERT INTO reservation_rules (reservation_id, rule_id) VALUES ($1, $2)", reservationID, rules[creator])
			}
		}
		recordings[i] = id.New()
		exec(`INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at, state, rule_id, recorded_from, created_at, updated_at)
			VALUES ($1, $2, $3, $4, '番組', '', $5, $5, 'completed', $6, $5, $5, $5)`, recordings[i], reservationID, serviceID, i+1, start, find(rules, tt.rule))
	}

	require.NoError(t, database.MigrateTo(t.Context(), logger, pool, version))

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rows, err := pool.Query(t.Context(), `SELECT u.username FROM recording_requesters q JOIN users u ON u.id = q.user_id
				WHERE q.recording_id = $1 ORDER BY u.username`, recordings[i])
			require.NoError(t, err)
			got, err := pgx.AppendRows([]string{}, rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestMigrateConcurrently は、kotatsu migrate を同時に実行しても、どれも失敗せず、マイグレーションを一度ずつ適用することを確認する。
// Helm のフックの Job と手で実行した migrate、2 つの helm upgrade などで重なりうる。
func TestMigrateConcurrently(t *testing.T) {
	t.Parallel()

	cfg := databasetest.New(t)
	const runs = 4
	errs := make(chan error, runs)
	for range runs {
		pool := open(t, cfg)
		go func() {
			errs <- database.WithMigrationLock(t.Context(), slog.New(slog.DiscardHandler), pool, func(ctx context.Context) error {
				return database.Migrate(ctx, slog.New(slog.DiscardHandler), new(clock.Real), pool)
			})
		}()
	}
	for range runs {
		require.NoError(t, <-errs)
	}

	pool := open(t, cfg)
	require.NoError(t, database.CheckSchema(t.Context(), pool))
	var applied int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM goose_db_version WHERE version_id > 0").Scan(&applied))
	assert.Equal(t, len(database.MigrationVersions()), applied)
}

func TestCheckSchema(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// setup は、マイグレーションを適用したあとの DB を書き換える。
		setup   func(t *testing.T, pool *pgxpool.Pool)
		wantErr error
	}{
		{
			name:  "up to date",
			setup: func(*testing.T, *pgxpool.Pool) {},
		},
		{
			// ローリング更新で、新しいバイナリが migrate を実行したあとも古いバイナリは動き続ける。
			name: "database is one migration ahead",
			setup: func(t *testing.T, pool *pgxpool.Pool) {
				t.Helper()
				applyFakeMigration(t, pool, database.LatestVersion()+1)
			},
		},
		{
			name: "database is ahead and incompatible with this binary",
			setup: func(t *testing.T, pool *pgxpool.Pool) {
				t.Helper()
				applyFakeMigration(t, pool, database.LatestVersion()+1)
				raiseMinBinaryVersion(t, pool, database.LatestVersion()+1)
			},
			wantErr: database.ErrBinaryOutdated,
		},
		{
			name: "migration was rolled back",
			setup: func(t *testing.T, pool *pgxpool.Pool) {
				t.Helper()
				_, err := pool.Exec(t.Context(), "DELETE FROM goose_db_version WHERE version_id = $1", database.LatestVersion())
				require.NoError(t, err)
			},
			wantErr: database.ErrSchemaOutdated,
		},
		{
			name: "compatible binary version is not recorded",
			setup: func(t *testing.T, pool *pgxpool.Pool) {
				t.Helper()
				_, err := pool.Exec(t.Context(), "DELETE FROM schema_compatibility")
				require.NoError(t, err)
			},
			wantErr: database.ErrSchemaOutdated,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := open(t, databasetest.New(t))
			require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
			tt.setup(t, pool)

			err := database.CheckSchema(t.Context(), pool)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
		})
	}
}

func TestMigrateDoesNotLowerMinBinaryVersion(t *testing.T) {
	t.Parallel()

	pool := open(t, databasetest.New(t))
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	// 新しいバイナリが下限を上げたあとに、古いバイナリで migrate を実行した場合を再現する。
	raised := database.CompatibleSince + 1
	raiseMinBinaryVersion(t, pool, raised)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	got, err := sqlc.New(pool).GetMinBinaryVersion(t.Context())
	require.NoError(t, err)
	assert.Equal(t, raised, got)
}

// TestMigrateFillsRecordingsNormalized は、kotatsu migrate が、正規化した番組名と概要のカラムがない録画のカラムを埋め、
// 埋まっている録画は書き換えないことを確認する (#1044)。
func TestMigrateFillsRecordingsNormalized(t *testing.T) {
	t.Parallel()

	pool := open(t, databasetest.New(t))
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	now := time.Now()
	_, err := pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES (3273601024, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $1, $1)`, now)
	require.NoError(t, err)
	// 1 回に埋める数より多い録画も、すべて埋める。
	_, err = pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		SELECT gen_random_uuid(), 3273601024, 'ＡＢＣ' || i, '', $1, $1, 'completed', $1, $1, $1 FROM generate_series(1, 501) AS i`, now)
	require.NoError(t, err)

	tests := []struct {
		name                      string
		description               string
		nameNormalized            *string
		descriptionNormalized     *string
		wantNameNormalized        string
		wantDescriptionNormalized string
	}{
		{
			name: "ＴＯＫＹＯ　ＭＸ🈟", description: "第１話", nameNormalized: nil, descriptionNormalized: nil,
			wantNameNormalized: "TOKYO MX[新]", wantDescriptionNormalized: "第1話",
		},
		{
			name: "概要だけない", description: "ｺﾀﾂ", nameNormalized: new("概要だけない"), descriptionNormalized: nil,
			wantNameNormalized: "概要だけない", wantDescriptionNormalized: "コタツ",
		},
		{
			name: "埋まっている", description: "", nameNormalized: new("書き換えない"), descriptionNormalized: new("書き換えない"),
			wantNameNormalized: "書き換えない", wantDescriptionNormalized: "書き換えない",
		},
	}
	ids := make([]uuid.UUID, len(tests))
	for i, tt := range tests {
		ids[i] = id.New()
		_, err := pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, name_normalized, description_normalized,
			start_at, end_at, state, recorded_from, created_at, updated_at)
			VALUES ($1, 3273601024, $2, $3, $4, $5, $6, $6, 'completed', $6, $6, $6)`,
			ids[i], tt.name, tt.description, tt.nameNormalized, tt.descriptionNormalized, now)
		require.NoError(t, err)
	}

	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	var remaining int
	require.NoError(t, pool.QueryRow(t.Context(),
		"SELECT count(*) FROM recordings WHERE name_normalized IS NULL OR description_normalized IS NULL").Scan(&remaining))
	assert.Zero(t, remaining)
	var bulk string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT name_normalized FROM recordings WHERE name = 'ＡＢＣ501'").Scan(&bulk))
	assert.Equal(t, "ABC501", bulk)
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var gotName, gotDescription string
			require.NoError(t, pool.QueryRow(t.Context(),
				"SELECT name_normalized, description_normalized FROM recordings WHERE id = $1", ids[i]).Scan(&gotName, &gotDescription))
			assert.Equal(t, tt.wantNameNormalized, gotName)
			assert.Equal(t, tt.wantDescriptionNormalized, gotDescription)
		})
	}
}

// TestMigrateFillsCapturesNormalized は、kotatsu migrate が、正規化した字幕の文のカラムがないキャプチャのカラムを埋め、
// 字幕が出ていなかったキャプチャには空を書き、埋まっているキャプチャは書き換えないことを確認する (#2084)。
func TestMigrateFillsCapturesNormalized(t *testing.T) {
	t.Parallel()

	pool := open(t, databasetest.New(t))
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	now := time.Now()
	userID := id.New()
	_, err := pool.Exec(t.Context(), "INSERT INTO users (id, username, display_name, role, created_at, updated_at) VALUES ($1, 'alice', 'Alice', 'member', $2, $2)", userID, now)
	require.NoError(t, err)
	// 1 回に埋める数より多いキャプチャも、すべて埋める。
	_, err = pool.Exec(t.Context(), `INSERT INTO captures (id, user_id, service_name, service_name_normalized, program_name_normalized, caption, broadcast_at, taken_at, size, created_at)
		SELECT gen_random_uuid(), $1, 'こたつテスト1', 'こたつテスト1', '', 'ＡＢＣ' || i, $2, $2, 1, $2 FROM generate_series(1, 501) AS i`, userID, now)
	require.NoError(t, err)

	tests := []struct {
		name              string
		caption           *string
		captionNormalized *string
		want              string
	}{
		{name: "字幕の文を正規化する", caption: new("ＫＯＴＡＴＳＵ山のふもとから"), captionNormalized: nil, want: "KOTATSU山のふもとから"},
		{name: "字幕が出ていなければ空にする", caption: nil, captionNormalized: nil, want: ""},
		{name: "埋まっていれば書き換えない", caption: new("けさの様子"), captionNormalized: new("埋めてある字幕"), want: "埋めてある字幕"},
	}
	ids := make([]uuid.UUID, len(tests))
	for i, tt := range tests {
		ids[i] = id.New()
		_, err := pool.Exec(t.Context(), `INSERT INTO captures (id, user_id, service_name, service_name_normalized, program_name_normalized,
			caption, caption_normalized, broadcast_at, taken_at, size, created_at)
			VALUES ($1, $2, 'こたつテスト1', 'こたつテスト1', '', $3, $4, $5, $5, 1, $5)`,
			ids[i], userID, tt.caption, tt.captionNormalized, now)
		require.NoError(t, err)
	}

	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	var remaining int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM captures WHERE caption_normalized IS NULL").Scan(&remaining))
	assert.Zero(t, remaining)
	var bulk string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT caption_normalized FROM captures WHERE caption = 'ＡＢＣ501'").Scan(&bulk))
	assert.Equal(t, "ABC501", bulk)
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got string
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT caption_normalized FROM captures WHERE id = $1", ids[i]).Scan(&got))
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestMigrateFillsAutoCaptionSearchGrams は、kotatsu migrate が、gram が今の字幕のものでない自動生成の字幕の gram を、
// 正規化した字幕の文から作り直し、今の字幕から作った gram は書き換えないことを確認する (#2214)。
func TestMigrateFillsAutoCaptionSearchGrams(t *testing.T) {
	t.Parallel()

	pool := open(t, databasetest.New(t))
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	now := time.Now().Truncate(time.Microsecond)
	earlier := now.Add(-time.Hour)
	_, err := pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES (3273601024, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $1, $1)`, now)
	require.NoError(t, err)
	// 1 回に埋める数より多い字幕も、すべて埋める。
	_, err = pool.Exec(t.Context(), `WITH r AS (
			INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			SELECT gen_random_uuid(), 3273601024, '録画' || i, '', $1, $1, 'completed', $1, $1, $1 FROM generate_series(1, 51) AS i RETURNING id
		)
		INSERT INTO recording_auto_captions (recording_id, model, generator_version, generated_at, cues)
		SELECT id, 'ggml-test.bin', 1, $1, '[{"startMs": 0, "endMs": 1000, "text": "ねこ"}]' FROM r`, now)
	require.NoError(t, err)

	tests := []struct {
		name        string
		cues        string
		grams       []string
		gramsAt     *time.Time
		wantGrams   []string
		wantGramsAt time.Time
	}{
		{
			name: "字幕の文を正規化して作る", cues: `[{"startMs": 0, "endMs": 1000, "text": "ＡＢ"}, {"startMs": 1000, "endMs": 2000, "text": "猫"}]`,
			grams: nil, gramsAt: nil, wantGrams: []string{"A", "AB", "B", "猫"}, wantGramsAt: now,
		},
		{
			// カラムを知らない古いバイナリが字幕を書き直すと、gram は前の字幕のまま残る。
			name: "前の字幕の gram を作り直す", cues: `[{"startMs": 0, "endMs": 1000, "text": "犬"}]`,
			grams: []string{"猫"}, gramsAt: &earlier, wantGrams: []string{"犬"}, wantGramsAt: now,
		},
		{
			name: "今の字幕の gram は書き換えない", cues: `[{"startMs": 0, "endMs": 1000, "text": "犬"}]`,
			grams: []string{"作ってある"}, gramsAt: &now, wantGrams: []string{"作ってある"}, wantGramsAt: now,
		},
		{
			name: "字幕がなければ空にする", cues: `[]`,
			grams: nil, gramsAt: nil, wantGrams: []string{}, wantGramsAt: now,
		},
	}
	ids := make([]uuid.UUID, len(tests))
	for i, tt := range tests {
		ids[i] = id.New()
		_, err := pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			VALUES ($1, 3273601024, $2, '', $3, $3, 'completed', $3, $3, $3)`, ids[i], tt.name, now)
		require.NoError(t, err)
		_, err = pool.Exec(t.Context(), `INSERT INTO recording_auto_captions
			(recording_id, model, generator_version, generated_at, cues, search_grams, search_grams_generated_at)
			VALUES ($1, 'ggml-test.bin', 1, $2, $3, $4, $5)`, ids[i], now, tt.cues, tt.grams, tt.gramsAt)
		require.NoError(t, err)
	}

	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	var remaining int
	require.NoError(t, pool.QueryRow(t.Context(),
		"SELECT count(*) FROM recording_auto_captions WHERE search_grams_generated_at IS DISTINCT FROM generated_at").Scan(&remaining))
	assert.Zero(t, remaining)
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var grams []string
			var gramsAt time.Time
			require.NoError(t, pool.QueryRow(t.Context(),
				"SELECT search_grams, search_grams_generated_at FROM recording_auto_captions WHERE recording_id = $1", ids[i]).Scan(&grams, &gramsAt))
			assert.Equal(t, tt.wantGrams, grams)
			assert.True(t, tt.wantGramsAt.Equal(gramsAt))
		})
	}
}

// TestMigrateFillsRecordingHistorySeries は、kotatsu migrate が、シリーズ名のカラムがない録画履歴のカラムを、番組名から読んで埋め、
// 埋まっている履歴は書き換えないことを確認する (#1499)。
func TestMigrateFillsRecordingHistorySeries(t *testing.T) {
	t.Parallel()

	// filled は、埋まっている履歴のシリーズ名。番組名から読める値と違うものにして、書き換えないことを確認する。
	const filled = "書き換えない"

	pool := open(t, databasetest.New(t))
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	now := time.Now()
	_, err := pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES (3273601024, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $1, $1)`, now)
	require.NoError(t, err)
	// 1 回に埋める数より多い履歴も、すべて埋める。
	_, err = pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at)
		SELECT gen_random_uuid(), 3273601024, '', 'ＡＢＣ探偵 ＃' || i, $1, $1, $1 FROM generate_series(1, 501) AS i`, now)
	require.NoError(t, err)

	tests := []struct {
		name   string
		series *string
		want   string
	}{
		{name: "[新]こたつ探偵 第２期 ＃１「消えた蜜柑」", series: nil, want: "こたつ探偵第2期"},
		// 話数だけの番組名は、シリーズ名を読めないので空で埋め、次の migrate で読み直さない。
		{name: "＃１", series: nil, want: ""},
		{name: "埋まっている #1", series: new(filled), want: filled},
	}
	ids := make([]uuid.UUID, len(tests))
	for i, tt := range tests {
		ids[i] = id.New()
		_, err := pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, series, start_at, end_at, created_at)
			VALUES ($1, 3273601024, '', $2, $3, $4, $4, $4)`, ids[i], tt.name, tt.series, now)
		require.NoError(t, err)
	}

	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	var remaining int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM recording_history WHERE series IS NULL").Scan(&remaining))
	assert.Zero(t, remaining)
	var bulk string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT series FROM recording_history WHERE name = 'ＡＢＣ探偵 ＃501'").Scan(&bulk))
	assert.Equal(t, "abc探偵", bulk)
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got string
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT series FROM recording_history WHERE id = $1", ids[i]).Scan(&got))
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestOpenScansTimeInUTCAndRoundTripsID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		pooler bool
	}{
		{name: "direct", pooler: false},
		{name: "pooler", pooler: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := databasetest.New(t)
			cfg.Pooler = tt.pooler
			pool := open(t, cfg)

			_, err := pool.Exec(t.Context(), "CREATE TABLE items (id uuid PRIMARY KEY, at timestamptz NOT NULL)")
			require.NoError(t, err)

			jst := time.FixedZone("JST", 9*60*60)
			at := time.Date(2026, 10, 9, 21, 0, 0, 123456000, jst)
			ids := []uuid.UUID{id.New(), id.New(), id.New()}
			for _, itemID := range slices.Backward(ids) {
				_, err := pool.Exec(t.Context(), "INSERT INTO items (id, at) VALUES ($1, $2)", itemID, at)
				require.NoError(t, err)
			}

			// 2 回目以降もプリペアドステートメントの扱いで失敗しないことを確認するため、同じクエリを繰り返す。
			for range 2 {
				rows, err := pool.Query(t.Context(), "SELECT id, at FROM items ORDER BY id")
				require.NoError(t, err)
				type item struct {
					ID uuid.UUID
					At time.Time
				}
				got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
				require.NoError(t, err)

				require.Len(t, got, len(ids))
				for i, g := range got {
					// UUIDv7 は生成した順に並ぶので、DB の並び順も生成した順になる。
					assert.Equal(t, ids[i], g.ID)
					assert.Equal(t, time.UTC, g.At.Location())
					assert.True(t, at.Equal(g.At), "want %s, got %s", at, g.At)
				}
			}
		})
	}
}

func TestOpenFailsWithoutLeakingPassword(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// 待ち受けのないポートに接続させる。
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword("user", "hunter2"),
		Host:     "127.0.0.1:1",
		Path:     "/kotatsu",
		RawQuery: "connect_timeout=1",
	}
	_, err := database.Open(ctx, &config.Database{URL: config.Secret(u.String()), Pooler: false})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")
}

func open(t *testing.T, cfg *config.Database) *pgxpool.Pool {
	t.Helper()

	pool, err := database.Open(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	return pool
}

// applyFakeMigration は、このバイナリが知らない新しいマイグレーションが適用された状態を作る。
func applyFakeMigration(t *testing.T, pool *pgxpool.Pool, version int64) {
	t.Helper()

	_, err := pool.Exec(t.Context(), "INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)", version)
	require.NoError(t, err)
}

func raiseMinBinaryVersion(t *testing.T, pool *pgxpool.Pool, version int64) {
	t.Helper()

	require.NoError(t, sqlc.New(pool).RaiseMinBinaryVersion(t.Context(), sqlc.RaiseMinBinaryVersionParams{
		MinBinaryVersion: version,
		UpdatedAt:        time.Now(),
	}))
}

// TestOpenLimitsIdleTransactionsAndStatements は、接続に、トランザクションの中で何もしない時間と、1 つの問い合わせの時間の
// 上限を設けることを確認する (#527)。固まったトランザクションが、neko のリースを取れないまま残らないようにする。
// トランザクションプーリングを経由するときは、接続の開始のパラメーターを渡せないので、設けない。
func TestOpenLimitsIdleTransactionsAndStatements(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		pooler        bool
		wantIdle      string
		wantStatement string
	}{
		{name: "direct", pooler: false, wantIdle: "1min", wantStatement: "5min"},
		{name: "pooler", pooler: true, wantIdle: "0", wantStatement: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := databasetest.New(t)
			cfg.Pooler = tt.pooler
			pool, err := database.Open(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(pool.Close)

			var idle, statement string
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT current_setting('idle_in_transaction_session_timeout'), current_setting('statement_timeout')").Scan(&idle, &statement))
			assert.Equal(t, tt.wantIdle, idle)
			assert.Equal(t, tt.wantStatement, statement)
		})
	}
}

// TestMigrateRereadsSeriesWithDashVariants は、波ダッシュとダッシュの書き方を揃える前に書いたシリーズ名のうち、揃える文字を含むものを、
// kotatsu migrate が読み直すことを確認する (#2039)。録画履歴は番組名から読み直し、番組は次の全量の照合で読み直すよう空に戻す。
func TestMigrateRereadsSeriesWithDashVariants(t *testing.T) {
	t.Parallel()

	// before は、揃える前のバージョン。
	const before = 20261120170214

	pool := open(t, databasetest.New(t))
	require.NoError(t, database.MigrateTo(t.Context(), slog.New(slog.DiscardHandler), pool, before))

	now := time.Now()
	_, err := pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES (3273601024, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $1, $1)`, now)
	require.NoError(t, err)

	histories := []struct {
		name, series, want string
	}{
		{name: "灯台の地図〜霧笛の夜〜　＃３", series: "灯台の地図〜霧笛の夜〜", want: "灯台の地図~霧笛の夜~"},
		{name: "灯台の地図－霧笛の夜−　＃３", series: "灯台の地図-霧笛の夜−", want: "灯台の地図-霧笛の夜-"},
		{name: "灯台の地図　ー霧笛の夜ー　＃３", series: "灯台の地図ー霧笛の夜ー", want: "灯台の地図-霧笛の夜-"},
		// 揃える文字を含まないシリーズ名は、書き換えない。
		{name: "灯台の地図　＃３", series: "揃える文字を含まない名前", want: "揃える文字を含まない名前"},
	}
	ids := make([]uuid.UUID, len(histories))
	for i, h := range histories {
		ids[i] = id.New()
		_, err := pool.Exec(t.Context(), `INSERT INTO recording_history (id, service_id, title_key, name, series, start_at, end_at, created_at)
			VALUES ($1, 3273601024, '', $2, $3, $4, $4, $4)`, ids[i], h.name, h.series, now)
		require.NoError(t, err)
	}
	programs := []struct {
		eventID   int64
		series    string
		wantReset bool
	}{
		{eventID: 1, series: "灯台の地図〜霧笛の夜〜", wantReset: true},
		{eventID: 2, series: "灯台の地図—霧笛の夜—", wantReset: true},
		{eventID: 3, series: "灯台の地図", wantReset: false},
	}
	for _, p := range programs {
		_, err := pool.Exec(t.Context(), `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
			name, description, name_normalized, description_normalized, extended, genres, related_items, series, episode_number, created_at, updated_at)
			VALUES (3273601024, $1, $1, $2, $2, false, true, 'テスト', '', 'テスト', '', '{}', '[]', '[]', $3, 3, $2, $2)`,
			p.eventID, now, p.series)
		require.NoError(t, err)
	}

	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	for i, h := range histories {
		t.Run(h.name, func(t *testing.T) {
			t.Parallel()

			var got string
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT series FROM recording_history WHERE id = $1", ids[i]).Scan(&got))
			assert.Equal(t, h.want, got)
		})
	}
	for _, p := range programs {
		t.Run(p.series, func(t *testing.T) {
			t.Parallel()

			var series *string
			var number *int32
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT series, episode_number FROM programs WHERE event_id = $1", p.eventID).
				Scan(&series, &number))
			if p.wantReset {
				assert.Nil(t, series)
				assert.Nil(t, number)
			} else {
				assert.Equal(t, new(p.series), series)
				assert.Equal(t, new(int32(3)), number)
			}
		})
	}
}

// TestOpenGivesUpSilentServer は、接続を受け付けても応答しないサーバーにつなぐとき、待ち続けずにエラーを返すことを確認する。
// 待ち続けると、プールの枠を埋め、DB が戻ってもつなぎ直せない。待つ上限は、接続文字列の connect_timeout で変えられる。
func TestOpenGivesUpSilentServer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params string
		within time.Duration
	}{
		{name: "default", params: "", within: 4 * database.ConnectTimeout},
		{name: "connect_timeout in the URL", params: "&connect_timeout=1", within: database.ConnectTimeout - time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 受け付けた接続は読まずに放っておく。
			listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { _ = listener.Close() })
			done := make(chan error, 1)
			go func() {
				url := "postgres://kotatsu@" + listener.Addr().String() + "/kotatsu?sslmode=disable" + tt.params
				_, err := database.Open(t.Context(), &config.Database{URL: config.Secret(url), Pooler: false})
				done <- err
			}()
			select {
			case err := <-done:
				require.Error(t, err)
				assert.True(t, database.IsUnavailable(err), "%v", err)
			case <-time.After(tt.within):
				t.Fatal("the connection attempt did not give up")
			}
		})
	}
}
