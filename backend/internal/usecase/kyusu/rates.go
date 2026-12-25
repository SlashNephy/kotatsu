package kyusu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

const (
	// DefaultRatesInterval は、tenban が、ライブ視聴のセッションの上流の TS を数えた合計を、kyusu に取りに行く間隔 (設計書 7.5、付録 A)。
	DefaultRatesInterval = time.Second
	// ratesTimeout は、合計の 1 回の取得にかける時間の上限。
	ratesTimeout = 5 * time.Second
	// maxRatesBody は、合計の JSON として読む大きさの上限。
	maxRatesBody = 64 << 10
)

var (
	// ErrUnknownSession は、画質か音声の名前が、kyusu のライブ視聴のセッションのものでないことを表す。
	ErrUnknownSession = errors.New("unknown preset or audio")
	// errNoSession は、受け持つ kyusu に、ライブ視聴のセッションがないことを表す。
	errNoSession = errors.New("the live session is not running")
	// errNoInstance は、動いている kyusu がないことを表す。
	errNoInstance = errors.New("no kyusu instance is running")
)

// RatesClient は、tenban で、kyusu がライブ視聴のセッションの上流の TS を数えた合計を取得し、PID の種類ごとのビットレートにして送る (設計書 7.5、#2665)。
// kyusu の経路のライブでは、tenban には放送の TS が届かない。kyusu が読んでいる TS を数えれば、tenban がストリームを別に開かずに済む。
type RatesClient struct {
	instances Instances
	token     *Token
	client    *http.Client
	logger    *slog.Logger
	interval  time.Duration
}

// NewRatesClient は RatesClient を返す。instances は、HLS の中継 (Relay) と同じものを渡す。interval が 0 なら DefaultRatesInterval にする。
func NewRatesClient(instances Instances, token *Token, logger *slog.Logger, interval time.Duration) *RatesClient {
	if interval <= 0 {
		interval = DefaultRatesInterval
	}

	return &RatesClient{instances: instances, token: token, client: &http.Client{Timeout: ratesTimeout}, logger: logger, interval: interval}
}

// Watch は、サービス serviceID を画質 preset と音声 audio で流しているセッションの内訳を、interval ごとに送る。ctx が終わったら、チャネルを閉じる。
// preset か audio が kyusu のものでなければ、ErrUnknownSession を返す。
//
// セッションを起動したり、残したりはしない。セッションがない間 (プレイヤーがプレイリストを読む前、一時停止が続いて止まった後) と、
// kyusu に届かない間は、何も送らずに取りに行き続ける。セッションが替わったら、新しいセッションの最初の合計を起点にして数え直す。
func (c *RatesClient) Watch(ctx context.Context, serviceID int64, preset, audio string) (<-chan *stream.LiveRates, error) {
	p, ok := PresetByName(preset)
	if !ok {
		return nil, ErrUnknownSession
	}
	a, err := ParseAudio(audio)
	if err != nil {
		return nil, ErrUnknownSession
	}
	// HLS の中継と同じパスで、同じ kyusu を選ぶ。
	session := sessionPath(LivePathPrefix, strconv.FormatInt(serviceID, 10), p.Name, a.String())
	out := make(chan *stream.LiveRates, 1)
	go func() {
		defer close(out)
		ticker := time.NewTicker(c.interval)
		defer ticker.Stop()
		var previous *stream.RatesSnapshot
		// failing は、直前の取得が、セッションがないことのほかの理由で失敗したかどうか。続く失敗を、ログに 1 度だけ残すのに使う。
		failing := false
		for {
			current, err := c.fetch(ctx, session)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				if !errors.Is(err, errNoSession) && !failing {
					c.logger.WarnContext(ctx, "failed to get the live stream rates from kyusu", slog.Int64("service_id", serviceID), slog.Any("error", err))
				}
				failing = !errors.Is(err, errNoSession)
				previous = nil
			default:
				failing = false
				if previous != nil {
					if rates, ok := stream.RatesBetween(previous, current); ok {
						stream.SendLatest(out, rates)
					}
				}
				previous = current
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	return out, nil
}

// fetch は、session を受け持つ kyusu から、上流の TS を数えた合計を取得する。受け持つ kyusu は、取得のたびに登録簿から選び直す。
func (c *RatesClient) fetch(ctx context.Context, session string) (*stream.RatesSnapshot, error) {
	instances, err := c.instances.ListAlive(ctx, Role)
	if err != nil {
		return nil, fmt.Errorf("failed to list kyusu instances: %w", err)
	}
	if len(instances) == 0 {
		return nil, errNoInstance
	}
	target := &url.URL{Scheme: "http", Host: pick(instances, session).Address, Path: session + "/" + RatesName}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build the request to kyusu: %w", err)
	}
	c.token.Authorize(req)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to reach kyusu: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errNoSession
	default:
		return nil, fmt.Errorf("kyusu returned an unexpected status: %d", resp.StatusCode)
	}
	snapshot := new(stream.RatesSnapshot)
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRatesBody)).Decode(snapshot); err != nil {
		return nil, fmt.Errorf("failed to decode the live stream rates: %w", err)
	}

	return snapshot, nil
}
