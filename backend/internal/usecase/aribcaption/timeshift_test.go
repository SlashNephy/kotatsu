package aribcaption_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/tstest"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
)

// chunkAt は、今から startedAgo 前に書き始めた、内容が data のタイムシフトのチャンク。
type chunkAt struct {
	startedAgo time.Duration
	// endedAgo は、今から何分前に書き終えたか。書いている途中なら nil。
	endedAgo *time.Duration
	// data が nil なら、ファイルがない。
	data []byte
}

// timeshift は、タイムシフトのディレクトリを設定し、サービスをタイムシフトで録るようにする。
func (f *fixture) timeshift(t *testing.T) *aribcaption.TimeshiftWorker {
	t.Helper()

	f.store = kago.New(map[string]string{}, nil).WithTimeshiftDir(f.dir)
	_, err := f.pool.Exec(t.Context(), "INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)", serviceID, f.clock.Now())
	require.NoError(t, err)

	return aribcaption.NewTimeshiftWorker(f.worker())
}

// chunk は、チャンクのファイルと行を作る。
func (f *fixture) chunk(t *testing.T, c chunkAt) uuid.UUID {
	t.Helper()

	chunkID, started := id.New(), f.clock.Now().Add(-c.startedAgo)
	path := filepath.Join(strconv.Itoa(serviceID), chunkID.String()+".m2ts")
	if c.data != nil {
		require.NoError(t, os.MkdirAll(filepath.Join(f.dir, strconv.Itoa(serviceID)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, path), c.data, 0o600))
	}
	var ended *time.Time
	if c.endedAgo != nil {
		ended = new(f.clock.Now().Add(-*c.endedAgo))
	}
	_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $5)`,
		chunkID, serviceID, path, len(c.data), started, ended)
	require.NoError(t, err)

	return chunkID
}

// timeshiftCues は、チャンクごとの字幕を返す。字幕のないチャンクは含まない。
func (f *fixture) timeshiftCues(t *testing.T) map[uuid.UUID][]aribcaption.Cue {
	t.Helper()

	chunks, err := aribcaption.TimeshiftCues(t.Context(), f.pool, nil)
	require.NoError(t, err)
	cues := map[uuid.UUID][]aribcaption.Cue{}
	for _, chunk := range chunks {
		cues[chunk.ChunkID] = chunk.Cues
	}

	return cues
}

// TestTimeshiftWorker は、書き終えたチャンクから字幕の文を 1 回だけ取り出し、チャンクの始まりからの時間で残すことを確認する (#3277)。
// 書いている途中のチャンクは取り出さない。ファイルのないチャンクと空のチャンクは、字幕がないものとして残し、次の回に読み直さない。
func TestTimeshiftWorker(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	worker := f.timeshift(t)
	closed := f.chunk(t, chunkAt{startedAgo: 20 * time.Minute, endedAgo: new(15 * time.Minute), data: captionSegment(100, 102)})
	f.chunk(t, chunkAt{startedAgo: 14 * time.Minute, endedAgo: new(10 * time.Minute), data: nil})
	f.chunk(t, chunkAt{startedAgo: 9 * time.Minute, endedAgo: new(8 * time.Minute), data: []byte{}})
	open := f.chunk(t, chunkAt{startedAgo: 2 * time.Minute, endedAgo: nil, data: captionSegment(100, 102)})

	extracted, err := worker.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 3, extracted)
	want := []aribcaption.Cue{{Start: 2 * time.Second, End: 7 * time.Second, Text: wantText}}
	assert.Equal(t, map[uuid.UUID][]aribcaption.Cue{closed: want}, f.timeshiftCues(t))

	extracted, err = worker.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Zero(t, extracted)

	// 書き終えれば取り出す。
	_, err = f.pool.Exec(t.Context(), "UPDATE timeshift_chunks SET ended_at = $1 WHERE id = $2", f.clock.Now(), open)
	require.NoError(t, err)
	extracted, err = worker.RunOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, extracted)
	assert.Equal(t, map[uuid.UUID][]aribcaption.Cue{closed: want, open: want}, f.timeshiftCues(t))

	// チャンクを破棄すると、字幕の文も消える。
	_, err = f.pool.Exec(t.Context(), "DELETE FROM timeshift_chunks WHERE id = $1", closed)
	require.NoError(t, err)
	assert.Equal(t, map[uuid.UUID][]aribcaption.Cue{open: want}, f.timeshiftCues(t))

	// タイムシフトから外したサービスの字幕は返さない。
	_, err = f.pool.Exec(t.Context(), "DELETE FROM timeshift_channels")
	require.NoError(t, err)
	assert.Empty(t, f.timeshiftCues(t))
}

// TestTimeshiftWorkerReadsAcrossChunks は、チャンクの境目の直後に出た字幕を、字幕管理が届く前でも取り出すことを確認する。
// 字幕管理は間を空けて繰り返し送られるので、チャンクだけを読むと、次に届くまでの字幕を読めない。前のチャンクに出た字幕は、重ねて残さない。
// 前のチャンクと続いていなければ (録るのが途切れた)、前のチャンクは使わない。
func TestTimeshiftWorkerReadsAcrossChunks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		gap  time.Duration
		want []aribcaption.Cue
	}{
		{name: "続いている", gap: 0, want: []aribcaption.Cue{{Start: 0, End: 4 * time.Second, Text: "あ"}, {Start: 6 * time.Second, End: 8 * time.Second, Text: "日本"}}},
		{name: "途切れた", gap: time.Second, want: []aribcaption.Cue{{Start: 6 * time.Second, End: 8 * time.Second, Text: "日本"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			worker := f.timeshift(t)
			f.chunk(t, chunkAt{startedAgo: 10 * time.Minute, endedAgo: new(5*time.Minute + tt.gap), data: captionSegment(100, 102)})
			next := tstest.NewStream(sid).Keyframe(200*sec).Statement(200*sec, []byte(clearScreen+hiraganaA)).Statement(204*sec, []byte(clearScreen))
			next.Management(205*sec).Statement(206*sec, []byte(clearScreen+nihon)).Statement(208*sec, []byte(clearScreen))
			chunkID := f.chunk(t, chunkAt{startedAgo: 5 * time.Minute, endedAgo: new(time.Duration(0)), data: next.Keyframe(210 * sec).Bytes()})

			_, err := worker.RunOnce(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.want, f.timeshiftCues(t)[chunkID])
		})
	}
}

// TestTimeshiftWorkerChunkBoundary は、境目の前後のパケットの並びによらず、字幕をチャンク 1 つだけのものとし、境目の直後の字幕を失わないことを確認する。
func TestTimeshiftWorkerChunkBoundary(t *testing.T) {
	t.Parallel()

	// previous は、字幕管理の後、字幕で終わる (最後のパケットが字幕文になる) チャンク。
	previous := tstest.NewStream(sid).Keyframe(100*sec).Management(101*sec).Statement(102*sec, []byte(clearScreen+nihon)).Bytes()
	// next は、始まりから 3 秒たって字幕が届くチャンク。
	next := tstest.NewStream(sid).Keyframe(200*sec).Statement(203*sec, []byte(clearScreen+hiraganaA)).Statement(207*sec, []byte(clearScreen)).Keyframe(210 * sec).Bytes()
	// early は、最初のパケットが字幕文で、I フレームより前に字幕が届くチャンク。チャンクは GOP の途中で区切る。
	early := tstest.NewStream(sid).Statement(199*sec, []byte(clearScreen+hiraganaA)).Tables().Keyframe(200*sec).Statement(204*sec, []byte(clearScreen)).Keyframe(210 * sec).Bytes()
	early = early[len(tstest.NewStream(sid).Bytes()):]
	tests := []struct {
		name           string
		previous, next []byte
		want           []aribcaption.Cue
	}{
		{name: "前のチャンクの最後のパケットが字幕", previous: previous, next: next, want: []aribcaption.Cue{{Start: 3 * time.Second, End: 7 * time.Second, Text: "あ"}}},
		{name: "最初のパケットが字幕", previous: previous, next: early, want: []aribcaption.Cue{{Start: 0, End: 4 * time.Second, Text: "あ"}}},
		{name: "前のチャンクがパケットの途中で終わる", previous: append(slices.Clone(previous), 0x47, 0x1F, 0xFF), next: early, want: []aribcaption.Cue{{Start: 0, End: 4 * time.Second, Text: "あ"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			worker := f.timeshift(t)
			f.chunk(t, chunkAt{startedAgo: 10 * time.Minute, endedAgo: new(5 * time.Minute), data: tt.previous})
			chunkID := f.chunk(t, chunkAt{startedAgo: 5 * time.Minute, endedAgo: new(time.Duration(0)), data: tt.next})

			_, err := worker.RunOnce(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.want, f.timeshiftCues(t)[chunkID])
		})
	}
}
