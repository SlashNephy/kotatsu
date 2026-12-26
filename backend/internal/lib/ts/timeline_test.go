package ts_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/tstest"
)

// TestTimelineElapsed は、PTS が途中で変わる TS で、PES の、最初の I フレームからの時間を、放送の時刻の差で求めることと、
// 確かでないときは求めないことを確認する (設計書 6.1)。
func TestTimelineElapsed(t *testing.T) {
	t.Parallel()

	const (
		sec = ts.PTSClock
		// first は、最初の I フレームの PTS (秒)。
		first = 1000
		// joined は、つなぎ目の後の部分の、最初の I フレームからの時間 (秒)。changed は、変わった後の PTS (秒)。
		joined, changed = 60, 500
	)
	startedAt := time.Date(2026, 11, 27, 23, 59, 30, 0, time.FixedZone("JST", 9*60*60))
	clock := func(at int) time.Time { return startedAt.Add(time.Duration(at) * time.Second) }
	// video は、PTS が pts 秒から続く映像を、1 秒に 10 個の PES で seconds 秒分足す。
	video := func(s *tstest.Stream, pts, seconds uint64) {
		for i := range seconds * 10 {
			s.Keyframe((pts*sec + i*sec/10) % (1 << 33))
		}
	}
	// play は、最初の I フレームから at 秒後の映像を、5 秒ごとの TOT と一緒に、seconds 秒分足す。seconds は 5 の倍数にする。
	play := func(s *tstest.Stream, pts uint64, at int, seconds uint64) {
		for i := uint64(0); i < seconds; i += 5 {
			video(s, pts+i, 1)
			s.TOT(clock(at))
			video(s, pts+i+1, 4)
			at += 5
		}
	}
	tests := []struct {
		name string
		// before と after は、時間を求める PES より前と後の TS を足す。after が nil なら、ここで TS が終わる。
		before, after func(s *tstest.Stream)
		// pts は、時間を求める PES の PTS (90 kHz)。
		pts    int64
		want   time.Duration
		wantOK bool
	}{
		{
			name:   "PTS が続いていれば、PTS の差と同じになる",
			before: func(s *tstest.Stream) { play(s, first, 0, 15) }, after: func(s *tstest.Stream) { play(s, first+15, 15, 15) },
			pts: (first+15)*sec + 123, want: 15*time.Second + 123*time.Second/sec, wantOK: true,
		},
		{
			name: "変わった後は、放送の時刻の差で求める",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 15)
				play(s, changed, joined, 10)
			},
			after: func(s *tstest.Stream) { play(s, changed+10, joined+10, 10) },
			pts:   (changed+10)*sec + 123, want: (joined+10)*time.Second + 123*time.Second/sec, wantOK: true,
		},
		{
			name: "変わった後に一周する",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 15)
				play(s, (1<<33)/sec-5, joined, 15)
			},
			after: func(s *tstest.Stream) { play(s, (1<<33)/sec+10, joined+15, 10) },
			pts:   ((1<<33)/sec+10)*sec - (1 << 33), want: (joined + 15) * time.Second, wantOK: true,
		},
		{
			name: "変わった後に元の続きに戻れば、PTS の差と同じになる",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 15)
				play(s, changed, joined, 15)
				play(s, first+200, 200, 10)
			},
			after: func(s *tstest.Stream) { play(s, first+210, 210, 5) },
			pts:   (first + 210) * sec, want: 210 * time.Second, wantOK: true,
		},
		{
			name: "壊れた PTS が 9 個続いても、前の PTS の続きとする",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 5)
				for i := range uint64(9) {
					s.Keyframe((changed + i*i) * sec)
				}
			},
			after: func(s *tstest.Stream) { play(s, first+5, 5, 5) },
			pts:   (first + 5) * sec, want: 5 * time.Second, wantOK: true,
		},
		{
			name:   "最初の I フレームより前に届いた PES",
			before: func(*tstest.Stream) {}, after: func(s *tstest.Stream) { play(s, first, 0, 15) },
			pts: (first - 1) * sec, want: -time.Second, wantOK: true,
		},
		{
			name:   "最後の映像より後に届いた PES",
			before: func(s *tstest.Stream) { play(s, first, 0, 15) },
			pts:    (first + 15) * sec, want: 15 * time.Second, wantOK: true,
		},
		{
			name: "つなぎ目の直後の、映像より先に届いた時刻を、前の PTS と組にしない",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 10)
				s.TOT(clock(joined))
				play(s, changed, joined, 10)
			},
			after: func(s *tstest.Stream) { play(s, changed+10, joined+10, 10) },
			pts:   (changed + 10) * sec, want: (joined + 10) * time.Second, wantOK: true,
		},
		{
			name: "1 つだけ外れた時刻に引きずられない",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 10)
				s.TDT(clock(3600))
				play(s, first+10, 10, 5)
				play(s, changed, joined, 10)
			},
			after: func(s *tstest.Stream) {
				s.TDT(clock(-86400))
				play(s, changed+10, joined+10, 10)
			},
			pts: (changed + 10) * sec, want: (joined + 10) * time.Second, wantOK: true,
		},
		{
			name: "外れた時刻が 2 つ以上あれば求めない",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 15)
				play(s, changed, joined, 10)
			},
			after: func(s *tstest.Stream) { play(s, changed+10, joined+100, 10) },
			pts:   (changed + 10) * sec,
		},
		{
			name: "30 時間途切れない",
			before: func(s *tstest.Stream) {
				for i := range uint64(30 * 60 * 60) {
					s.Keyframe(((first + i) * sec) % (1 << 33))
					if i%3600 == 1800 {
						s.TOT(startedAt.Add(time.Duration(i) * time.Second))
					}
				}
			},
			pts: ((first + 30*60*60) * sec) % (1 << 33), want: 30 * time.Hour, wantOK: true,
		},
		{
			name: "最後の時刻だけが外れていれば求めない",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 15)
				play(s, changed, joined, 10)
			},
			after: func(s *tstest.Stream) { play(s, changed+10, joined+100, 5) },
			pts:   (changed + 10) * sec,
		},
		{
			name: "変わった後の時刻が 1 つだけなら求めない",
			before: func(s *tstest.Stream) {
				play(s, first, 0, 15)
				play(s, changed, joined, 5)
			},
			after: func(s *tstest.Stream) { video(s, changed+5, 5) },
			pts:   (changed + 5) * sec,
		},
		{
			name: "最初の PTS が続く間に時刻がなければ求めない",
			before: func(s *tstest.Stream) {
				video(s, first, 15)
				play(s, changed, joined, 10)
			},
			after: func(s *tstest.Stream) { play(s, changed+10, joined+10, 10) },
			pts:   (changed + 10) * sec,
		},
		{
			name:   "映像から離れた PTS では求めない",
			before: func(s *tstest.Stream) { play(s, first, 0, 15) }, after: func(s *tstest.Stream) { play(s, first+15, 15, 15) },
			pts: (first + 21) * sec,
		},
		{
			name:   "PTS が変わった所の、映像の間に届いた PES では求めない",
			before: func(s *tstest.Stream) { play(s, first, 0, 15) }, after: func(s *tstest.Stream) { play(s, changed, joined, 15) },
			pts: (first + 15) * sec,
		},
		{
			name:   "I フレームがなければ求めない",
			before: func(s *tstest.Stream) { s.Frame(first * sec).TOT(clock(0)).Frame((first + 1) * sec).TOT(clock(1)) },
			after:  func(s *tstest.Stream) { s.Frame((first + 2) * sec) },
			pts:    (first + 2) * sec,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stream := tstest.NewStream(programNum)
			tt.before(stream)
			packet := int64(len(stream.Bytes())/ts.PacketSize) + 1
			// 時間を求める PES の代わりに、同じ場所に PAT と PMT を置く。
			stream.Tables()
			if tt.after != nil {
				tt.after(stream)
			}

			scanner := ts.NewCueScanner(programNum)
			_, err := scanner.Write(stream.Bytes())
			require.NoError(t, err)
			got, ok := scanner.Timeline().Elapsed(packet, tt.pts)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestTimelineIgnoresBrokenTOT は、CRC の合わない TOT を使わないことを確認する。
func TestTimelineIgnoresBrokenTOT(t *testing.T) {
	t.Parallel()

	const sec = ts.PTSClock
	startedAt := time.Date(2026, 11, 27, 12, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	tests := []struct {
		name string
		// flip は、TOT のパケットの、JST_time の分のバイトと排他的論理和をとる値。
		flip byte
		want bool
	}{
		{name: "CRC が合う", flip: 0x00, want: true},
		{name: "CRC が合わない", flip: 0x01, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stream := tstest.NewStream(programNum)
			for i := range uint64(30) {
				stream.Keyframe(1000*sec + i*sec/2)
				if i%10 == 0 {
					stream.TOT(startedAt.Add(time.Duration(i) * time.Second / 2))
				}
			}
			pkts := packets(stream.Bytes())
			for _, p := range pkts {
				if pidOf(p) == 0x0014 {
					// パケットのヘッダーの 4 バイトと pointer_field の後のセクションの、6 バイト目からの時、分、秒のうちの分。
					p[4+1+6] ^= tt.flip
				}
			}

			scanner := ts.NewCueScanner(programNum)
			_, err := scanner.Write(join(pkts))
			require.NoError(t, err)
			_, ok := scanner.Timeline().Elapsed(int64(len(pkts)), 1014*sec)
			assert.Equal(t, tt.want, ok)
		})
	}
}
