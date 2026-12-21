package unknowndrcs_test

import (
	"log/slog"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/unknowndrcs"
)

func newDB(t *testing.T) *pgxpool.Pool {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))

	return pool
}

// glyph は、4 画素四方の 2 階調の外字 (2 バイト) を作る。
func glyph(t *testing.T, a, b byte) unknowndrcs.Glyph {
	t.Helper()

	g, err := unknowndrcs.NewGlyph(4, 4, 2, []byte{a, b})
	require.NoError(t, err)

	return *g
}

func md5s(collected []*unknowndrcs.Collected) []string {
	result := make([]string, 0, len(collected))
	for _, c := range collected {
		result = append(result, c.MD5)
	}

	return result
}

// TestNewGlyph は、画面が送った外字の大きさ、階調の数、画素の並びの長さを検査し、MD5 をサーバーで求めることを確認する。
func TestNewGlyph(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		width, height, depth int
		pattern              []byte
		wantErr              bool
	}{
		{name: "2 階調", width: 4, height: 4, depth: 2, pattern: []byte{0xF0, 0x0F}},
		{name: "4 階調", width: 4, height: 2, depth: 4, pattern: []byte{0x12, 0x34}},
		{name: "端数のバイトがある", width: 3, height: 3, depth: 2, pattern: []byte{0xAB, 0x80}},
		{name: "端数のバイトを除いた (aribb24.js の持ち方)", width: 3, height: 3, depth: 2, pattern: []byte{0xAB}},
		{name: "画素の並びが短い", width: 4, height: 4, depth: 2, pattern: []byte{0xF0}, wantErr: true},
		{name: "画素の並びが長い", width: 4, height: 4, depth: 2, pattern: []byte{0xF0, 0x0F, 0x00}, wantErr: true},
		{name: "大きすぎる", width: 65, height: 1, depth: 2, pattern: make([]byte, 9), wantErr: true},
		{name: "幅がない", width: 0, height: 4, depth: 2, pattern: []byte{}, wantErr: true},
		{name: "階調の数が 3", width: 4, height: 4, depth: 3, pattern: make([]byte, 4), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := unknowndrcs.NewGlyph(tt.width, tt.height, tt.depth, tt.pattern)
			if tt.wantErr {
				require.ErrorIs(t, err, unknowndrcs.ErrInvalidGlyph)

				return
			}
			require.NoError(t, err)
			assert.Regexp(t, `^[0-9a-f]{32}$`, got.MD5)
		})
	}
	// MD5 は、aribb24.js と同じく、端数のバイトを除いて取る (字幕の文の取り出しのテストと同じ値)。
	unaligned, err := unknowndrcs.NewGlyph(3, 3, 2, []byte{0xAB, 0x80})
	require.NoError(t, err)
	assert.Equal(t, "2408ad11f9eb830da749e2a36a29eff7", unaligned.MD5)
	trimmed, err := unknowndrcs.NewGlyph(3, 3, 2, []byte{0xAB})
	require.NoError(t, err)
	assert.Equal(t, unaligned.MD5, trimmed.MD5, "the trimmed pattern has the same MD5")
}

// TestRecordAndList は、置き換えられなかった外字を集め、出た回数を数え、置き換えのテーブルで置き換えられるようになったものと、
// 登録したものを一覧から除くことを確認する。
func TestRecordAndList(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	a, b, c := glyph(t, 0x00, 0x01), glyph(t, 0x00, 0x02), glyph(t, 0x00, 0x03)
	replacements := map[string]string{b.MD5: "★"}

	require.NoError(t, unknowndrcs.Record(t.Context(), db, []unknowndrcs.Glyph{a, b}, nil, replacements, now))
	require.NoError(t, unknowndrcs.Record(t.Context(), db, []unknowndrcs.Glyph{a, c}, nil, replacements, now.Add(time.Minute)))
	collected, err := unknowndrcs.List(t.Context(), db, replacements)
	require.NoError(t, err)
	assert.Equal(t, []string{a.MD5, c.MD5}, md5s(collected), "a glyph in the table is not collected; the more frequent comes first")
	assert.Equal(t, int64(2), collected[0].Occurrences)
	assert.Equal(t, now, collected[0].FirstSeenAt.UTC())
	assert.Equal(t, now.Add(time.Minute), collected[0].LastSeenAt.UTC())
	assert.Equal(t, []byte{0x00, 0x01}, collected[0].Pattern)

	// 集めた後にテーブルで置き換えられるようになった外字は、一覧に出さない。
	collected, err = unknowndrcs.List(t.Context(), db, map[string]string{c.MD5: "◆"})
	require.NoError(t, err)
	assert.Equal(t, []string{a.MD5}, md5s(collected))

	// 登録した外字は消す。
	require.NoError(t, unknowndrcs.Forget(t.Context(), db, []string{a.MD5}))
	collected, err = unknowndrcs.List(t.Context(), db, map[string]string{})
	require.NoError(t, err)
	assert.Equal(t, []string{c.MD5}, md5s(collected))
}

// TestRecordSkipsInvalidAndDuplicates は、字幕の文の取り出しで読んだ外字のうち、決まりに合わないものを集めず、同じ外字は 1 回と数えることを
// 確認する。
func TestRecordSkipsInvalidAndDuplicates(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	ok := glyph(t, 0x00, 0x01)
	glyphs := []unknowndrcs.Glyph{
		ok, ok,
		// 16 階調の外字と、幅のない外字は集めない。
		{MD5: "00000000000000000000000000000001", Width: 4, Height: 4, Depth: 16, Pattern: make([]byte, 8)},
		{MD5: "00000000000000000000000000000002", Width: 0, Height: 4, Depth: 2, Pattern: []byte{}},
	}
	require.NoError(t, unknowndrcs.Record(t.Context(), db, glyphs, nil, map[string]string{}, now))

	collected, err := unknowndrcs.List(t.Context(), db, map[string]string{})
	require.NoError(t, err)
	assert.Equal(t, []string{ok.MD5}, md5s(collected))
	assert.Equal(t, int64(1), collected[0].Occurrences, "the same glyph is counted once per call")
}

// TestRecordPrunes は、集めた外字を、録画で見つけたものと画面で出ただけのもののそれぞれで、最後に出た日時の新しいものから
// MaxStored 件までにすることを確認する。画面から多く送られても、録画で見つけた外字は押し出さない。
func TestRecordPrunes(t *testing.T) {
	t.Parallel()

	db := newDB(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	recordingID := uuid.MustParse("0192f000-0000-7000-8000-000000000001")
	_, err := db.Exec(t.Context(), `INSERT INTO channel_types (type, display_name, sort_order, enabled) VALUES ('GR', '地上波', 0, true)
		ON CONFLICT DO NOTHING`)
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES (1, 1, 1, 'テスト', 'テスト', 1, 'GR', '1', now(), now())`)
	require.NoError(t, err)
	_, err = db.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, 1, 'テスト', '', $2, $2, 'completed', $2, $2, $2)`, recordingID, now)
	require.NoError(t, err)
	fromRecording, oldestReported := glyph(t, 0xFF, 0xFE), glyph(t, 0xFF, 0xFF)
	require.NoError(t, unknowndrcs.Record(t.Context(), db, []unknowndrcs.Glyph{fromRecording}, &recordingID, map[string]string{}, now))
	require.NoError(t, unknowndrcs.Record(t.Context(), db, []unknowndrcs.Glyph{oldestReported}, nil, map[string]string{}, now))
	newer := make([]unknowndrcs.Glyph, 0, unknowndrcs.MaxStored)
	for i := range unknowndrcs.MaxStored {
		g, err := unknowndrcs.NewGlyph(4, 4, 2, []byte{byte(i >> 8), byte(i)})
		require.NoError(t, err, strconv.Itoa(i))
		newer = append(newer, *g)
	}
	require.NoError(t, unknowndrcs.Record(t.Context(), db, newer, nil, map[string]string{}, now.Add(time.Minute)))

	collected, err := unknowndrcs.List(t.Context(), db, map[string]string{})
	require.NoError(t, err)
	assert.Len(t, collected, unknowndrcs.MaxStored+1)
	assert.Contains(t, md5s(collected), fromRecording.MD5, "glyphs found in recordings are not pushed out by reports")
	assert.NotContains(t, md5s(collected), oldestReported.MD5)
}
