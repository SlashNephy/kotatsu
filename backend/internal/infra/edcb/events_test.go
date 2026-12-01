package edcb_test

import (
	"encoding/binary"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/edcb"
)

// notification は、GET_STATUS_NOTIFY2 の応答 (バージョンと NOTIFY_SRV_INFO) を組む。
func notification(id, count uint32) reply {
	body := payload{}.u32(id)
	for _, v := range []uint16{2026, 11, 5, 13, 21, 0, 0, 0} {
		body = body.u16(v)
	}
	body = body.u32(0).u32(0).u32(count).str("").str("").str("")

	return reply{status: 1, payload: payload{}.u16(5).append(sized(body)), stream: nil, hold: false, drop: false}
}

func TestTunerServerEvents(t *testing.T) {
	t.Parallel()

	// 最後の通知の巡回カウンタ (5) より後の通知を待つ。予約の変化 (2) はチューナーの変化に (#1536)、EPG の読み込み (1) は
	// 番組表の全体が変わったかもしれないことにする (#2035)。ほかの通知 (録画の開始 102) は読み飛ばす。
	s := newFakeServer(t, map[uint32]reply{2200: {status: 0, payload: nil, stream: nil, hold: true, drop: false}})
	s.queued[2200] = []reply{
		notification(edcb.NotifyUpdateSrvStatus, 5), notification(edcb.NotifyUpdateReserveInfo, 6), notification(edcb.NotifyRecStart, 7),
		notification(edcb.NotifyUpdateEPGData, 8),
	}
	stream, err := edcb.NewTunerServer(s.client(t), nil).OpenEvents(t.Context())
	require.NoError(t, err)

	event, err := stream.Next()
	require.NoError(t, err)
	assert.Equal(t, &tunerserver.Event{Type: tunerserver.EventTypeTunerChanged, ServiceID: 0}, event)
	event, err = stream.Next()
	require.NoError(t, err)
	assert.Equal(t, &tunerserver.Event{Type: tunerserver.EventTypeEPGChanged, ServiceID: 0}, event)
	// 5 回目の問い合わせ (巡回カウンタ 8 より後) は保留される。Close で切る。
	require.Eventually(t, func() bool { return len(s.received()) == 5 }, testWait, testTick)
	require.NoError(t, stream.Close())

	received := s.received()
	counts := make([]uint32, 0, len(received))
	for _, r := range received {
		counts = append(counts, binary.LittleEndian.Uint32(r.body[2:]))
	}
	assert.Equal(t, []uint32{0, 5, 6, 7, 8}, counts)
}

func TestTunerServerEventsFails(t *testing.T) {
	t.Parallel()

	// 待っている間に EpgTimerSrv が失敗を返したら、Next はそのエラーを返す。続けて呼んでも同じエラーを返す。
	s := newFakeServer(t, map[uint32]reply{2200: {status: 0, payload: nil, stream: nil, hold: false, drop: false}})
	s.queued[2200] = []reply{notification(edcb.NotifyUpdateSrvStatus, 5)}
	stream, err := edcb.NewTunerServer(s.client(t), nil).OpenEvents(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })

	_, err = stream.Next()
	require.ErrorIs(t, err, edcb.ErrFailed)
	_, err = stream.Next()
	require.ErrorIs(t, err, edcb.ErrFailed)
}

func TestTunerServerEventsWhenBusy(t *testing.T) {
	t.Parallel()

	s := newFakeServer(t, map[uint32]reply{2200: {status: 208, payload: nil, stream: nil, hold: false, drop: false}})
	_, err := edcb.NewTunerServer(s.client(t), nil).OpenEvents(t.Context())
	require.ErrorIs(t, err, edcb.ErrBusy)
}

func TestTunerServerEventsClosedWithoutNotification(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// delay は、保留した問い合わせを、応答せずに閉じるまでの時間。
		delay time.Duration
		// wantEvent が nil なら、Next はエラーを返す。
		wantEvent  *tunerserver.Event
		wantCounts []uint32
	}{
		// EpgTimerSrv は保留した問い合わせを、応答の上限の時間 (1 秒以上) が過ぎると応答せずに閉じる。
		// ストリームは終わらせず、同じ巡回カウンタで待ち直し、その後の通知を返す。
		{
			name: "after the response timeout", delay: 1100 * time.Millisecond,
			wantEvent: &tunerserver.Event{Type: tunerserver.EventTypeEPGChanged, ServiceID: 0}, wantCounts: []uint32{0, 5, 5},
		},
		// 応答の上限の時間より早く閉じるなら、待ち直さずにエラーを返し、呼び出し元のバックオフに任せる (#2316)。
		{name: "immediately", delay: 0, wantEvent: nil, wantCounts: []uint32{0, 5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer(t, map[uint32]reply{2200: {status: 0, payload: nil, stream: nil, hold: false, drop: true, delay: tt.delay}})
			s.queued[2200] = []reply{
				notification(edcb.NotifyUpdateSrvStatus, 5),
				{status: 0, payload: nil, stream: nil, hold: false, drop: true, delay: tt.delay},
				notification(edcb.NotifyUpdateEPGData, 6),
			}
			stream, err := edcb.NewTunerServer(s.client(t), nil).OpenEvents(t.Context())
			require.NoError(t, err)
			t.Cleanup(func() { _ = stream.Close() })

			type result struct {
				event *tunerserver.Event
				err   error
			}
			done := make(chan result, 1)
			go func() {
				event, err := stream.Next()
				done <- result{event: event, err: err}
			}()
			var got result
			select {
			case got = <-done:
			case <-time.After(testWait):
				require.FailNow(t, "Next did not return", "received %d requests", len(s.received()))
			}
			if tt.wantEvent != nil {
				require.NoError(t, got.err)
				assert.Equal(t, tt.wantEvent, got.event)
			} else {
				require.ErrorIs(t, got.err, io.EOF)
			}
			received := s.received()
			counts := make([]uint32, 0, len(received))
			for _, r := range received[:min(len(received), len(tt.wantCounts))] {
				counts = append(counts, binary.LittleEndian.Uint32(r.body[2:]))
			}
			assert.Equal(t, tt.wantCounts, counts)
			if tt.wantEvent == nil {
				// エラーを返した後は、つなぎ直さない。
				assert.Len(t, received, len(tt.wantCounts))
			}
		})
	}
}
