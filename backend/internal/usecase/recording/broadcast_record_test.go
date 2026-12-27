package recording_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// errStopForTest は、テストで録画を止めるときの理由。
var errStopForTest = errors.New("stopped by the test")

// crcMPEG は、MPEG-2 の PSI の CRC32 を求める。
func crcMPEG(b []byte) uint32 {
	crc := uint32(0xFFFFFFFF)
	for _, v := range b {
		crc ^= uint32(v) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04C11DB7
			} else {
				crc <<= 1
			}
		}
	}

	return crc
}

// eitPFPackets は、サービス sid の EIT[p/f] (自 TS) の放送中 present と次 following の番組のセクションを、TS のパケットにして返す。
func eitPFPackets(sid, present, following uint16) []byte {
	cc := byte(0)

	return eitPFPacketsFrom(&cc, sid, present, following)
}

// eitPFPacketsFrom は、eitPFPackets を、continuity_counter を cc から続けて返す。同じストリームで EIT[p/f] を送り直すときに使う。
func eitPFPacketsFrom(cc *byte, sid, present, following uint16) []byte {
	out := make([]byte, 0, 2*188)
	for sectionNumber, eventID := range []uint16{present, following} {
		// transport_stream_id、original_network_id、segment_last_section_number、last_table_id、イベント (eventId、
		// start_time、duration、記述子の長さ 0)。
		body := []byte{0x7F, 0xE0, 0x7F, 0xE0, 0x01, 0x4E}
		body = binary.BigEndian.AppendUint16(body, eventID)
		body = append(body, 0xE8, 0x1F, 0x23, 0x00, 0x00, 0x00, 0x30, 0x00, 0x80, 0x00)
		// section_length は、ヘッダーの残り (5 バイト)、本体 (18 バイト)、CRC (4 バイト)。
		const sectionLength = 5 + 18 + 4
		section := []byte{0x4E, 0xF0, sectionLength}
		section = binary.BigEndian.AppendUint16(section, sid)
		section = append(section, 0xC1, byte(sectionNumber), 1)
		section = append(section, body...)
		section = binary.BigEndian.AppendUint32(section, crcMPEG(section))
		packet := make([]byte, 188)
		for i := range packet {
			packet[i] = 0xFF
		}
		packet[0], packet[1], packet[2], packet[3] = 0x47, 0x40, 0x12, 0x10|*cc
		packet[4] = 0 // pointer_field
		copy(packet[5:], section)
		*cc = (*cc + 1) & 0x0F
		out = append(out, packet...)
	}

	return out
}

// TestRecorderMarksNotBroadcast は、予定の時間に、予約した番組 (eventId 6) が EIT[p/f] の放送中にも次の番組にも出てこなければ、
// 予定の終わりで止め、録った TS は残して、放送されなかったことと、その時間に放送されていた番組を記録することを確認する (#389)。
// 予定の終わりに DB に届かなくても、DB が戻ってから記録する (#1073)。
func TestRecorderMarksNotBroadcast(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// unreachableAtEnd は、予定の終わりに DB に届かないかどうか。
		unreachableAtEnd bool
	}{
		{name: "database reachable", unreachableAtEnd: false},
		{name: "database unreachable at the end", unreachableAtEnd: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			// 予約した番組と時間の重なる、実際に放送された番組 (eventId 99) を番組表に入れる。
			_, err := f.pool.Exec(t.Context(), `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name,
				description, name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at)
				VALUES ($1, 99, 0, $2, $3, false, true, '臨時ニュース', '', '臨時ニュース', '', '{}', '[]', '[]', $2, $2)`,
				grService(0), programStart(), programStart().Add(30*time.Minute))
			require.NoError(t, err)
			stream := newDrainedStream(eitPFPackets(0x0400, 99, 100))
			db := databasetest.NewSwitch(t, f.pool)
			recorder, _ := f.newRecorderOn(t, db.Pool, stream, nil, nil, slog.New(slog.DiscardHandler))
			_, done := f.session(t, recorder, reservationID)

			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			stream.wait(t)
			if tt.unreachableAtEnd {
				db.Down()
			}
			f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
			if tt.unreachableAtEnd {
				time.Sleep(300 * time.Millisecond)
				db.Up()
			}
			require.NoError(t, wait(t, done))

			var notBroadcast bool
			var aired *int64
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT not_broadcast, aired_event_id FROM recordings WHERE reservation_id = $1", reservationID).
				Scan(&notBroadcast, &aired))
			assert.True(t, notBroadcast)
			assert.Equal(t, new(int64(99)), aired)
			assert.Len(t, f.files(t, reservationID), 1, "the recorded TS is kept")
			// 完了の通知で、放送されなかったことを通知する。
			var flagged bool
			var airedName *string
			require.NoError(t, f.pool.QueryRow(t.Context(),
				"SELECT coalesce((payload->>'notBroadcast')::boolean, false), payload->>'airedName' FROM notification_events WHERE kind = 'recording_completed'").
				Scan(&flagged, &airedName))
			assert.True(t, flagged)
			assert.Equal(t, new("臨時ニュース"), airedName)
		})
	}
}

// TestRecorderDoesNotChurnDelayedBroadcastWhileDatabaseIsUnreachable は、予約した番組が遅れているのに DB に届かないとき、
// 前の番組のセグメントを消せないまま、開き直してセグメントを作り続けないことを確認する (#1073)。DB が戻ってから待ち始める。
func TestRecorderDoesNotChurnDelayedBroadcastWhileDatabaseIsUnreachable(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newSteppedStream()
	db := databasetest.NewSwitch(t, f.pool)
	logs := newMessageRecorder()
	recorder, dir := f.newRecorderOn(t, db.Pool, stream, nil, nil, slog.New(logs))
	_, _ = f.session(t, recorder, reservationID)

	cc := byte(0)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
	require.Equal(t, 1, f.segments(t, reservationID))

	db.Down()
	// DB に届かない間は、遅れた番組を待ち始めない。届かないことは予約を読み直せなかったときに記録するので、そのログまで待つ。
	// 問い合わせが拒否された数だけを待つと、記録する前に時計を進めることがある (#2235)。
	logs.waitForMessage(t, "failed to reload the reservation")
	f.clock.Advance(programStart().Add(recording.BroadcastStartGrace).Sub(f.clock.Now()))
	time.Sleep(300 * time.Millisecond)
	assert.Len(t, segmentFiles(t, dir), 1, "the recorder keeps the segment instead of reopening the stream again and again")
	db.Up()
}

// TestRecorderMarksNotBroadcastWhenFollowingUntilLimit は、予約した番組 (eventId 6) が EIT[p/f] の次の番組のまま
// 放送中にならなければ、延長の上限まで待って止め、放送されなかったことを記録することを確認する (#640)。
// 野球中継の延長で大幅に繰り下がり、そのまま放送されなかった場合に当たる。
// 遅れたとみなした時点で、前の番組しか入っていない TS は消すので、録画は番組が見つからなかったとして失敗にする (#1046)。
func TestRecorderMarksNotBroadcastWhenFollowingUntilLimit(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newDrainedStream(eitPFPackets(0x0400, 99, 6))
	logs := newMessageRecorder()
	recorder, _ := f.newRecorderWithLogger(t, stream, nil, nil, slog.New(logs))
	_, done := f.session(t, recorder, reservationID)

	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.wait(t)
	// ストリームを読み終えても、録画がまだ EIT[p/f] を読んでいないことがある。次の番組だと分かる前に時計を進めると、
	// 予定の終わりで止めてしまうので、分かったと記録するまで待つ (#2975)。
	logs.waitForMessage(t, "the program is following on EIT[p/f]")

	// 予定の終わりを過ぎても、次の番組にいるので待つ (繰り下げ)。
	plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
	f.clock.Advance(plannedEnd.Add(time.Hour).Sub(f.clock.Now()))
	select {
	case err := <-done:
		require.FailNow(t, "the recording stopped while the program was following", "%v", err)
	case <-time.After(200 * time.Millisecond):
	}

	// 上限まで次の番組のままなら、上限で止め、放送されなかったと記録する。
	f.clock.Advance(plannedEnd.Add(recording.MaxExtension).Sub(f.clock.Now()))
	require.NoError(t, wait(t, done))
	var notBroadcast bool
	var aired *int64
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT not_broadcast, aired_event_id FROM recordings WHERE reservation_id = $1", reservationID).
		Scan(&notBroadcast, &aired))
	assert.True(t, notBroadcast)
	assert.Equal(t, new(int64(99)), aired)
	assert.Empty(t, f.files(t, reservationID), "the TS of the previous program is not kept")
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateFailed), got.state)
	assert.Equal(t, new(string(domain.RecordingFailureReasonProgramNotFound)), got.failureReason)
}

// TestRecorderWaitsForDelayedBroadcast は、番組が始まるはずの時刻から猶予が過ぎても、予約した番組 (eventId 6) が
// EIT[p/f] の次の番組のままなら、それまでに書いた前の番組の TS を消し、放送中になるまで待ってから書き始めることを確認する (#1046)。
// 前の番組 (野球中継) が延び、EPG が繰り下げを通知しないまま、予約した番組が遅れて始まった場合に当たる。
func TestRecorderWaitsForDelayedBroadcast(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newSteppedStream()
	recorder, dir := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)
	broadcastStarted := func() *time.Time {
		var started *time.Time
		if err := f.pool.QueryRow(t.Context(), "SELECT broadcast_started_at FROM recordings WHERE reservation_id = $1", reservationID).
			Scan(&started); err != nil {
			return nil
		}

		return started
	}

	// 予定の開始からは、今までどおり書く。前の番組が放送中で、予約した番組は次の番組にいる。
	cc := byte(0)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
	require.Equal(t, 1, f.segments(t, reservationID))

	// 番組が始まるはずの時刻から猶予が過ぎても次の番組のままなので、前の番組しか入っていないセグメントを消す。
	f.clock.Advance(programStart().Add(recording.BroadcastStartGrace).Sub(f.clock.Now()))
	require.Eventually(t, func() bool { return len(f.files(t, reservationID)) == 0 }, waitTimeout, 10*time.Millisecond)

	// 待っている間は、ストリームを読んでも書かない。読んだ分は 1 つずつ処理するので、次の分を読ませてから時計を進め、
	// 待ち始めたときの EIT[p/f] を、進める前の時刻でバッファさせる。
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
	stream.next(t, nullPacket())
	f.clock.Advance(10 * time.Minute)
	stream.next(t, nullPacket())
	assert.Empty(t, f.files(t, reservationID))

	// 予約した番組が放送中になったら、バッファした分から書き始める。
	startedAt := f.clock.Now()
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 6, 7))
	require.Eventually(t, func() bool { return broadcastStarted() != nil }, waitTimeout, 10*time.Millisecond)
	assert.True(t, broadcastStarted().Equal(startedAt), "the broadcast started at %v", broadcastStarted())
	require.Eventually(t, func() bool { return f.segments(t, reservationID) == 1 }, waitTimeout, 10*time.Millisecond)

	// 遅れて始まった番組が終わったら、後ろのマージンを録って止める。遅れた分は、途切れた区間にしない。
	// 時計は、予定の終わりから ExtensionStep が過ぎる手前までしか進めない。過ぎるまで進めると、録画が次の EIT[p/f] を読む前に、
	// EIT[p/f] が届いていないとみなして止まることがある。
	f.clock.Advance(programStart().Add(30*time.Minute + recording.ExtensionStep - time.Minute).Sub(f.clock.Now()))
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 7, 8))
	require.Eventually(t, func() bool {
		var ended *time.Time
		err := f.pool.QueryRow(t.Context(), "SELECT broadcast_ended_at FROM recordings WHERE reservation_id = $1", reservationID).Scan(&ended)

		return err == nil && ended != nil
	}, waitTimeout, 10*time.Millisecond)
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	files := f.files(t, reservationID)
	require.Len(t, files, 1)
	// 先に書くのは、バッファした分のうち開始マージン (15 秒) の間に読んだものだけ。待ち始めたときの EIT[p/f] は 10 分前に読んだので書かない。
	// EIT[p/f] のパケットは continuity_counter だけが違うので、セクションの部分で見分ける。
	data, err := os.ReadFile(filepath.Join(dir, files[0].path))
	require.NoError(t, err)
	section := func(present, following uint16) []byte {
		return eitPFPacketsFrom(new(byte), 0x0400, present, following)[4:188]
	}
	assert.False(t, bytes.Contains(data, section(99, 6)), "the EIT[p/f] read 10 minutes before is not written")
	assert.True(t, bytes.Contains(data, section(6, 7)), "the EIT[p/f] when the program went on the air is written")
	assert.True(t, bytes.Contains(data, section(7, 8)), "the EIT[p/f] after the program is written")
}

// TestRecorderExtendsWhileOnAir は、予約した番組が EIT[p/f] の放送中になったら、その時刻を記録し、
// 予定の終わりを過ぎても放送中のあいだは録り続けることを確認する (#389)。
func TestRecorderExtendsWhileOnAir(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newDrainedStream(eitPFPackets(0x0400, 6, 7))
	recorder, _ := f.newRecorder(t, stream, nil)
	stop, done := f.session(t, recorder, reservationID)

	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.wait(t)
	require.Eventually(t, func() bool {
		var started *time.Time
		err := f.pool.QueryRow(t.Context(), "SELECT broadcast_started_at FROM recordings WHERE reservation_id = $1", reservationID).Scan(&started)

		return err == nil && started != nil
	}, waitTimeout, 10*time.Millisecond)

	// 予定の終わりを過ぎても、放送中なので止めない。
	f.clock.Advance(programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second).Sub(f.clock.Now()))
	select {
	case err := <-done:
		require.FailNow(t, "the recording stopped while the program was on air", "%v", err)
	case <-time.After(200 * time.Millisecond):
	}
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, "recording", got.state)
	stop(errStopForTest)
	assert.ErrorIs(t, wait(t, done), errStopForTest)
}

// errStreamOffline は、steppedStream がつながらない間に、開こうとしたときのエラー。
var errStreamOffline = errors.New("the stream is offline")

// steppedStream は、chunks を 1 つずつ、next で送るたびに書くストリーム。録画の途中で EIT[p/f] を変えるときに使う。
// cut でストリームを切り、online で開けるようにするまで、開き直せなくする。
type steppedStream struct {
	chunks  chan []byte
	written chan struct{}
	cuts    chan struct{}
	offline atomic.Bool
}

func newSteppedStream() *steppedStream {
	return &steppedStream{chunks: make(chan []byte), written: make(chan struct{}), cuts: make(chan struct{}), offline: atomic.Bool{}}
}

func (s *steppedStream) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	if s.offline.Load() {
		return nil, errStreamOffline
	}
	reader, writer := io.Pipe()
	closed := make(chan struct{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				_ = writer.CloseWithError(ctx.Err())

				return
			case <-s.cuts:
				_ = writer.Close()

				return
			case <-closed:
				// 録画がストリームを閉じたら、次の chunk は、開き直したストリームに渡す。
				return
			case chunk := <-s.chunks:
				// io.Pipe の Write は、読む側がすべて読むまで戻らない。ただし、読んだ側が解析する前に戻ることがある。
				// 解析の前に時計を進めると、録画が、EIT[p/f] は届いていないとみなして止まることがある。
				// drainedStream と同じく、空の Write が戻る (次の Read が来る) まで待つ。
				if _, err := writer.Write(chunk); err != nil {
					return
				}
				// 録画が次を読まずにストリームを閉じても、chunk は読み終えている。
				_, err := writer.Write(nil)
				s.written <- struct{}{}
				if err != nil {
					return
				}
			}
		}
	}()

	return &closeNotifier{ReadCloser: reader, closed: closed, once: sync.Once{}}, nil
}

// closeNotifier は、閉じたときに closed を閉じる ReadCloser。
type closeNotifier struct {
	io.ReadCloser

	closed chan struct{}
	once   sync.Once
}

func (c *closeNotifier) Close() error {
	c.once.Do(func() { close(c.closed) })

	return c.ReadCloser.Close()
}

// next は chunk を書き、録画が読んで解析し終えるまで待つ。
func (s *steppedStream) next(t *testing.T, chunk []byte) {
	t.Helper()

	select {
	case s.chunks <- chunk:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not open the stream")
	}
	select {
	case <-s.written:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not read the stream")
	}
}

// cut は、今のストリームを切り、online を呼ぶまで開き直せなくする。
func (s *steppedStream) cut(t *testing.T) {
	t.Helper()

	s.offline.Store(true)
	select {
	case s.cuts <- struct{}{}:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not open the stream")
	}
}

// online は、ストリームを開き直せるようにする。
func (s *steppedStream) online() {
	s.offline.Store(false)
}

var _ recording.StreamOpener = new(steppedStream)

// nullPacket は、内容のない TS のパケット (PID 0x1FFF) を返す。
func nullPacket() []byte {
	packet := make([]byte, 188)
	for i := range packet {
		packet[i] = 0xFF
	}
	packet[0], packet[1], packet[2], packet[3] = 0x47, 0x1F, 0xFF, 0x10

	return packet
}

// TestRecorderFollowsBroadcastAcrossReconnect は、ストリームが切れている間に放送中の番組が変わっても、つなぎ直した後の
// EIT[p/f] で正しく判断することを確認する (#638)。つなぎ直すとパーサーは作り直すが、放送の状態は引き継ぐ。
func TestRecorderFollowsBroadcastAcrossReconnect(t *testing.T) {
	t.Parallel()

	programEnd := programStart().Add(30 * time.Minute)
	tests := []struct {
		name string
		// afterReconnect は、つなぎ直した後に流す EIT[p/f] の放送中と次の番組。nil なら、EIT[p/f] を流さない。
		afterReconnect *[2]uint16
		wantEnded      bool
	}{
		{name: "切断中に予約した番組が終わり、つなぎ直した後に次の番組が放送中なら、後ろのマージンを録って止める", afterReconnect: &[2]uint16{7, 8}, wantEnded: true},
		{name: "切断中に延長が始まり、つなぎ直した後も予約した番組が放送中なら、録り続ける", afterReconnect: &[2]uint16{6, 7}, wantEnded: false},
		{name: "つなぎ直した直後で、EIT[p/f] をまだ読んでいなければ、終わったとはしない", afterReconnect: nil, wantEnded: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			stream := newSteppedStream()
			recorder, _ := f.newRecorder(t, stream, nil)
			stop, done := f.session(t, recorder, reservationID)
			broadcast := func() (*time.Time, *time.Time) {
				var started, ended *time.Time
				err := f.pool.QueryRow(t.Context(), "SELECT broadcast_started_at, broadcast_ended_at FROM recordings WHERE reservation_id = $1",
					reservationID).Scan(&started, &ended)
				if err != nil {
					return nil, nil
				}

				return started, ended
			}

			cc := byte(0)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 6, 7))
			require.Eventually(t, func() bool {
				started, _ := broadcast()

				return started != nil
			}, waitTimeout, 10*time.Millisecond)

			// 予定の終わりの前に切れ、終わりを過ぎるまでつながらない。最後に読んだ EIT[p/f] では予約した番組が放送中なので、止めずに延ばす。
			stream.cut(t)
			require.Eventually(t, func() bool {
				for _, file := range f.files(t, reservationID) {
					if !file.closed {
						return false
					}
				}

				return true
			}, waitTimeout, 10*time.Millisecond)
			f.clock.Advance(programEnd.Add(3 * time.Minute).Sub(f.clock.Now()))
			select {
			case err := <-done:
				require.FailNow(t, "the recording stopped while the stream was cut", "%v", err)
			case <-time.After(200 * time.Millisecond):
			}

			stream.online()
			reconnectedAt := f.clock.Now()
			if tt.afterReconnect != nil {
				stream.next(t, eitPFPacketsFrom(&cc, 0x0400, tt.afterReconnect[0], tt.afterReconnect[1]))
			} else {
				stream.next(t, nullPacket())
			}
			require.Equal(t, 2, f.segments(t, reservationID))

			if tt.wantEnded {
				require.Eventually(t, func() bool {
					_, ended := broadcast()

					return ended != nil
				}, waitTimeout, 10*time.Millisecond)
				_, ended := broadcast()
				assert.True(t, ended.Equal(reconnectedAt), "the broadcast ended at %v", ended)
				f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
				require.NoError(t, wait(t, done))
				got, _ := f.recording(t, reservationID)
				assert.Equal(t, string(domain.RecordingStatePartial), got.state, "the cut is recorded as a gap")

				return
			}

			select {
			case err := <-done:
				require.FailNow(t, "the recording stopped after reconnecting", "%v", err)
			case <-time.After(200 * time.Millisecond):
			}
			_, ended := broadcast()
			assert.Nil(t, ended)
			got, _ := f.recording(t, reservationID)
			assert.Equal(t, string(domain.RecordingStateRecording), got.state)
			stop(errStopForTest)
			assert.ErrorIs(t, wait(t, done), errStopForTest)
		})
	}
}

// stalledStream は、最初に開いたときだけ data を流し、stall を閉じると切る。その後は、開いても何も送らずにすぐ閉じる。
// チューナーサーバーが、ストリームを開いても何も送らずに閉じ続けるときに使う。
type stalledStream struct {
	data    []byte
	opened  atomic.Int32
	drained chan struct{}
	stall   chan struct{}
	// more は、切る前に、data の後に続けて流す分。nil なら流さない。
	more chan []byte
	// hangs は、2 回目から開いたストリームを、何も送らないまま閉じないかどうか。
	hangs bool
}

func newStalledStream(data []byte) *stalledStream {
	return &stalledStream{
		data: data, opened: atomic.Int32{}, drained: make(chan struct{}, 1), stall: make(chan struct{}), more: nil, hangs: false,
	}
}

func (s *stalledStream) OpenServiceStream(ctx context.Context, _ int64, _ *tunerserver.StreamOptions) (io.ReadCloser, error) {
	opened := s.opened.Add(1)
	if opened > 1 && !s.hangs {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	reader, writer := io.Pipe()
	if opened > 1 {
		return reader, nil
	}
	go func() {
		// io.Pipe の Write は、読む側がすべて読むまで戻らない。
		if _, err := writer.Write(s.data); err == nil {
			s.drained <- struct{}{}
		}
		for {
			select {
			case more := <-s.more:
				_, _ = writer.Write(more)
			case <-s.stall:
				_ = writer.Close()

				return
			case <-ctx.Done():
				_ = writer.CloseWithError(ctx.Err())

				return
			}
		}
	}()

	return reader, nil
}

var _ recording.StreamOpener = new(stalledStream)

// TestRecorderStopsExtendingWhenStreamStalls は、予約した番組が放送中のまま、チューナーサーバーがストリームを開いても
// 何も送らなくなったとき、何も書けなかったセグメントを残さず、予定の終わりから延ばす単位 (5 分) で止めることを確認する。
// 最後に読んだ EIT[p/f] のまま延ばし続けると、上限 (3 時間) まで開き直し続け、そのたびに空のファイルが残っていた。
func TestRecorderStopsExtendingWhenStreamStalls(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	cc := byte(0)
	stream := newStalledStream(eitPFPacketsFrom(&cc, 0x0400, 6, 7))
	recorder, dir := f.newRecorder(t, stream, nil)
	_, done := f.session(t, recorder, reservationID)

	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	select {
	case <-stream.drained:
	case <-time.After(waitTimeout):
		require.FailNow(t, "the recorder did not read the stream")
	}
	require.Eventually(t, func() bool {
		started, _ := f.broadcastTimes(t, reservationID)

		return started != nil
	}, waitTimeout, 10*time.Millisecond)

	// 予定の終わりの前に、何も送らなくなる。開き直しても、すぐに閉じる。
	plannedEnd := programStart().Add(30*time.Minute + domain.DefaultMarginSeconds*time.Second)
	f.clock.Advance(plannedEnd.Add(-time.Minute).Sub(f.clock.Now()))
	close(stream.stall)
	require.Eventually(t, func() bool { return stream.opened.Load() >= 5 }, waitTimeout, 10*time.Millisecond)

	// 予定の終わりを過ぎても、延ばす単位の間は、つなぎ直せば延長に追従できるよう、開き直し続ける。
	f.clock.Advance(plannedEnd.Add(recording.ExtensionStep - time.Minute).Sub(f.clock.Now()))
	select {
	case err := <-done:
		require.FailNow(t, "the recording stopped before the extension step passed", "%v", err)
	case <-time.After(200 * time.Millisecond):
	}

	// 予定の終わりから延ばす単位が過ぎても EIT[p/f] が届かなければ、止める。
	f.clock.Advance(recording.ExtensionStep)
	require.NoError(t, wait(t, done))

	// 何も書けなかったセグメントは、記録もファイルも残さない。
	segments := 0
	for _, file := range f.files(t, reservationID) {
		if file.kind == kindSegment {
			segments++
			assert.Positive(t, file.size, "an empty segment remains: %s", file.path)
		}
	}
	assert.Equal(t, 1, segments)
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		assert.Positive(t, info.Size(), "an empty file remains: %s", path)

		return nil
	}))
}

// TestRecorderDecidesTrailingGapWhenStreamStalls は、ストリームが届かないまま延ばして止めた録画で、番組を最後まで録れていれば、
// 延長に備えて待った分を途切れた区間にせず、録画履歴にも記録することを確認する。番組の終わりの前に切れたか、延長していたと
// 分かるときは、録れなかった区間を残す。
func TestRecorderDecidesTrailingGapWhenStreamStalls(t *testing.T) {
	t.Parallel()

	programEnd := programStart().Add(30 * time.Minute)
	plannedEnd := programEnd.Add(domain.DefaultMarginSeconds * time.Second)
	type gap struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	}
	tests := []struct {
		name string
		// onAirAt は、開始の後に、予約した番組が放送中の EIT[p/f] をもう一度流す時刻。nil なら流さない。
		onAirAt *time.Time
		cutAt   time.Time
		// hangs は、切れた後に開き直したストリームが、何も流さず、閉じもしないかどうか。false なら、開いてもすぐに閉じる。
		hangs     bool
		wantState domain.RecordingState
		wantGaps  []gap
		wantUntil time.Time
	}{
		{
			name: "番組の終わりの直後に切れたら、最後まで録れている", onAirAt: nil, cutAt: programEnd.Add(10 * time.Second), hangs: false,
			wantState: domain.RecordingStateCompleted, wantGaps: []gap{}, wantUntil: programEnd.Add(10 * time.Second),
		},
		{
			name: "番組の終わりの前に切れたら、番組の終わりまでが途切れている", onAirAt: nil, cutAt: programEnd.Add(-10 * time.Minute), hangs: false,
			wantState: domain.RecordingStatePartial, wantGaps: []gap{{From: programEnd.Add(-10 * time.Minute), To: programEnd}}, wantUntil: programEnd,
		},
		{
			name: "開き直したストリームが無応答のまま終わっても、途切れた区間を残す", onAirAt: nil, cutAt: programEnd.Add(-10 * time.Minute), hangs: true,
			wantState: domain.RecordingStatePartial, wantGaps: []gap{{From: programEnd.Add(-10 * time.Minute), To: programEnd}}, wantUntil: programEnd,
		},
		{
			name:    "予定の終わりの後も放送中だったら、延長した分が途切れている",
			onAirAt: new(plannedEnd.Add(time.Minute)), cutAt: plannedEnd.Add(2 * time.Minute), hangs: false,
			wantState: domain.RecordingStatePartial,
			wantGaps:  []gap{{From: plannedEnd.Add(2 * time.Minute), To: plannedEnd.Add(time.Hour)}}, wantUntil: plannedEnd.Add(time.Hour),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			cc := byte(0)
			stream := newStalledStream(eitPFPacketsFrom(&cc, 0x0400, 6, 7))
			stream.hangs = tt.hangs
			if tt.onAirAt != nil {
				stream.more = make(chan []byte)
			}
			recorder, _ := f.newRecorder(t, stream, nil)
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool {
				started, _ := f.broadcastTimes(t, reservationID)

				return started != nil
			}, waitTimeout, 10*time.Millisecond)

			if tt.onAirAt != nil {
				f.clock.Advance(tt.onAirAt.Sub(f.clock.Now()))
				stream.more <- eitPFPacketsFrom(&cc, 0x0400, 6, 7)
				// 届いた EIT[p/f] を、延長に数えるまで待つ。
				time.Sleep(200 * time.Millisecond)
			}
			f.clock.Advance(tt.cutAt.Sub(f.clock.Now()))
			close(stream.stall)
			require.Eventually(t, func() bool { return stream.opened.Load() >= 2 }, waitTimeout, 10*time.Millisecond)
			// 開き直したストリームでセグメントを作り終えるまで待つ。
			time.Sleep(200 * time.Millisecond)
			f.clock.Advance(plannedEnd.Add(time.Hour).Sub(f.clock.Now()))
			require.NoError(t, wait(t, done))

			var state string
			var encoded []byte
			var until time.Time
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT state, gaps, recorded_until FROM recordings WHERE reservation_id = $1", reservationID).
				Scan(&state, &encoded, &until))
			gaps := []gap{}
			require.NoError(t, json.Unmarshal(encoded, &gaps))
			assert.Equal(t, string(tt.wantState), state)
			require.Len(t, gaps, len(tt.wantGaps))
			for i := range gaps {
				assert.WithinDuration(t, tt.wantGaps[i].From, gaps[i].From, 0)
				assert.WithinDuration(t, tt.wantGaps[i].To, gaps[i].To, 0)
			}
			assert.WithinDuration(t, tt.wantUntil, until, 0)
			wantHistory := 0
			if tt.wantState == domain.RecordingStateCompleted {
				wantHistory = 1
			}
			assert.Equal(t, wantHistory, f.historyCount(t))
			assert.Equal(t, 1, f.segments(t, reservationID))
		})
	}
}

// TestRecorderStopsWhenLeftAirWhileEndIsUndecided は、EPG で終了時刻が未定のままでも、EIT[p/f] の放送中が次の番組に
// 切り替わったら、延長せずに後ろのマージンを録って止めることを確認する。2026-10-16 の緊急地震速報で、放送局が放送中の番組の
// 長さを未定に、次の番組を開始も長さも未定の臨時の番組 (eventId 65522) にした後、予定どおりに次の番組へ切り替えた事例を再現する。
// 延長しないのに延長のログを出さないことも確認する (#643)。
func TestRecorderStopsWhenLeftAirWhileEndIsUndecided(t *testing.T) {
	t.Parallel()

	const emergencyEventID = 65522
	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newSteppedStream()
	logs := new(messageRecorder)
	recorder, _ := f.newRecorderWithLogger(t, stream, nil, nil, slog.New(logs))
	_, done := f.session(t, recorder, reservationID)
	broadcast := func() (*time.Time, *time.Time) {
		var started, ended *time.Time
		err := f.pool.QueryRow(t.Context(), "SELECT broadcast_started_at, broadcast_ended_at FROM recordings WHERE reservation_id = $1",
			reservationID).Scan(&started, &ended)
		if err != nil {
			return nil, nil
		}

		return started, ended
	}

	cc := byte(0)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 6, 7))
	require.Eventually(t, func() bool {
		started, _ := broadcast()

		return started != nil
	}, waitTimeout, 10*time.Millisecond)

	// 番組の途中で、終了時刻が未定になった。EPG にも、EIT[p/f] の次の番組にも現れる。
	f.clock.Advance(programStart().Add(10 * time.Minute).Sub(f.clock.Now()))
	_, err := f.pool.Exec(t.Context(), "UPDATE programs SET end_undecided = true WHERE service_id = $1 AND event_id = 6", grService(0))
	require.NoError(t, err)
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 6, emergencyEventID))

	// 予定どおりの時刻に、放送中が次の番組に切り替わった。EPG は、終了時刻が未定のまま。
	programEnd := programStart().Add(30 * time.Minute)
	f.clock.Advance(programEnd.Sub(f.clock.Now()))
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 7, emergencyEventID))
	require.Eventually(t, func() bool {
		_, ended := broadcast()

		return ended != nil
	}, waitTimeout, 10*time.Millisecond)

	// EPG では未定でも、5 分の延長はせず、切り替わってから後ろのマージンで止める。
	f.clock.Advance(domain.DefaultMarginSeconds * time.Second)
	require.NoError(t, wait(t, done))
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateCompleted), got.state)
	_, ended := broadcast()
	require.NotNil(t, ended)
	assert.True(t, ended.Equal(programEnd), "the broadcast ended at %v", ended)
	assert.Contains(t, logs.list(), "the program left the air; recording the end margin")
	assert.NotContains(t, logs.list(), "the program end is undecided; extending the recording")
}

// TestRecorderKeepsWaitingAcrossReconnect は、遅れた番組を待っている間にストリームが切れても、つなぎ直した後に
// EIT[p/f] を読んでから決め、予約した番組が次の番組のままなら、書かずに待ち続けることを確認する (#1046)。
func TestRecorderKeepsWaitingAcrossReconnect(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newSteppedStream()
	recorder, _ := f.newRecorder(t, stream, nil)
	stop, done := f.session(t, recorder, reservationID)

	cc := byte(0)
	f.clock.Advance(plannedStart().Sub(f.clock.Now()))
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
	f.clock.Advance(programStart().Add(recording.BroadcastStartGrace).Sub(f.clock.Now()))
	require.Eventually(t, func() bool { return len(f.files(t, reservationID)) == 0 }, waitTimeout, 10*time.Millisecond)
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))

	// 待っている間に切れ、しばらくつながらない。
	stream.cut(t)
	f.clock.Advance(5 * time.Minute)
	stream.online()

	// つなぎ直した後も、予約した番組が次の番組のままなので、書かない。
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
	stream.next(t, nullPacket())
	assert.Empty(t, f.files(t, reservationID))

	// 放送中になったら書き始める。
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 6, 7))
	require.Eventually(t, func() bool { return f.segments(t, reservationID) == 1 }, waitTimeout, 10*time.Millisecond)
	got, _ := f.recording(t, reservationID)
	assert.Equal(t, string(domain.RecordingStateRecording), got.state)
	stop(errStopForTest)
	assert.ErrorIs(t, wait(t, done), errStopForTest)
}

// TestRecorderWaitsWhenStartedLate は、番組が始まるはずの時刻から猶予が過ぎてから録画を始めたときも (チューナーの空きを待ったなど)、
// 先に EIT[p/f] を読み、予約した番組が次の番組のままなら、前の番組を書かずに待つことを確認する (#1046)。
func TestRecorderWaitsWhenStartedLate(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	reservationID := f.reserve(t, 0)
	stream := newSteppedStream()
	recorder, _ := f.newRecorder(t, stream, nil)
	f.clock.Advance(programStart().Add(time.Minute).Sub(f.clock.Now()))
	stop, done := f.session(t, recorder, reservationID)

	cc := byte(0)
	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 99, 6))
	stream.next(t, nullPacket())
	assert.Empty(t, f.files(t, reservationID), "the previous program is not written")

	stream.next(t, eitPFPacketsFrom(&cc, 0x0400, 6, 7))
	require.Eventually(t, func() bool { return f.segments(t, reservationID) == 1 }, waitTimeout, 10*time.Millisecond)
	stop(errStopForTest)
	assert.ErrorIs(t, wait(t, done), errStopForTest)
}
