package timeshift_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// writeUnder は、root の下の rel に、内容のあるファイルを作る。
func writeUnder(t *testing.T, root, rel string) {
	t.Helper()

	full := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte("data"), 0o600))
}

// TestPrune は、保持時間を過ぎたチャンクの、ファイルとインデックスと行を消し、書きかけのチャンクと保持時間の内のチャンクは残すことを確認する。
// チャンネルの設定を消したサービスのチャンクは全部消え、ファイルのないチャンクも行は消え、古い番組の行も消えることも確認する。
func TestPrune(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	// 0 番目のサービスだけ、保持時間 2 時間のチャンネルとして設定する。1 番目のサービスは設定がない。
	e.configure(t, 0)
	now := e.clk.Now()

	// startedAgo と endedAgo は、今から遡った時間。endedAgo が 0 なら書きかけ。
	tests := []struct {
		name       string
		service    int
		startedAgo time.Duration
		endedAgo   time.Duration
		noFile     bool
		kept       bool
	}{
		{name: "保持時間を 1 分過ぎた", service: 0, startedAgo: 2*time.Hour + 6*time.Minute, endedAgo: 2*time.Hour + time.Minute, noFile: false, kept: false},
		{name: "保持時間の 1 分前", service: 0, startedAgo: 2*time.Hour + 4*time.Minute, endedAgo: 2*time.Hour - time.Minute, noFile: false, kept: true},
		{name: "書きかけ", service: 0, startedAgo: 4 * time.Minute, endedAgo: 0, noFile: false, kept: true},
		{name: "ファイルのない", service: 0, startedAgo: 3*time.Hour + 5*time.Minute, endedAgo: 3 * time.Hour, noFile: true, kept: false},
		{name: "設定を消したサービスの新しい", service: 1, startedAgo: 15 * time.Minute, endedAgo: 10 * time.Minute, noFile: false, kept: false},
	}
	ids := make([]uuid.UUID, len(tests))
	paths := make([]string, len(tests))
	for i, tt := range tests {
		ids[i] = id.New()
		started := now.Add(-tt.startedAgo)
		paths[i] = chunkPath(grService(tt.service), started)
		require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
			ID: ids[i], ServiceID: grService(tt.service), Path: paths[i], Size: 4, StartedAt: started, Now: started,
		}))
		if tt.endedAgo > 0 {
			n, err := e.q.CloseTimeshiftChunk(t.Context(), sqlc.CloseTimeshiftChunkParams{ID: ids[i], Size: 4, EndedAt: new(now.Add(-tt.endedAgo))})
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
		}
		if !tt.noFile {
			writeUnder(t, e.dir, paths[i])
			writeUnder(t, e.dataDir, ids[i].String()+"/index")
		}
	}
	// 番組は、残るチャンクの最も早い始まりより前に終わったものを消す。放送中のものは消さない。
	// チャンクが 1 つも残らないサービスは、今より前に終わったものを消す。
	programRows := []struct {
		service int
		started time.Duration
		ended   time.Duration
	}{
		{service: 0, started: 4 * time.Hour, ended: 3*time.Hour + 30*time.Minute},
		{service: 0, started: 2 * time.Hour, ended: 90 * time.Minute},
		{service: 0, started: 10 * time.Minute, ended: 0},
		{service: 1, started: time.Hour, ended: 20 * time.Minute},
	}
	for _, p := range programRows {
		var ended *time.Time
		if p.ended > 0 {
			ended = new(now.Add(-p.ended))
		}
		_, err := e.pool.Exec(t.Context(), "INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'p', $3)",
			grService(p.service), now.Add(-p.started), ended)
		require.NoError(t, err)
	}

	pruned, err := timeshift.NewPruneWorker(e.pool, e.clk, e.store, slog.New(slog.DiscardHandler)).RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 3, pruned)

	rows := map[uuid.UUID]bool{}
	for _, c := range chunks(t, e) {
		rows[c.id] = true
	}
	for i, tt := range tests {
		assert.Equal(t, tt.kept, rows[ids[i]], "%s: the row", tt.name)
		if tt.noFile {
			continue
		}
		_, fileErr := os.Stat(filepath.Join(e.dir, paths[i]))
		_, indexErr := os.Stat(filepath.Join(e.dataDir, ids[i].String()))
		assert.Equal(t, tt.kept, fileErr == nil, "%s: the chunk file", tt.name)
		assert.Equal(t, tt.kept, indexErr == nil, "%s: the index directory", tt.name)
	}

	remaining := programs(t, e)
	left := make([]int, 0, len(remaining))
	for _, p := range remaining {
		left = append(left, int(now.Sub(p.startedAt)/time.Minute))
	}
	assert.Equal(t, []int{120, 10}, left, "the programs that ended before the oldest chunk are removed, and the open one stays")
}

// TestPruneWithoutTimeshiftDir は、タイムシフトのディレクトリを設定していなければ、何も消さないことを確認する。
func TestPruneWithoutTimeshiftDir(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	started := e.clk.Now().Add(-5 * time.Hour)
	chunkID := id.New()
	require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
		ID: chunkID, ServiceID: grService(0), Path: chunkPath(grService(0), started), Size: 4, StartedAt: started, Now: started,
	}))
	_, err := e.q.CloseTimeshiftChunk(t.Context(), sqlc.CloseTimeshiftChunkParams{ID: chunkID, Size: 4, EndedAt: new(started.Add(5 * time.Minute))})
	require.NoError(t, err)

	store := kago.New(map[string]string{}, nil).WithDataDir(e.dataDir)
	pruned, err := timeshift.NewPruneWorker(e.pool, e.clk, store, slog.New(slog.DiscardHandler)).RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, pruned)
	assert.Len(t, chunks(t, e), 1)
}

// TestPruneClosesAbandonedChunks は、タイムシフトから外したチャンネルに、録る mikan のいない書きかけのチャンクと放送中のままの番組が
// 残っていたら、閉じてから消すことを確認する。担当の行のあるサービスは、mikan が書いているかもしれないので触らない (#1055)。
func TestPruneClosesAbandonedChunks(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	// 0 番目のサービスだけ設定する。2 番目のサービスは、設定はないが担当の行が残っている (neko が消す前)。
	e.configure(t, 0)
	now := e.clk.Now()
	for _, service := range []int{0, 2} {
		require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
			ID: id.New(), ServiceID: grService(service), Priority: timeshift.Priority, Now: now,
		}))
	}

	tests := []struct {
		name       string
		service    int
		startedAgo time.Duration
		noFile     bool
		kept       bool
	}{
		{name: "設定も担当の行もあるサービスの書きかけ", service: 0, startedAgo: 3 * time.Minute, noFile: false, kept: true},
		{name: "外したチャンネルの書きかけ", service: 1, startedAgo: 2 * time.Hour, noFile: false, kept: false},
		{name: "外したチャンネルのファイルのない書きかけ", service: 1, startedAgo: time.Hour, noFile: true, kept: false},
		{name: "担当の行の残るサービスの書きかけ", service: 2, startedAgo: 3 * time.Minute, noFile: false, kept: true},
	}
	ids := make([]uuid.UUID, len(tests))
	paths := make([]string, len(tests))
	for i, tt := range tests {
		ids[i] = id.New()
		started := now.Add(-tt.startedAgo)
		paths[i] = chunkPath(grService(tt.service), started)
		require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
			ID: ids[i], ServiceID: grService(tt.service), Path: paths[i], Size: 0, StartedAt: started, Now: started,
		}))
		if !tt.noFile {
			writeUnder(t, e.dir, paths[i])
			writeUnder(t, e.dataDir, ids[i].String()+"/index")
			// 最後に書き込んだのは、書き始めて 1 分後。
			written := started.Add(time.Minute)
			require.NoError(t, os.Chtimes(filepath.Join(e.dir, paths[i]), written, written))
		}
	}
	// 放送中のままの番組。外したチャンネルのものは閉じて消し、ほかは残す。
	for _, service := range []int{0, 1, 2} {
		_, err := e.pool.Exec(t.Context(), "INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'p', NULL)",
			grService(service), now.Add(-30*time.Minute))
		require.NoError(t, err)
	}

	pruned, err := timeshift.NewPruneWorker(e.pool, e.clk, e.store, slog.New(slog.DiscardHandler)).RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, pruned)

	rows := map[uuid.UUID]chunkRow{}
	for _, c := range chunks(t, e) {
		rows[c.id] = c
	}
	for i, tt := range tests {
		row, ok := rows[ids[i]]
		assert.Equal(t, tt.kept, ok, "%s: the row", tt.name)
		if ok {
			assert.Nil(t, row.endedAt, "%s: still open", tt.name)
		}
		if tt.noFile {
			continue
		}
		_, fileErr := os.Stat(filepath.Join(e.dir, paths[i]))
		_, indexErr := os.Stat(filepath.Join(e.dataDir, ids[i].String()))
		assert.Equal(t, tt.kept, fileErr == nil, "%s: the chunk file", tt.name)
		assert.Equal(t, tt.kept, indexErr == nil, "%s: the index directory", tt.name)
	}

	var left []int64
	require.NoError(t, e.pool.QueryRow(t.Context(),
		"SELECT coalesce(array_agg(service_id ORDER BY service_id), '{}') FROM timeshift_programs WHERE ended_at IS NULL").Scan(&left))
	assert.Equal(t, []int64{grService(0), grService(2)}, left, "the open program of the removed channel is closed and pruned")
	var total int
	require.NoError(t, e.pool.QueryRow(t.Context(), "SELECT count(*) FROM timeshift_programs").Scan(&total))
	assert.Equal(t, 2, total)
}

// TestPruneClosesAbandonedChunksOfConfiguredChannel は、タイムシフトの設定が残っていても、担当の行がなく、しばらく書き込みのない
// 書きかけのチャンクと放送中のままの番組を、落ちた mikan の担当を取ったときと同じく閉じることを確認する。
// 閉じないと、次に録り始めるまで、録れていない時間もバッファに含めてしまう (設計書 5.7)。保持時間の内なので、チャンクは消さない。
func TestPruneClosesAbandonedChunksOfConfiguredChannel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// writtenAgo は、最後に書き込んでからの時間。0 なら、ファイルがない。
		writtenAgo time.Duration
		assigned   bool
		// wantEndedAgo は、チャンクと番組を閉じる時刻。0 なら、閉じない。
		wantEndedAgo time.Duration
		wantSize     int64
	}{
		{name: "書き込みが途絶えていれば、最後に書き込んだ時刻で閉じる", writtenAgo: 3 * time.Minute, assigned: false, wantEndedAgo: 3 * time.Minute, wantSize: 4},
		{name: "ファイルがなければ、始まりの時刻で閉じる", writtenAgo: 0, assigned: false, wantEndedAgo: 5 * time.Minute, wantSize: 0},
		{name: "書き込んだばかりなら、mikan が閉じている途中かもしれないので触らない", writtenAgo: time.Minute, assigned: false, wantEndedAgo: 0, wantSize: 0},
		{name: "担当の行があれば触らない", writtenAgo: 3 * time.Minute, assigned: true, wantEndedAgo: 0, wantSize: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			e.configure(t, 0)
			now := e.clk.Now()
			if tt.assigned {
				require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
					ID: id.New(), ServiceID: grService(0), Priority: timeshift.Priority, Now: now,
				}))
			}
			started := now.Add(-5 * time.Minute)
			path := chunkPath(grService(0), started)
			require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
				ID: id.New(), ServiceID: grService(0), Path: path, Size: 0, StartedAt: started, Now: started,
			}))
			if tt.writtenAgo > 0 {
				writeUnder(t, e.dir, path)
				written := now.Add(-tt.writtenAgo)
				require.NoError(t, os.Chtimes(filepath.Join(e.dir, path), written, written))
			}
			_, err := e.pool.Exec(t.Context(), "INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'p', NULL)",
				grService(0), started)
			require.NoError(t, err)

			pruned, err := timeshift.NewPruneWorker(e.pool, e.clk, e.store, slog.New(slog.DiscardHandler)).RunOnce(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 0, pruned)

			rows, left := chunks(t, e), programs(t, e)
			require.Len(t, rows, 1)
			require.Len(t, left, 1)
			if tt.wantEndedAgo == 0 {
				assert.Nil(t, rows[0].endedAt)
				assert.Nil(t, left[0].endedAt)

				return
			}
			want := now.Add(-tt.wantEndedAgo)
			require.NotNil(t, rows[0].endedAt)
			assert.WithinDuration(t, want, *rows[0].endedAt, 0)
			assert.Equal(t, tt.wantSize, rows[0].size)
			require.NotNil(t, left[0].endedAt)
			assert.WithinDuration(t, want, *left[0].endedAt, 0)
		})
	}
}

// TestPruneKeepsProgramBetweenChunks は、担当の行も書きかけのチャンクもなくても、チャンクを書き終えたばかりなら、
// 放送中の番組を閉じないことを確認する。mikan がチャンクを区切って、次のチャンクを書き始めるまでの間かもしれない。
func TestPruneKeepsProgramBetweenChunks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endedAgo time.Duration
		wantOpen bool
	}{
		{name: "書き終えたばかり", endedAgo: time.Second, wantOpen: true},
		{name: "書き終えてから時間が経っている", endedAgo: 3 * time.Minute, wantOpen: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			e.configure(t, 0)
			now := e.clk.Now()
			started, ended := now.Add(-10*time.Minute), now.Add(-tt.endedAgo)
			chunkID := id.New()
			require.NoError(t, e.q.InsertTimeshiftChunk(t.Context(), sqlc.InsertTimeshiftChunkParams{
				ID: chunkID, ServiceID: grService(0), Path: chunkPath(grService(0), started), Size: 0, StartedAt: started, Now: started,
			}))
			_, err := e.q.CloseTimeshiftChunk(t.Context(), sqlc.CloseTimeshiftChunkParams{ID: chunkID, Size: 4, EndedAt: &ended})
			require.NoError(t, err)
			_, err = e.pool.Exec(t.Context(), "INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'p', NULL)",
				grService(0), started)
			require.NoError(t, err)

			_, err = timeshift.NewPruneWorker(e.pool, e.clk, e.store, slog.New(slog.DiscardHandler)).RunOnce(t.Context())
			require.NoError(t, err)
			left := programs(t, e)
			require.Len(t, left, 1)
			if tt.wantOpen {
				assert.Nil(t, left[0].endedAt)

				return
			}
			require.NotNil(t, left[0].endedAt)
			assert.WithinDuration(t, ended, *left[0].endedAt, 0)
		})
	}
}

// TestPruneProgramsOfServicesWithoutChunks は、チャンクの 1 つも残らない、外したチャンネルの終わった番組の行も消すことを確認する。
// 最後のチャンクを破棄したときに番組がまだ放送中だったり、番組の整理に一度失敗したりしても、行を残し続けない (#1055)。
func TestPruneProgramsOfServicesWithoutChunks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		ended   bool
		wantRow bool
	}{
		{name: "終わった番組の行は消す", ended: true, wantRow: false},
		{name: "放送中のままで、担当の行のあるサービスの行は残す", ended: false, wantRow: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newRecorderEnv(t)
			now := e.clk.Now()
			// 1 番目のサービスは、設定もチャンクもない。放送中のままの番組は、担当の行を残して、破棄のジョブに閉じさせない。
			require.NoError(t, e.q.InsertTimeshiftAssignment(t.Context(), sqlc.InsertTimeshiftAssignmentParams{
				ID: id.New(), ServiceID: grService(1), Priority: timeshift.Priority, Now: now,
			}))
			var ended *time.Time
			if tt.ended {
				ended = new(now.Add(-time.Hour))
			}
			_, err := e.pool.Exec(t.Context(), "INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 1, 'p', $3)",
				grService(1), now.Add(-2*time.Hour), ended)
			require.NoError(t, err)

			pruned, err := timeshift.NewPruneWorker(e.pool, e.clk, e.store, slog.New(slog.DiscardHandler)).RunOnce(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 0, pruned)
			assert.Equal(t, tt.wantRow, len(programs(t, e)) == 1)
		})
	}
}

// TestPruneKeepsPromotedChunks は、録画に昇格している番組の範囲と重なるチャンクは、保持時間を過ぎても、
// サービスをタイムシフトから外しても、書き込み終えるまで消さないことを確認する (#1057)。
func TestPruneKeepsPromotedChunks(t *testing.T) {
	t.Parallel()

	e := newRecorderEnv(t)
	ctx := t.Context()
	now := e.clk.Now()
	// 3 つのチャンクは、どれも保持時間を過ぎている。昇格している範囲は、2 つ目のチャンクの途中から 3 つ目のチャンクの途中まで。
	starts := []time.Time{now.Add(-5 * time.Hour), now.Add(-4 * time.Hour), now.Add(-3 * time.Hour)}
	ids := make([]uuid.UUID, 0, len(starts))
	for _, started := range starts {
		chunkID := id.New()
		ids = append(ids, chunkID)
		require.NoError(t, e.q.InsertTimeshiftChunk(ctx, sqlc.InsertTimeshiftChunkParams{
			ID: chunkID, ServiceID: grService(0), Path: chunkPath(grService(0), started), Size: 4, StartedAt: started, Now: started,
		}))
		_, err := e.q.CloseTimeshiftChunk(ctx, sqlc.CloseTimeshiftChunkParams{ID: chunkID, Size: 4, EndedAt: new(started.Add(time.Hour))})
		require.NoError(t, err)
		writeUnder(t, e.dir, chunkPath(grService(0), started))
	}
	recordingID := id.New()
	_, err := e.pool.Exec(ctx, `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, 'program', '', $3, $4, 'recording', $3, $5, $5)`, recordingID, grService(0), starts[1].Add(30*time.Minute), starts[2].Add(30*time.Minute), now)
	require.NoError(t, err)
	_, err = e.q.InsertTimeshiftPromotion(ctx, sqlc.InsertTimeshiftPromotionParams{
		RecordingID: recordingID, ServiceID: grService(0), FromAt: starts[1].Add(30 * time.Minute), ToAt: starts[2].Add(30 * time.Minute), CreatedBy: nil, Now: now,
	})
	require.NoError(t, err)

	worker := timeshift.NewPruneWorker(e.pool, e.clk, e.store, slog.New(slog.DiscardHandler))
	pruned, err := worker.RunOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned)
	rows := chunks(t, e)
	kept := make([]uuid.UUID, 0, len(rows))
	for _, c := range rows {
		kept = append(kept, c.id)
	}
	assert.Equal(t, ids[1:], kept)

	// 書き込み終えて昇格の行を消したら、次の回で消す。
	_, err = e.q.DeleteTimeshiftPromotion(ctx, recordingID)
	require.NoError(t, err)
	pruned, err = worker.RunOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, pruned)
	assert.Empty(t, chunks(t, e))
}

// TestPruneKeepsChunksPromotedAfterListing は、破棄のジョブが期限切れのチャンクの一覧を読んだ後に、そのチャンクを含む番組の
// 昇格がコミットされても、チャンクを消さないことを確認する (#2309、設計書 5.7)。
// 昇格をコミットする前で止めてから破棄のジョブを走らせ、破棄のジョブが終わるか、ロックを待つまで進めてから、昇格をコミットする。
func TestPruneKeepsChunksPromotedAfterListing(t *testing.T) {
	t.Parallel()

	e := newPromoteEnv(t)
	ctx := t.Context()
	root := t.TempDir()
	dir, dataDir := filepath.Join(root, "timeshift"), filepath.Join(root, "data")
	store := kago.New(map[string]string{}, nil).WithDataDir(dataDir).WithTimeshiftDir(dir)
	rows, err := e.pool.Query(ctx, `SELECT id, path FROM timeshift_chunks WHERE ended_at IS NOT NULL`)
	require.NoError(t, err)
	defer rows.Close()
	type chunkFile struct {
		id   uuid.UUID
		path string
	}
	closed := []chunkFile{}
	for rows.Next() {
		var c chunkFile
		require.NoError(t, rows.Scan(&c.id, &c.path))
		closed = append(closed, c)
	}
	require.NoError(t, rows.Err())
	require.Len(t, closed, 1)
	writeUnder(t, dir, closed[0].path)
	writeUnder(t, dataDir, closed[0].id.String()+"/index")

	gate := newGatedInserter()
	promoter := timeshift.NewPromoter(e.clk, audit.NewRecorder(e.clk), e.reservations, assign.FixedDefaults(domain.DefaultRecordingSettings()), gate)
	promoted := make(chan error, 1)
	go func() {
		_, err := promoter.Promote(ctx, e.pool, audit.User(e.userID), grService(0), time.Date(2026, 10, 10, 11, 30, 0, 0, time.UTC).Add(noticeDelay))
		promoted <- err
	}()
	waitUntil(t, func() bool { return len(gate.entered) == 1 })

	// 書きかけのチャンクは、mikan が録り続けているものとする。担当の行がなければ、破棄のジョブが閉じて消す。
	require.NoError(t, sqlc.New(e.pool).InsertTimeshiftAssignment(ctx, sqlc.InsertTimeshiftAssignmentParams{
		ID: id.New(), ServiceID: grService(0), Priority: timeshift.Priority, Now: e.clk.Now(),
	}))
	// 破棄のジョブは保持時間 (2 時間) を過ぎた後に走らせる。
	type pruneResult struct {
		pruned int
		err    error
	}
	pruned := make(chan pruneResult, 1)
	worker := timeshift.NewPruneWorker(e.pool, clocktest.NewFake(e.clk.Now().Add(3*time.Hour)), store, slog.New(slog.DiscardHandler))
	go func() {
		n, err := worker.RunOnce(ctx)
		pruned <- pruneResult{pruned: n, err: err}
	}()
	var waitErr error
	waitUntil(t, func() bool {
		if len(pruned) == 1 {
			return true
		}
		waiting, err := lockWaiters(ctx, e.pool)
		if err != nil {
			waitErr = err

			return true
		}

		return waiting >= 1
	})
	close(gate.release)
	require.NoError(t, waitErr)
	require.NoError(t, <-promoted)
	result := <-pruned
	require.NoError(t, result.err)
	assert.Equal(t, 0, result.pruned)

	var kept bool
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM timeshift_chunks WHERE id = $1)`, closed[0].id).Scan(&kept))
	assert.True(t, kept, "the row")
	_, err = os.Stat(filepath.Join(dir, closed[0].path))
	assert.NoError(t, err, "the chunk file")
}
