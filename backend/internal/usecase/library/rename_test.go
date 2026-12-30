package library_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// oldName は、付け直す前の録画ファイルの名前。split1 と split2 は、分かれた録画の付け直す前のセグメントの名前。
const (
	oldName = "古い名前.m2ts"
	split1  = "a1.m2ts"
	split2  = "a2.m2ts"
)

// TestRename は、今のテンプレートで付け直すと名前が変わる録画を計画し、ファイルと記録のパスを付け直し、
// 監査ログに残すことを確認する。分かれた録画の 2 つ目以降のセグメントには連番を付ける。
func TestRename(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 既定のテンプレートは {{.StartAt.Format "2006-01-02 1504"}} {{.ServiceName}} {{.Name}}。録画は 11:00 に始めた。
	const want1 = "2026-10-10 1100 こたつテスト1 録画.m2ts"
	split := f.segmented(t, time.Hour, false,
		segment{pool: poolID, path: oldName, exists: true}, segment{pool: poolID, path: "古い名前 (2).ts", exists: true})
	before, err := os.ReadDir(f.dataRoot)
	require.NoError(t, err)

	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	assert.Equal(t, split, plans[0].RecordingID)
	got := make([][2]string, 0, len(plans[0].Files))
	for _, file := range plans[0].Files {
		got = append(got, [2]string{file.From, file.To})
	}
	// インポートした録画の .ts のような拡張子は残す。
	assert.Equal(t, [][2]string{{oldName, want1}, {"古い名前 (2).ts", "2026-10-10 1100 こたつテスト1 録画 (2).ts"}}, got)

	require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))
	// 生成ファイルは、セグメントのファイルの ID で置くので、名前を変えても動かない。
	after, err := os.ReadDir(f.dataRoot)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	paths := []string{}
	rows, err := f.pool.Query(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1 ORDER BY started_at, kind", split)
	require.NoError(t, err)
	for rows.Next() {
		var p string
		require.NoError(t, rows.Scan(&p))
		paths = append(paths, p)
	}
	assert.Equal(t, []string{want1, "2026-10-10 1100 こたつテスト1 録画 (2).ts"}, paths)
	assert.Equal(t, []string{"recording.renamed"}, f.actions(t, split))

	// 付け直した後は、名前が変わらないので、計画に出てこない。
	plans, err = f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	assert.Empty(t, plans)
}

// TestRenameSkipsExternalFiles は、プールにあった TS をインポートしたファイル (external) は、Kotatsu が名前を付けたものではないので、
// 付け直さないことを確認する (#1734)。
func TestRenameSkipsExternalFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, completed, false)
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET external = true WHERE id = $1", f.segmentID)
	require.NoError(t, err)

	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	assert.Empty(t, plans)
}

// TestRenameMovesTranscodedFiles は、最初のセグメントを付け直すとき、その名前から作った名前の変換した MP4 も、
// 付け直した名前に合わせて移すことを確認する (#1720)。インポートした MP4 のような、ほかの名前のファイルは移さない。
// 移す先がふさがっていれば、変換した MP4 は移さず、セグメントだけを付け直す。
func TestRenameMovesTranscodedFiles(t *testing.T) {
	t.Parallel()

	const (
		want       = "2026-10-10 1100 こたつテスト1 録画.m2ts"
		transcoded = "古い名前.720p.mp4"
		moved      = "2026-10-10 1100 こたつテスト1 録画.720p.mp4"
		imported   = "古い名前.mp4"
	)
	tests := []struct {
		name  string
		taken bool
		want  []string
	}{
		{name: "moved", taken: false, want: []string{want, moved, imported}},
		{name: "kept when the new name is taken", taken: true, want: []string{want, transcoded, imported}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.segmentedAt(t, oldName)
			for _, other := range []string{transcoded, imported} {
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, other), []byte("mp4"), 0o600))
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
					VALUES ($1, $2, 'other', $3, $4, 3, $5, $5, $5)`, id.New(), recordingID, poolID, other, f.clock.Now())
				require.NoError(t, err)
			}
			if tt.taken {
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, moved), []byte("someone else's"), 0o600))
			}
			plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
			require.NoError(t, err)
			require.Len(t, plans, 1)
			got := make([][2]string, 0, len(plans[0].Files))
			for _, file := range plans[0].Files {
				got = append(got, [2]string{file.From, file.To})
			}
			assert.Equal(t, [][2]string{{oldName, want}, {transcoded, moved}}, got)

			require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))
			rows, err := f.pool.Query(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1 ORDER BY kind DESC, path", recordingID)
			require.NoError(t, err)
			paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, paths)
			for _, p := range tt.want {
				assert.FileExists(t, filepath.Join(f.dir, p))
			}
		})
	}
}

// TestRenameMovesTranscodedFileToTheSameFileWithAnotherName は、正規化だけが違う名前に付け直すとき、変換した MP4 の移す先が
// 自分自身として見つかっても、ふさがっているとみなさずに、記録を付け直すことを確認する (#1720、#1095)。
// 正規化を区別するファイルシステムでは、HFS+ の代わりに、ハードリンクを置く。
func TestRenameMovesTranscodedFileToTheSameFileWithAnotherName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	const (
		want       = "2026-10-10 1100 こたつテスト1 ガイド.m2ts"
		transcoded = "2026-10-10 1100 こたつテスト1 ガイド.720p.mp4"
	)
	nfd := norm.NFD.String(want)
	nfdTranscoded := norm.NFD.String(transcoded)
	recordingID := f.segmented(t, time.Hour, false, segment{pool: poolID, path: nfd, exists: true})
	_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET name = 'ガイド' WHERE id = $1", recordingID)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, nfdTranscoded), []byte("mp4"), 0o600))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'other', $3, $4, 3, $5, $5, $5)`, id.New(), recordingID, poolID, nfdTranscoded, f.clock.Now())
	require.NoError(t, err)
	for from, to := range map[string]string{nfd: want, nfdTranscoded: transcoded} {
		if _, err := os.Stat(filepath.Join(f.dir, to)); err != nil {
			require.NoError(t, os.Link(filepath.Join(f.dir, from), filepath.Join(f.dir, to)))
		}
	}

	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))
	rows, err := f.pool.Query(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1", recordingID)
	require.NoError(t, err)
	paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{want, transcoded}, paths)
}

// TestRenameSkipsJoining は、セグメントをつないでいる途中の録画は付け直さないことを確認する。
func TestRenameSkipsJoining(t *testing.T) {
	t.Parallel()

	for name, path := range map[string]string{
		"短い名前": oldName,
		"上限を超えるので切り詰める名前": "GR/" + strings.Repeat("あ", 81) + "a.m2ts",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			require.NoError(t, os.MkdirAll(filepath.Join(f.dir, "GR"), 0o755))
			f.segmented(t, time.Hour, false, segment{pool: poolID, path: path, exists: true})
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, segjoin.JoiningPath(path)), []byte("x"), 0o600))
			plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
			require.NoError(t, err)
			require.Len(t, plans, 1)

			require.ErrorIs(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]), library.ErrBusy)
			assert.FileExists(t, filepath.Join(f.dir, path))
		})
	}
}

// TestRenameSkipsWhileJoining は、セグメントをつないでいる間 (録画ごとのロックを持っている間) と、つないだ後、
// つないだファイルに置き換えるまでの間は、付け直さないことを確認する (#1721)。
// 最初のセグメントの名前が変わらず、2 つ目以降だけを移すときも、置き換えのジョブが消すはずの元のファイルを動かさない。
func TestRenameSkipsWhileJoining(t *testing.T) {
	t.Parallel()

	const first = "2026-10-10 1100 こたつテスト1 録画.m2ts"
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture, recordingID uuid.UUID)
	}{
		{
			name: "locked by the join",
			setup: func(t *testing.T, f *fixture, recordingID uuid.UUID) {
				t.Helper()

				conn, err := f.pool.Acquire(t.Context())
				require.NoError(t, err)
				t.Cleanup(conn.Release)
				_, err = conn.Exec(t.Context(), "SELECT pg_advisory_lock(hashtext('kotatsu.segjoin'), hashtext($1::text))", recordingID.String())
				require.NoError(t, err)
			},
		},
		{
			name: "waiting for the finalization",
			setup: func(t *testing.T, f *fixture, recordingID uuid.UUID) {
				t.Helper()

				args, err := json.Marshal(segjoin.FinalizeArgs{RecordingID: recordingID, FileID: id.New(), PoolID: poolID, Path: first, Removed: []segjoin.File{}})
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), "INSERT INTO river_job (kind, args, max_attempts, queue) VALUES ($1, $2, 25, 'media')",
					new(segjoin.FinalizeArgs).Kind(), args)
				require.NoError(t, err)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.segmentedAt(t, first, split2)
			tt.setup(t, f, recordingID)
			plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
			require.NoError(t, err)
			require.Len(t, plans, 1)
			require.Len(t, plans[0].Files, 1, "only the second segment moves")

			require.ErrorIs(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]), library.ErrBusy)
			assert.FileExists(t, filepath.Join(f.dir, split2))
		})
	}
}

// TestRenameAdvancesSequenceOnCollision は、移す先がふさがっているとき、分かれた録画の連番を (2) (2) のように重ねず、
// 次の番号に進めることを確認する。
func TestRenameAdvancesSequenceOnCollision(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	const taken = "2026-10-10 1100 こたつテスト1 録画.m2ts"
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, taken), []byte("other"), 0o600))
	f.segmented(t, time.Hour, false,
		segment{pool: poolID, path: split1, exists: true}, segment{pool: poolID, path: split2, exists: true})
	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)

	require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))
	for _, name := range []string{"2026-10-10 1100 こたつテスト1 録画 (2).m2ts", "2026-10-10 1100 こたつテスト1 録画 (3).m2ts"} {
		_, err := os.Stat(filepath.Join(f.dir, name))
		require.NoError(t, err, name)
	}
}

// TestPlanRenamesOfManyRecordings は、ファイルをまとめて読む件数より録画が多くても、録画ごとの計画が、自分のファイルだけから、
// 録画の新しい順、セグメントの始まりの順に並ぶことを確認する。ファイルのない録画は計画に出さない。
func TestPlanRenamesOfManyRecordings(t *testing.T) {
	t.Parallel()

	const recordings = 1205
	f := newFixture(t)
	batch := &pgx.Batch{}
	ids := make([]uuid.UUID, 0, recordings)
	// want は、録画ごとの、付け直すファイルの元のパスと移る先。録画の新しい順に作る。
	want := map[uuid.UUID][][2]string{}
	addFile := func(recordingID uuid.UUID, kind, path string, external bool, at time.Time) {
		batch.Queue(`INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, external, started_at, ended_at, created_at)
			VALUES ($1, $2, $3, $4, $5, 2, $6, $7, $7, $7)`, id.New(), recordingID, kind, poolID, path, external, at)
	}
	for i := range recordings {
		recordingID := id.New()
		ids = append(ids, recordingID)
		at := f.clock.Now().Add(-time.Duration(i+1) * time.Minute)
		batch.Queue(`INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
			VALUES ($1, $2, '録画', '', $3, $3, 'completed', $3, $3, $3)`, recordingID, serviceID, at)
		from := func(n int) string { return fmt.Sprintf("old/%d-%d.m2ts", i, n) }
		to := func(suffix string) string {
			return at.Format("2006-01-02 1504") + " こたつテスト1 録画" + suffix
		}
		switch i % 5 {
		case 0: // ファイルのない録画。
		case 1:
			addFile(recordingID, "segment", from(1), false, at)
			want[recordingID] = [][2]string{{from(1), to(".m2ts")}}
		case 2: // 分かれた録画。始まりと逆の順に書く。
			for n := 3; n >= 1; n-- {
				addFile(recordingID, "segment", from(n), false, at.Add(time.Duration(n)*time.Second))
			}
			want[recordingID] = [][2]string{{from(1), to(".m2ts")}, {from(2), to(" (2).m2ts")}, {from(3), to(" (3).m2ts")}}
		case 3: // プールにあった TS をインポートしたファイルは、付け直さない。
			addFile(recordingID, "segment", from(1), true, at)
			addFile(recordingID, "segment", from(2), false, at.Add(time.Second))
			want[recordingID] = [][2]string{{from(2), to(".m2ts")}}
		case 4: // 変換した MP4 のある録画。
			addFile(recordingID, "segment", from(1), false, at)
			addFile(recordingID, "other", fmt.Sprintf("old/%d-1.720p.mp4", i), false, at)
			want[recordingID] = [][2]string{{from(1), to(".m2ts")}, {fmt.Sprintf("old/%d-1.720p.mp4", i), to(".720p.mp4")}}
		}
	}
	require.NoError(t, f.pool.SendBatch(t.Context(), batch).Close())
	// 最も古い分かれた録画の移る先を、ほかのファイルでふさぐ。連番を 1 つずつ進める。
	const collided = recordings - 3
	require.Equal(t, 2, collided%5)
	base := strings.TrimSuffix(want[ids[collided]][0][1], ".m2ts")
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, base+".m2ts"), []byte("other"), 0o600))
	for i := range want[ids[collided]] {
		want[ids[collided]][i][1] = fmt.Sprintf("%s (%d).m2ts", base, i+2)
	}
	// 選ぶ録画は古い順に渡す。
	some := []uuid.UUID{}
	for i := recordings - 1; i >= 0; i -= 7 {
		some = append(some, ids[i])
	}
	newestFirst := slices.Clone(some)
	slices.Reverse(newestFirst)

	tests := []struct {
		name string
		ids  []uuid.UUID
		// targets は、計画を求める録画。新しい順に並ぶ。
		targets []uuid.UUID
	}{
		{name: "すべての録画", ids: nil, targets: ids},
		{name: "選んだ録画だけ", ids: some, targets: newestFirst},
		{name: "選んだ録画がない", ids: []uuid.UUID{}, targets: []uuid.UUID{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			plans, err := f.library.PlanRenames(t.Context(), f.pool, tt.ids, time.UTC)
			require.NoError(t, err)
			type plan struct {
				recordingID uuid.UUID
				files       [][2]string
			}
			got := make([]plan, 0, len(plans))
			for _, p := range plans {
				files := make([][2]string, 0, len(p.Files))
				for _, file := range p.Files {
					files = append(files, [2]string{file.From, file.To})
				}
				got = append(got, plan{recordingID: p.RecordingID, files: files})
			}
			wantPlans := []plan{}
			for _, recordingID := range tt.targets {
				if files, ok := want[recordingID]; ok {
					wantPlans = append(wantPlans, plan{recordingID: recordingID, files: files})
				}
			}
			assert.Equal(t, wantPlans, got)
		})
	}
}

// TestRenameToTheSameFileWithAnotherName は、大文字と小文字や正規化だけが違う名前に付け直すとき、移す先が自分自身として見つかっても、
// ふさがっているとみなして連番を付けないことを確認する (#1095)。正規化を区別するファイルシステムでは、HFS+ の代わりに、ハードリンクを置く。
func TestRenameToTheSameFileWithAnotherName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 濁点を含む名前は、NFD にすると変わる。
	const want = "2026-10-10 1100 こたつテスト1 ガイド.m2ts"
	// 記録は NFD の名前で、同じファイルが NFC の名前でも見つかる。
	nfd := norm.NFD.String(want)
	require.NotEqual(t, want, nfd)
	recordingID := f.segmented(t, time.Hour, false, segment{pool: poolID, path: nfd, exists: true})
	_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET name = 'ガイド' WHERE id = $1", recordingID)
	require.NoError(t, err)
	// 正規化を区別しないファイルシステムでは、NFC の名前で、すでに同じファイルが見つかる。
	if _, err := os.Stat(filepath.Join(f.dir, want)); err != nil {
		require.NoError(t, os.Link(filepath.Join(f.dir, nfd), filepath.Join(f.dir, want)))
	}

	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.Len(t, plans[0].Files, 1)
	assert.Equal(t, want, plans[0].Files[0].To, "no sequence number is added")

	require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))
	var path string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1", recordingID).Scan(&path))
	assert.Equal(t, want, path)
}

// TestRenameSettles は、付け直しを最後まで実行した後は、計画に何も出てこないことを確認する。
// ほかの録画が名前をふさいでいて連番が付いた録画は、付け直しても名前が変わらないので、計画に出さない。
// 付け直した後は、DB の記録のパスにファイルがあり、プールのファイルの数は変わらない。
func TestRenameSettles(t *testing.T) {
	t.Parallel()

	// 既定のテンプレートで、録画は 11:00 に始めた。
	const (
		base  = "2026-10-10 1100 こたつテスト1 録画.m2ts"
		base2 = "2026-10-10 1100 こたつテスト1 録画 (2).m2ts"
		base3 = "2026-10-10 1100 こたつテスト1 録画 (3).m2ts"
		// monthly は、年月ごとのディレクトリに分けるテンプレート。
		monthly  = `{{.StartAt.Format "2006-01"}}/{{.Name}}`
		october  = "2026-10/録画.m2ts"
		october2 = "2026-10/録画 (2).m2ts"
	)
	tests := []struct {
		name     string
		template string
		// others は、DB に記録のない、ほかの録画のファイル。
		others []string
		// recordings は、録画ごとのセグメントのパス。
		recordings [][]string
		// wantPlanned は、最初の計画に出てくるファイルと、その移る先。
		wantPlanned map[string]string
		// want は、付け直した後の、録画ごとのセグメントのパス。
		want [][]string
		// wantGone は、付け直した後に消えているディレクトリ。
		wantGone []string
	}{
		{
			name:        "テンプレートどおりの名前の録画は、計画に出さない",
			recordings:  [][]string{{base}},
			wantPlanned: map[string]string{},
			want:        [][]string{{base}},
		},
		{
			name:        "ほかの録画がふさいでいて連番が付いた録画は、計画に出さない",
			others:      []string{base},
			recordings:  [][]string{{base2}},
			wantPlanned: map[string]string{},
			want:        [][]string{{base2}},
		},
		{
			name:        "手前の連番がほかの録画で埋まっていれば、連番の付いた録画は計画に出さない",
			others:      []string{base, base2},
			recordings:  [][]string{{base3}},
			wantPlanned: map[string]string{},
			want:        [][]string{{base3}},
		},
		{
			name:        "手前の名前が空いていれば、連番の付いた録画を付け直す",
			recordings:  [][]string{{base2}},
			wantPlanned: map[string]string{base2: base},
			want:        [][]string{{base}},
		},
		{
			name:        "飛ばした連番は詰める",
			others:      []string{base},
			recordings:  [][]string{{base3}},
			wantPlanned: map[string]string{base3: base2},
			want:        [][]string{{base2}},
		},
		{
			name:       "同じ名前になる録画が 3 つあれば、連番を付けて付け直し、その後は計画に出さない",
			recordings: [][]string{{"a.m2ts"}, {"b.m2ts"}, {"c.m2ts"}},
			// 計画は録画ごとに求めるので、ほかの録画が移る先は計画に織り込まない。付け直すときに連番を進める。
			wantPlanned: map[string]string{"a.m2ts": base, "b.m2ts": base, "c.m2ts": base},
			want:        [][]string{{base}, {base2}, {base3}},
		},
		{
			name:        "ふさがれた名前に付け直した分かれた録画は、その後は計画に出さない",
			others:      []string{base},
			recordings:  [][]string{{split1, split2}},
			wantPlanned: map[string]string{split1: base2, split2: base3},
			want:        [][]string{{base2, base3}},
		},
		{
			name:        "今の整え方で使えない文字を含む名前は、付け直す",
			recordings:  [][]string{{"古い:名前.m2ts"}},
			wantPlanned: map[string]string{"古い:名前.m2ts": base},
			want:        [][]string{{base}},
		},
		{
			name:        "テンプレートの / でディレクトリを作り、空になった元のディレクトリを消す",
			template:    monthly,
			recordings:  [][]string{{"old/sub/a.m2ts"}},
			wantPlanned: map[string]string{"old/sub/a.m2ts": october},
			want:        [][]string{{october}},
			wantGone:    []string{"old"},
		},
		{
			name:        "連番が付いていても、ディレクトリが違えば付け直す",
			template:    monthly,
			others:      []string{october},
			recordings:  [][]string{{"2026-09/録画 (2).m2ts"}},
			wantPlanned: map[string]string{"2026-09/録画 (2).m2ts": october2},
			want:        [][]string{{october2}},
			wantGone:    []string{"2026-09"},
		},
		{
			name:        "年月ごとのディレクトリでふさがれて連番が付いた録画は、計画に出さない",
			template:    monthly,
			others:      []string{october},
			recordings:  [][]string{{october2}},
			wantPlanned: map[string]string{},
			want:        [][]string{{october2}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			if tt.template != "" {
				f.setTemplate(t, tt.template)
			}
			for _, other := range tt.others {
				require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(f.dir, other)), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, other), []byte("other"), 0o600))
			}
			ids := make([]uuid.UUID, 0, len(tt.recordings))
			for _, paths := range tt.recordings {
				ids = append(ids, f.segmentedAt(t, paths...))
			}
			before := f.poolFiles(t)

			plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
			require.NoError(t, err)
			planned := map[string]string{}
			for _, plan := range plans {
				for _, file := range plan.Files {
					planned[file.From] = file.To
				}
			}
			assert.Equal(t, tt.wantPlanned, planned)

			for _, plan := range plans {
				require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plan))
			}
			got := make([][]string, 0, len(ids))
			for _, recordingID := range ids {
				got = append(got, f.segmentPaths(t, recordingID))
			}
			assert.ElementsMatch(t, tt.want, got)
			assert.Len(t, f.poolFiles(t), len(before), "no file is lost")
			for _, dir := range tt.wantGone {
				_, err := os.Stat(filepath.Join(f.dir, dir))
				require.ErrorIs(t, err, fs.ErrNotExist, dir)
			}

			// 付け直した後は、もう一度探しても何も出てこない。
			plans, err = f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
			require.NoError(t, err)
			assert.Empty(t, plans)
		})
	}
}

// setTemplate は、全体の録画設定のファイル名のテンプレートを template にする。
func (f *fixture) setTemplate(t *testing.T, template string) {
	t.Helper()

	_, err := settings.NewStore(f.clock, audit.NewRecorder(f.clock)).Update(t.Context(), f.pool, audit.User(f.userID),
		&settings.Changes{Recording: &domain.RecordingOverrides{FileNameTemplate: &template}})
	require.NoError(t, err)
}

// segmentedAt は、1 時間前に始めた、セグメントのファイルが paths にある録画を作る。
func (f *fixture) segmentedAt(t *testing.T, paths ...string) uuid.UUID {
	t.Helper()

	segments := make([]segment, 0, len(paths))
	for _, p := range paths {
		segments = append(segments, segment{pool: poolID, path: p, exists: true})
	}

	return f.segmented(t, time.Hour, false, segments...)
}

// segmentPaths は、録画 recordingID のセグメントのパスを、始まりの順に返す。記録のパスにファイルがあることも確認する。
func (f *fixture) segmentPaths(t *testing.T, recordingID uuid.UUID) []string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1 AND kind = 'segment' ORDER BY started_at",
		recordingID)
	require.NoError(t, err)
	paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	for _, p := range paths {
		_, err := os.Stat(filepath.Join(f.dir, p))
		require.NoError(t, err, "the recorded path %s exists", p)
	}

	return paths
}

// poolFiles は、プールにあるファイルの相対パスを返す。
func (f *fixture) poolFiles(t *testing.T) []string {
	t.Helper()

	files := []string{}
	require.NoError(t, filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(f.dir, p)
		files = append(files, rel)

		return err
	}))

	return files
}

// TestRenameUndoesToUnsanitizedName は、付け直しの途中で失敗したとき、先に移したファイルを、
// 今の整え方で使えない文字を含む元の名前にも戻し、記録と合わせることを確認する (#917)。
func TestRenameUndoesToUnsanitizedName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	const unsanitized = "古い:名前.m2ts"
	// 2 つ目のセグメントのファイルがないので、1 つ目を移した後に失敗する。
	recordingID := f.segmented(t, time.Hour, false,
		segment{pool: poolID, path: unsanitized, exists: true}, segment{pool: poolID, path: "missing.m2ts", exists: false})
	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.Len(t, plans[0].Files, 2)

	require.Error(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))

	assert.Equal(t, []string{unsanitized, "missing.m2ts"}, f.segmentPathsUnchecked(t, recordingID))
	_, err = os.Stat(filepath.Join(f.dir, unsanitized))
	require.NoError(t, err, "the moved file is restored to the unsanitized name")
	assert.Equal(t, []string{unsanitized}, f.poolFiles(t))
	assert.Empty(t, f.actions(t, recordingID))
}

// segmentPathsUnchecked は、segmentPaths と同じく記録のパスを返すが、ファイルがあるかは確認しない。
func (f *fixture) segmentPathsUnchecked(t *testing.T, recordingID uuid.UUID) []string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1 AND kind = 'segment' ORDER BY started_at",
		recordingID)
	require.NoError(t, err)
	paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return paths
}

// TestRenameWhenCommitResponseIsLost は、付け直しのコミットの直後に接続が切れても、ファイルと記録のパスが食い違わないことを確認する (#2968)。
func TestRenameWhenCommitResponseIsLost(t *testing.T) {
	t.Parallel()

	const before = "古い名前.m2ts"
	for name, delivered := range map[string]bool{"確定していれば、付け直したことにする": true, "確定していなければ、元の名前に戻す": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.segmented(t, time.Hour, false, segment{pool: poolID, path: before, exists: true})
			plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
			require.NoError(t, err)
			require.Len(t, plans, 1)
			lossy := databasetest.NewLostCommit(t, f.pool, "name: SetRecordingFilePath ", delivered)

			err = f.library.Rename(t.Context(), lossy.Pool, audit.User(f.userID), plans[0])
			require.True(t, lossy.Lost())
			// segmentPaths は、記録のパスにファイルがあることも確認する。
			paths := f.segmentPaths(t, recordingID)
			assert.Equal(t, paths, f.poolFiles(t))
			if delivered {
				require.NoError(t, err)
				assert.NotEqual(t, []string{before}, paths)

				return
			}
			require.Error(t, err)
			assert.Equal(t, []string{before}, paths)
		})
	}
}

// crashHook は、ファイルを移した後、記録を書いたトランザクションを確定する前に、プロセスが落ちたことにする。
type crashHook struct{}

var _ library.RenamedHook = new(crashHook)

func (crashHook) OnRenamed(context.Context, pgx.Tx, uuid.UUID) error {
	panic("crashed")
}

// TestRenameSurvivesCrash は、付け直しを確定する前にプロセスが落ちても、記録のパスにファイルが残り、
// 見つからない録画として片付けの対象にならず、もう一度付け直せることを確認する。
func TestRenameSurvivesCrash(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	before := []string{"古い名前/1.m2ts", "古い名前/2.m2ts"}
	recordingID := f.segmented(t, time.Hour, false,
		segment{pool: poolID, path: before[0], exists: true}, segment{pool: poolID, path: before[1], exists: true})
	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)

	require.PanicsWithValue(t, "crashed", func() {
		_ = f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0], crashHook{})
	})

	// segmentPaths は、記録のパスにファイルがあることも確認する。
	assert.Equal(t, before, f.segmentPaths(t, recordingID))
	missing, err := f.library.FindMissing(t.Context(), f.pool)
	require.NoError(t, err)
	assert.Empty(t, missing)

	require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))
	after := f.segmentPaths(t, recordingID)
	assert.NotEqual(t, before, after)
	assert.ElementsMatch(t, after, f.poolFiles(t), "the old names are removed")
	assert.NoDirExists(t, filepath.Join(f.dir, "古い名前"))
}

// occupyHook は、移した後の元の名前 path に、別のファイルを置いてから失敗する。
type occupyHook struct {
	path string
}

var _ library.RenamedHook = new(occupyHook)

func (h occupyHook) OnRenamed(context.Context, pgx.Tx, uuid.UUID) error {
	if err := os.WriteFile(h.path, []byte("other"), 0o600); err != nil {
		return err
	}

	return errors.New("failed after the files were moved")
}

// TestRenameRecordsUnrestoredPath は、元の名前を別のファイルにふさがれて戻せなければ、記録を、録画のファイルがある移した先に
// 合わせることを確認する (#917)。ハードリンクを作れず、すぐに名前を変えるものとして、ディレクトリを録画のファイルの代わりに置く。
func TestRenameRecordsUnrestoredPath(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.segmented(t, time.Hour, false, segment{pool: poolID, path: oldName, exists: false})
	occupied := filepath.Join(f.dir, oldName)
	require.NoError(t, os.Mkdir(occupied, 0o755))
	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)

	require.Error(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0], occupyHook{path: occupied}))

	paths := f.segmentPathsUnchecked(t, recordingID)
	require.Len(t, paths, 1)
	assert.NotEqual(t, oldName, paths[0])
	assert.DirExists(t, filepath.Join(f.dir, paths[0]))
}

// recordOther は、録画 recordingID の変換した MP4 などを記録する。大きさは 3 とする。
func (f *fixture) recordOther(t *testing.T, recordingID uuid.UUID, path string) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'other', $3, $4, 3, $5, $5, $5)`, id.New(), recordingID, poolID, path, f.clock.Now())
	require.NoError(t, err)
}

// TestRenameCheck は、名前を変えた後、記録を書き換える前に付け直しが止まった録画で、記録を移した先のファイルに合わせることと、
// ほかの録画のファイルや、大きさの違うファイルには合わせないことを確認する (#3035)。
func TestRenameCheck(t *testing.T) {
	t.Parallel()

	const (
		first      = "2026-10-10 1100 こたつテスト1 録画.m2ts"
		second     = "2026-10-10 1100 こたつテスト1 録画 (2).m2ts"
		firstMP4   = "2026-10-10 1100 こたつテスト1 録画.720p.mp4"
		secondMP4  = "2026-10-10 1100 こたつテスト1 録画 (2).720p.mp4"
		transcoded = "古い名前.720p.mp4"
		mp4        = "mp4"
	)
	tests := []struct {
		name string
		// files は、付け直しが止まった後に、プールにあるファイルと内容。
		files map[string]string
		// owned は、ほかの録画が使っているファイル。
		owned string
		// want は、確認した後の記録のパス。
		want []string
	}{
		{name: "移した先のセグメントと変換した MP4 に合わせる", files: map[string]string{first: "ts", firstMP4: mp4}, owned: "", want: []string{first, firstMP4}},
		{
			name: "連番の付いた名前に移していても合わせる", files: map[string]string{first: "ts", second: "ts", secondMP4: mp4}, owned: first,
			want: []string{second, secondMP4},
		},
		{
			name: "記録のパスにファイルがあれば変えない", files: map[string]string{oldName: "ts", transcoded: mp4, first: "ts"}, owned: "",
			want: []string{oldName, transcoded},
		},
		{name: "ほかの録画のファイルには合わせない", files: map[string]string{first: "ts"}, owned: first, want: []string{oldName, transcoded}},
		{name: "大きさの違うファイルには合わせない", files: map[string]string{first: "tsts"}, owned: "", want: []string{oldName, transcoded}},
		{name: "どこにもなければ変えない", files: map[string]string{}, owned: "", want: []string{oldName, transcoded}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.segmentedAt(t, oldName)
			f.recordOther(t, recordingID, transcoded)
			plans, err := f.library.PlanRenames(t.Context(), f.pool, []uuid.UUID{recordingID}, time.UTC)
			require.NoError(t, err)
			require.Len(t, plans, 1)
			require.NoError(t, os.Remove(filepath.Join(f.dir, oldName)))
			for file, content := range tt.files {
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, file), []byte(content), 0o600))
			}
			if tt.owned != "" {
				f.segmented(t, time.Hour, false, segment{pool: poolID, path: tt.owned, exists: false})
			}
			before := f.poolFiles(t)

			require.NoError(t, f.checkRename(t, plans[0]))

			assert.Equal(t, tt.want, f.recordedPaths(t, recordingID))
			assert.Equal(t, before, f.poolFiles(t), "no file is moved")
		})
	}
}

// TestRenameCheckAfterRename は、付け直しが成功した録画と、その後で消した録画では、確認するジョブが何も変えないことを確認する。
func TestRenameCheckAfterRename(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.segmentedAt(t, oldName)
	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.NoError(t, f.library.Rename(t.Context(), f.pool, audit.User(f.userID), plans[0]))
	renamed := f.recordedPaths(t, recordingID)

	require.NoError(t, f.checkRename(t, plans[0]))
	assert.Equal(t, renamed, f.recordedPaths(t, recordingID))

	require.NoError(t, f.library.Delete(t.Context(), f.pool, audit.User(f.userID), recordingID, "test"))
	require.NoError(t, f.checkRename(t, plans[0]))
}

// TestRenameCheckAdoptsTranscodedAfterSegment は、セグメントの記録だけが先に移した先になっていても、変換した MP4 の記録を合わせ、
// 付け直したことを通知することを確認する。元に戻せなかったファイルは 1 つずつ記録するので、途中で止まるとこの状態になる (#3035)。
func TestRenameCheckAdoptsTranscodedAfterSegment(t *testing.T) {
	t.Parallel()

	const (
		renamed    = "2026-10-10 1100 こたつテスト1 録画.m2ts"
		renamedMP4 = "2026-10-10 1100 こたつテスト1 録画.720p.mp4"
		transcoded = "古い名前.720p.mp4"
	)
	f := newFixture(t)
	recordingID := f.segmentedAt(t, oldName)
	f.recordOther(t, recordingID, transcoded)
	plans, err := f.library.PlanRenames(t.Context(), f.pool, []uuid.UUID{recordingID}, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.NoError(t, os.Rename(filepath.Join(f.dir, oldName), filepath.Join(f.dir, renamed)))
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, renamedMP4), []byte("mp4"), 0o600))
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET path = $1 WHERE path = $2", renamed, oldName)
	require.NoError(t, err)

	hook := new(countHook)
	require.NoError(t, f.checkRename(t, plans[0], hook))
	assert.Equal(t, []string{renamed, renamedMP4}, f.recordedPaths(t, recordingID))
	assert.Equal(t, 1, hook.calls)

	require.NoError(t, f.checkRename(t, plans[0], hook))
	assert.Equal(t, 1, hook.calls, "nothing is left to match")
}

// countHook は、付け直したことを受け取った回数を数える。
type countHook struct{ calls int }

func (h *countHook) OnRenamed(context.Context, pgx.Tx, uuid.UUID) error {
	h.calls++

	return nil
}

// TestRenameCheckWaitsForMount は、プールのディレクトリが見えない間は、確認を終わらせずに待つことを確認する。
func TestRenameCheckWaitsForMount(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.segmentedAt(t, oldName)
	plans, err := f.library.PlanRenames(t.Context(), f.pool, nil, time.UTC)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.NoError(t, os.RemoveAll(f.dir))

	var snooze *rivertype.JobSnoozeError
	require.ErrorAs(t, f.checkRename(t, plans[0]), &snooze)
	assert.Equal(t, []string{oldName}, f.recordedPaths(t, recordingID))
}

// checkRename は、計画 plan の付け直しを確認するジョブを 1 回動かす。引数は、DB に保存したときと同じく JSON を通す。
func (f *fixture) checkRename(t *testing.T, plan *library.RenamePlan, hooks ...library.RenamedHook) error {
	t.Helper()

	encoded, err := json.Marshal(library.RenameCheckArgs{RecordingID: plan.RecordingID, Files: plan.Files})
	require.NoError(t, err)
	args := library.RenameCheckArgs{RecordingID: uuid.Nil(), Files: []*library.RenameFile{}}
	require.NoError(t, json.Unmarshal(encoded, &args))
	worker := library.NewRenameCheckWorker(f.pool, kago.New(map[string]string{poolID: f.dir}, nil), slog.New(slog.DiscardHandler), hooks...)

	return worker.Work(t.Context(), &river.Job[library.RenameCheckArgs]{JobRow: new(rivertype.JobRow), Args: args})
}

// recordedPaths は、録画 recordingID のファイルの記録のパスを、セグメント、その他のファイルの順に返す。
func (f *fixture) recordedPaths(t *testing.T, recordingID uuid.UUID) []string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1 ORDER BY kind DESC", recordingID)
	require.NoError(t, err)
	paths, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return paths
}
