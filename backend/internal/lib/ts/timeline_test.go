package ts_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/tstest"
)

const (
	// timelineSec は、PTS の 1 秒 (90 kHz)。
	timelineSec = ts.PTSClock
	// timelineFirst は、最初の I フレームの PTS (秒)。
	timelineFirst = 1000
	// timelineJoined は、つなぎ目の後の部分の、最初の I フレームからの時間 (秒)。timelineChanged は、変わった後の PTS (秒)。
	timelineJoined, timelineChanged = 60, 500
)

// timelineClock は、最初の I フレームから at 秒後の、放送の時刻を返す。
func timelineClock(at int) time.Time {
	return time.Date(2026, 11, 27, 23, 59, 30, 0, time.FixedZone("JST", 9*60*60)).Add(time.Duration(at) * time.Second)
}

// writeVideo は、PTS が pts 秒から続く映像を、1 秒に 10 個の PES で seconds 秒分足す。
func writeVideo(s *tstest.Stream, pts, seconds uint64) {
	for i := range seconds * 10 {
		s.Keyframe((pts*timelineSec + i*timelineSec/10) % (1 << 33))
	}
}

// writePlay は、最初の I フレームから at 秒後の映像を、5 秒ごとの TOT と一緒に、seconds 秒分足す。seconds は 5 の倍数にする。
func writePlay(s *tstest.Stream, pts uint64, at int, seconds uint64) {
	for i := uint64(0); i < seconds; i += 5 {
		writeVideo(s, pts+i, 1)
		s.TOT(timelineClock(at))
		writeVideo(s, pts+i+1, 4)
		at += 5
	}
}

// elapsedAt は、before の後に始まる PES の、最初の I フレームからの時間を返す。pts はその PES の PTS (90 kHz)。
// before と after は、その PES より前と後の TS を足す。after が nil なら、ここで TS が終わる。
func elapsedAt(t *testing.T, before, after func(s *tstest.Stream), pts int64) (time.Duration, bool) {
	t.Helper()

	stream := tstest.NewStream(programNum)
	before(stream)
	packet := int64(len(stream.Bytes())/ts.PacketSize) + 1
	// 時間を求める PES の代わりに、同じ場所に PAT と PMT を置く。
	stream.Tables()
	if after != nil {
		after(stream)
	}
	scanner := ts.NewCueScanner(programNum)
	_, err := scanner.Write(stream.Bytes())
	require.NoError(t, err)

	return scanner.Timeline().Elapsed(packet, pts)
}

// TestTimelineElapsed は、PTS が途中で変わる TS で、PES の、最初の I フレームからの時間を、放送の時刻の差で求めることを確認する (設計書 6.1)。
func TestTimelineElapsed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		before, after func(s *tstest.Stream)
		pts           int64
		want          time.Duration
	}{
		{
			name:   "PTS が続いていれば、PTS の差と同じになる",
			before: func(s *tstest.Stream) { writePlay(s, timelineFirst, 0, 15) }, after: func(s *tstest.Stream) { writePlay(s, timelineFirst+15, 15, 15) },
			pts: (timelineFirst+15)*timelineSec + 123, want: 15*time.Second + 123*time.Second/timelineSec,
		},
		{
			name: "変わった後は、放送の時刻の差で求める",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				writePlay(s, timelineChanged, timelineJoined, 10)
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineChanged+10, timelineJoined+10, 10) },
			pts:   (timelineChanged+10)*timelineSec + 123, want: (timelineJoined+10)*time.Second + 123*time.Second/timelineSec,
		},
		{
			name: "変わった後に一周する",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				writePlay(s, (1<<33)/timelineSec-5, timelineJoined, 15)
			},
			after: func(s *tstest.Stream) { writePlay(s, (1<<33)/timelineSec+10, timelineJoined+15, 10) },
			pts:   ((1<<33)/timelineSec+10)*timelineSec - (1 << 33), want: (timelineJoined + 15) * time.Second,
		},
		{
			name: "変わった後に元の続きに戻れば、PTS の差と同じになる",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				writePlay(s, timelineChanged, timelineJoined, 15)
				writePlay(s, timelineFirst+200, 200, 10)
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineFirst+210, 210, 5) },
			pts:   (timelineFirst + 210) * timelineSec, want: 210 * time.Second,
		},
		{
			name: "壊れた PTS が 9 個続いても、前の PTS の続きとする",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 5)
				for i := range uint64(9) {
					s.Keyframe((timelineChanged + i*i) * timelineSec)
				}
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineFirst+5, 5, 5) },
			pts:   (timelineFirst + 5) * timelineSec, want: 5 * time.Second,
		},
		{
			name:   "最初の I フレームより前に届いた PES",
			before: func(*tstest.Stream) {}, after: func(s *tstest.Stream) { writePlay(s, timelineFirst, 0, 15) },
			pts: (timelineFirst - 1) * timelineSec, want: -time.Second,
		},
		{
			name:   "最後の映像より後に届いた PES",
			before: func(s *tstest.Stream) { writePlay(s, timelineFirst, 0, 15) },
			pts:    (timelineFirst + 15) * timelineSec, want: 15 * time.Second,
		},
		{
			name: "つなぎ目の直後の、映像より先に届いた時刻を、前の PTS と組にしない",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 10)
				s.TOT(timelineClock(timelineJoined))
				writePlay(s, timelineChanged, timelineJoined, 10)
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineChanged+10, timelineJoined+10, 10) },
			pts:   (timelineChanged + 10) * timelineSec, want: (timelineJoined + 10) * time.Second,
		},
		{
			name: "1 つだけ外れた時刻に引きずられない",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 10)
				s.TDT(timelineClock(3600))
				writePlay(s, timelineFirst+10, 10, 5)
				writePlay(s, timelineChanged, timelineJoined, 10)
			},
			after: func(s *tstest.Stream) {
				s.TDT(timelineClock(-86400))
				writePlay(s, timelineChanged+10, timelineJoined+10, 10)
			},
			pts: (timelineChanged + 10) * timelineSec, want: (timelineJoined + 10) * time.Second,
		},
		{
			name: "30 時間途切れない",
			before: func(s *tstest.Stream) {
				for i := range uint64(30 * 60 * 60) {
					s.Keyframe(((timelineFirst + i) * timelineSec) % (1 << 33))
					if i%3600 == 1800 {
						s.TOT(timelineClock(int(i)))
					}
				}
			},
			pts: ((timelineFirst + 30*60*60) * timelineSec) % (1 << 33), want: 30 * time.Hour,
		},
		{
			name: "変わった PTS が偶然続いて見える所で途切れても、後の時刻だけで求める",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				s.Interrupt()
				writePlay(s, timelineFirst+15, timelineJoined, 10)
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineFirst+25, timelineJoined+10, 10) },
			pts:   (timelineFirst + 25) * timelineSec, want: (timelineJoined + 10) * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := elapsedAt(t, tt.before, tt.after, tt.pts)
			assert.True(t, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestTimelineElapsedUnknown は、放送の時刻が確かでなければ、時間を求めないことを確認する (設計書 6.1)。
func TestTimelineElapsedUnknown(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		before, after func(s *tstest.Stream)
		pts           int64
	}{
		{
			name: "外れた時刻が 2 つ以上あれば求めない",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				writePlay(s, timelineChanged, timelineJoined, 10)
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineChanged+10, timelineJoined+100, 10) },
			pts:   (timelineChanged + 10) * timelineSec,
		},
		{
			name: "最後の時刻だけが外れていれば求めない",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				writePlay(s, timelineChanged, timelineJoined, 10)
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineChanged+10, timelineJoined+100, 5) },
			pts:   (timelineChanged + 10) * timelineSec,
		},
		{
			name: "変わった PTS が偶然続いて見える所で途切れ、後に時刻がなければ求めない",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				s.Interrupt()
				writeVideo(s, timelineFirst+15, 5)
			},
			after: func(s *tstest.Stream) { writeVideo(s, timelineFirst+20, 5) },
			pts:   (timelineFirst + 20) * timelineSec,
		},
		{
			name: "壊れた PTS の直後に途切れ、前の PTS が偶然続いて見えても、前の時刻では求めない",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				s.Keyframe(timelineChanged * timelineSec).Interrupt()
				writeVideo(s, timelineFirst+15, 5)
			},
			after: func(s *tstest.Stream) { writeVideo(s, timelineFirst+20, 5) },
			pts:   (timelineFirst + 20) * timelineSec,
		},
		{
			name: "変わった後の時刻が 1 つだけなら求めない",
			before: func(s *tstest.Stream) {
				writePlay(s, timelineFirst, 0, 15)
				writePlay(s, timelineChanged, timelineJoined, 5)
			},
			after: func(s *tstest.Stream) { writeVideo(s, timelineChanged+5, 5) },
			pts:   (timelineChanged + 5) * timelineSec,
		},
		{
			name: "最初の PTS が続く間に時刻がなければ求めない",
			before: func(s *tstest.Stream) {
				writeVideo(s, timelineFirst, 15)
				writePlay(s, timelineChanged, timelineJoined, 10)
			},
			after: func(s *tstest.Stream) { writePlay(s, timelineChanged+10, timelineJoined+10, 10) },
			pts:   (timelineChanged + 10) * timelineSec,
		},
		{
			name:   "映像から離れた PTS では求めない",
			before: func(s *tstest.Stream) { writePlay(s, timelineFirst, 0, 15) }, after: func(s *tstest.Stream) { writePlay(s, timelineFirst+15, 15, 15) },
			pts: (timelineFirst + 21) * timelineSec,
		},
		{
			name:   "PTS が変わった所の、映像の間に届いた PES では求めない",
			before: func(s *tstest.Stream) { writePlay(s, timelineFirst, 0, 15) }, after: func(s *tstest.Stream) { writePlay(s, timelineChanged, timelineJoined, 15) },
			pts: (timelineFirst + 15) * timelineSec,
		},
		{
			name: "I フレームがなければ求めない",
			before: func(s *tstest.Stream) {
				s.Frame(timelineFirst * timelineSec).TOT(timelineClock(0)).Frame((timelineFirst + 1) * timelineSec).TOT(timelineClock(1))
			},
			after: func(s *tstest.Stream) { s.Frame((timelineFirst + 2) * timelineSec) },
			pts:   (timelineFirst + 2) * timelineSec,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, ok := elapsedAt(t, tt.before, tt.after, tt.pts)
			assert.False(t, ok)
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
