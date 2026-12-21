package stream

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/tstest"
)

const (
	// ratesServiceID は、テストのサービス ID。放送の service_id は 1024。
	ratesServiceID = int64(3273601024)
	ratesSID       = uint16(1024)
	// packetBits は、1 パケットのビット数。1 秒の区間で数えた 1 パケットは、このビットレートになる。
	packetBits = ts.PacketSize * 8
	// ticks は、PCR の基準部の 1 秒。
	ticks = uint64(90_000)
)

// frames は、P フレームの PES (どれも 1 パケット) を n 個足す。
func frames(s *tstest.Stream, n int) *tstest.Stream {
	for range n {
		s.Frame(0)
	}

	return s
}

// TestSpanCounter は、PCR_PID の PCR を読んだ時点で区切った区間のパケットを、PCR の進みで割ったビットレートを返すことを確認する (#2665)。
// 区間の始まりの PCR を含むパケットは前の区間に、終わりの PCR を含むパケットはこの区間に数える。
func TestSpanCounter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		ts   func() []byte
		// chunk は、1 回の Write で渡すバイト数。0 なら、まとめて渡す。
		chunk     int
		want      *SpanRates
		wantCount bool
	}{
		{
			name: "1 秒の区間のパケットを数える",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(0)
				frames(s, 10).PCR(ticks / 2)
				frames(s, 10).PCR(ticks)

				return frames(s, 5).Bytes()
			},
			want:      &SpanRates{BPS: KindBytes{Video: 22 * packetBits, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 22 * packetBits},
			wantCount: true,
		},
		{
			name: "パケットの境目で切れていない書き込みでも同じに数える",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(0)
				frames(s, 10).PCR(ticks / 2)
				frames(s, 10).PCR(ticks)

				return frames(s, 5).Bytes()
			},
			chunk:     100,
			want:      &SpanRates{BPS: KindBytes{Video: 22 * packetBits, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 22 * packetBits},
			wantCount: true,
		},
		{
			name: "番組情報と映像を分けて数える",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(0)
				frames(s, 3).Tables().PCR(ticks)

				return s.Bytes()
			},
			want:      &SpanRates{BPS: KindBytes{Video: 4 * packetBits, Audio: 0, Other: 0, PSI: 2 * packetBits, Unknown: 0}, TotalBPS: 6 * packetBits},
			wantCount: true,
		},
		{
			name: "区間が 1 秒より長くなったら、PCR の進みで割る",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(0)
				frames(s, 10).PCR(ticks * 6 / 10)
				frames(s, 4).PCR(ticks * 12 / 10)

				return s.Bytes()
			},
			// 16 パケットを 1.2 秒で割る。
			want:      &SpanRates{BPS: KindBytes{Video: 16 * packetBits * 10 / 12, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 16 * packetBits * 10 / 12},
			wantCount: true,
		},
		{
			name: "PCR が 1 秒より空いたら、穴とみなして後の PCR から数え直す",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(0)
				frames(s, 3).PCR(ticks * 3)
				frames(s, 5).PCR(ticks * 4)

				return s.Bytes()
			},
			want:      &SpanRates{BPS: KindBytes{Video: 6 * packetBits, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 6 * packetBits},
			wantCount: true,
		},
		{
			name: "PCR が戻ったら、戻った後の PCR から数え直す",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(ticks * 10)
				frames(s, 2).PCR(0)
				frames(s, 3).PCR(ticks)

				return s.Bytes()
			},
			want:      &SpanRates{BPS: KindBytes{Video: 4 * packetBits, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 4 * packetBits},
			wantCount: true,
		},
		{
			name: "PCR が一周しても、進みで数える",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(uint64(pcrCycle) - ticks/2)
				frames(s, 4).PCR(ticks / 2)

				return s.Bytes()
			},
			want:      &SpanRates{BPS: KindBytes{Video: 5 * packetBits, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 5 * packetBits},
			wantCount: true,
		},
		{
			// I フレームから読み始めると、PMT より前に PCR が来ることがある。PMT を読んだ後の PCR_PID の PCR から数える。
			name: "PMT より前の PCR では、区間を始めない",
			ts: func() []byte {
				// PAT と PMT の 2 パケットを除き、PCR から始まる TS にする。
				early := tstest.NewStream(ratesSID).PCR(0)
				frames(early, 5)
				s := tstest.NewStream(ratesSID).PCR(ticks / 10)
				frames(s, 10).PCR(ticks * 11 / 10)

				return append(early.Bytes()[2*ts.PacketSize:], frames(s, 3).Bytes()...)
			},
			// PMT の後の PCR (0.1 秒) から 1.1 秒までの 11 パケット。
			want:      &SpanRates{BPS: KindBytes{Video: 11 * packetBits, Audio: 0, Other: 0, PSI: 0, Unknown: 0}, TotalBPS: 11 * packetBits},
			wantCount: true,
		},
		{
			name: "PCR が 1 秒進むまでに TS が終われば、数えない",
			ts: func() []byte {
				s := tstest.NewStream(ratesSID).PCR(0)

				return frames(s, 10).PCR(ticks / 2).Bytes()
			},
			want:      nil,
			wantCount: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			counter := newSpanCounter(ratesServiceID, time.Second)
			data := tt.ts()
			size := tt.chunk
			if size == 0 {
				size = len(data)
			}
			for len(data) > 0 {
				n := min(size, len(data))
				_, err := counter.Write(data[:n])
				data = data[n:]
				if err != nil {
					require.ErrorIs(t, err, errSpanCounted)

					break
				}
			}
			got, ok := counter.result()
			assert.Equal(t, tt.wantCount, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// bufferTS は、0.5 秒ごとに、I フレーム、PAT と PMT、PCR と、P フレームを並べた TS を、units 個分作る。
// P フレームは、5 秒より前は 2 個、後は 6 個にする。PTS と PCR は、base から始める。
func bufferTS(base uint64, units int) []byte {
	s := tstest.NewStream(ratesSID)
	for i := range units {
		at := base + uint64(i)*ticks/2
		s.Keyframe(at).Tables().PCR(at)
		if i < 10 {
			frames(s, 2)
		} else {
			frames(s, 6)
		}
	}

	return s.Bytes()
}

// TestTimeshiftRatesMeasure は、バッファの、指定した放送時刻の手前の I フレームから 1 秒の区間を数えることを確認する (#2665)。
func TestTimeshiftRatesMeasure(t *testing.T) {
	t.Parallel()

	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
	origin := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, ratesServiceID, origin)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at)
		VALUES ($1, 7200, $2, $2)`, ratesServiceID, origin)
	require.NoError(t, err)
	dataDir, bufferDir := t.TempDir(), t.TempDir()

	// 10 秒のチャンクを置く。
	data := bufferTS(ticks*100, 20)
	require.NoError(t, os.MkdirAll(filepath.Join(bufferDir, "3273601024"), 0o755))
	path := "3273601024/a.m2ts"
	require.NoError(t, os.WriteFile(filepath.Join(bufferDir, path), data, 0o600))
	var index bytes.Buffer
	writer, err := ts.NewIndexWriter(&index)
	require.NoError(t, err)
	_, err = ts.NewAnalyzer(&ts.AnalyzerOptions{Index: writer}).Write(data)
	require.NoError(t, err)
	chunkID := id.New()
	location := kago.IndexLocation(chunkID)
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, chunkID.String()), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, location.Path), index.Bytes(), 0o600))
	_, err = pool.Exec(t.Context(), `INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $5)`, chunkID, ratesServiceID, path, len(data), origin, origin.Add(10*time.Second))
	require.NoError(t, err)

	store := kago.New(map[string]string{}, nil).WithDataDir(dataDir).WithTimeshiftDir(bufferDir)
	rates := NewTimeshiftRates(NewTimeshiftSource(pool, store, 10*time.Millisecond))
	rates.timeout = 500 * time.Millisecond

	// 区間は、P フレームを 2 回と、I フレーム、PAT、PMT、PCR を 2 回。
	span := func(p int64) *SpanRates {
		return &SpanRates{
			BPS:      KindBytes{Video: (2*p + 4) * packetBits, Audio: 0, Other: 0, PSI: 4 * packetBits, Unknown: 0},
			TotalBPS: (2*p + 8) * packetBits,
		}
	}
	tests := []struct {
		name    string
		at      time.Time
		want    *SpanRates
		wantErr error
	}{
		{name: "P フレームの少ない位置", at: origin.Add(1200 * time.Millisecond), want: span(2), wantErr: nil},
		{name: "P フレームの多い位置", at: origin.Add(6 * time.Second), want: span(6), wantErr: nil},
		{name: "1 秒の区間を読めないバッファの終わり", at: origin.Add(9600 * time.Millisecond), want: nil, wantErr: ErrNoTimeshiftRates},
		{name: "バッファより後", at: origin.Add(time.Minute), want: nil, wantErr: ErrNoTimeshiftRates},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := rates.Measure(t.Context(), ratesServiceID, tt.at)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("タイムシフトで録っていないサービス", func(t *testing.T) {
		t.Parallel()

		_, err := rates.Measure(t.Context(), ratesServiceID+1, origin)
		require.ErrorIs(t, err, ErrTimeshiftNotFound)
	})
}
