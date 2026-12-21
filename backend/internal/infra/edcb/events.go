package edcb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

// minResponseTimeout は、EpgTimerSrv が保留した問い合わせを、応答せずに閉じるまでの時間の下限。
// 応答の上限の時間は EpgTimerSrv.ini の TCPResponseTimeoutSec (既定 120) で秒単位に決まり、0 なら閉じない
// (EDCB の EpgTimerSrv/EpgTimerSrvMain.cpp)。EpgTimerSrv はこの時間を過ぎた問い合わせだけを閉じる (Common/TCPServer.cpp)。
const minResponseTimeout = time.Second

// OpenEvents は、EpgTimerSrv の通知 (GET_STATUS_NOTIFY2) を、チューナーサーバーのイベントに読み替えるストリームを開く (#1531)。
// EPG のデータを読み込み直した通知 (NotifyUpdateEPGData) は、どのサービスが変わったかを持たないので、
// サービスが変わったイベントにして、全量を照合させる。予約が変わった通知 (NotifyUpdateReserveInfo) は、
// EDCB の予約がチューナーを使う時間帯が変わるので、チューナーが変わったイベントにして、割り当てを計算し直させる (#1536)。
// ほかの通知は読み飛ばす。
func (s *TunerServer) OpenEvents(ctx context.Context) (tunerserver.EventStream, error) {
	// 巡回カウンタが 0 の問い合わせは、待たずに、最後の通知の巡回カウンタを返す。それより後の通知から読む。
	current, err := s.client.WaitNotification(ctx, 0)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stream := &eventStream{
		events: make(chan *tunerserver.Event), err: make(chan error, 1), cancel: cancel, done: make(chan struct{}),
	}
	go stream.wait(ctx, s.client, s.clock, current.Count)

	return stream, nil
}

// eventStream は、EpgTimerSrv の通知を、別の goroutine で順に待つ。Close で、保留している問い合わせを切る。
type eventStream struct {
	events chan *tunerserver.Event
	// err は、通知を待てなくなった理由。待つ goroutine は、これを送って終わる。
	err    chan error
	cancel context.CancelFunc
	done   chan struct{}
}

var _ tunerserver.EventStream = new(eventStream)

// Next は、次のイベントを返す。通知を待てなくなったら、その理由を返す。
func (e *eventStream) Next() (*tunerserver.Event, error) {
	select {
	case event := <-e.events:
		return event, nil
	case err := <-e.err:
		// 続けて呼ばれても同じ理由を返す。
		e.err <- err

		return nil, err
	}
}

// Close は、通知を待つのをやめ、待つ goroutine が終わるまで待つ。
func (e *eventStream) Close() error {
	e.cancel()
	<-e.done

	return nil
}

func (e *eventStream) wait(ctx context.Context, client *Client, clk clock.Clock, count uint32) {
	defer close(e.done)
	for {
		waited := clk.StartStopwatch()
		notification, err := client.WaitNotification(ctx, count)
		if errors.Is(err, io.EOF) && ctx.Err() == nil {
			// EpgTimerSrv は、保留した問い合わせを、応答の上限の時間 (ResponseTimeout) が過ぎると、応答せずに閉じる
			// (EDCB の Common/TCPServer.cpp)。通知がなかっただけなので、同じ巡回カウンタで待ち直す。
			if waited.Elapsed() >= minResponseTimeout {
				continue
			}
			// それより早く閉じたなら、応答の上限の時間ではない。待ち直すと、すぐに閉じる相手に、
			// 間を置かずにつなぎ直し続けるので、エラーにして、呼び出し元のバックオフに任せる (#2316)。
			err = fmt.Errorf("EpgTimerSrv closed the connection before the response timeout: %w", err)
		}
		if err != nil {
			e.err <- err

			return
		}
		count = notification.Count
		var event *tunerserver.Event
		switch notification.ID {
		case NotifyUpdateEPGData:
			// EPG のデータを読み込み直した通知は、どのサービスが変わったかを持たないので、全量を照合させる。
			event = &tunerserver.Event{Type: tunerserver.EventTypeEPGChanged, ServiceID: 0}
		case NotifyUpdateReserveInfo:
			event = &tunerserver.Event{Type: tunerserver.EventTypeTunerChanged, ServiceID: 0}
		default:
			continue
		}
		select {
		case e.events <- event:
		case <-ctx.Done():
			e.err <- ctx.Err()

			return
		}
	}
}
