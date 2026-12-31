package jikkyoclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/netactivity"
)

const (
	// DefaultNXJikkyoURL は、実況のチャンネルの一覧を返す NX-Jikkyo の URL。
	DefaultNXJikkyoURL = "https://nx-jikkyo.tsukumijima.net"
	// DefaultKakologURL は、過去ログを返すニコニコ実況 過去ログ API の URL (設計書 7.4)。
	DefaultKakologURL = "https://jikkyo.tsukumijima.net"
	// channelsTTL は、チャンネルの一覧を使い回す時間。一覧は、放送中のスレッドの勢いと視聴者数も持つので (#490)、
	// 1 分で再取得する。再取得する間も前の一覧を返すので、待たせない。
	channelsTTL = time.Minute
	// staleWait は、一覧が古くなっていたか、まだ取れていないときに、再取得するのを待つ時間。
	// NX-Jikkyo が応答しなくても、番組表や視聴の画面を長く待たせない。
	staleWait = 500 * time.Millisecond
	// channelsTimeout は、チャンネルの一覧の 1 回の取得の時間の上限。一覧は小さいので、過去ログ API より短く打ち切る。
	channelsTimeout = 5 * time.Second
	// channelsRetryAfter は、チャンネルの一覧を取れなかったときに、取得を終えてから再取得するまで待つ時間。
	// 番組表を開くたびに、落ちている NX-Jikkyo に問い合わせないようにする。
	channelsRetryAfter = time.Minute
	// requestTimeout は、NX-Jikkyo と過去ログ API への 1 回の要求の時間の上限。過去ログ API は、長い時間帯で数秒かかる。
	requestTimeout = 30 * time.Second
	// maxResponseBytes は、応答の大きさの上限。過去ログ API は、1 日分で 10 MB 近くになる。
	maxResponseBytes = 256 << 20
	userAgent        = "Kotatsu-Jikkyo/1"
	// threadActive は、放送中のスレッドの状態。
	threadActive = "ACTIVE"
)

var (
	// ErrKakolog は、過去ログ API が、取得できなかった理由を返したこと。
	ErrKakolog = errors.New("the kakolog API returned an error")
	// ErrChannelsPending は、チャンネルの一覧をまだ一度も取れておらず、取得が staleWait までに終わらなかったこと。
	ErrChannelsPending = errors.New("the jikkyo channels are still being fetched")
)

// Channel は、NX-Jikkyo の実況のチャンネル。
type Channel struct {
	// ID は、jk1 などの ID。
	ID   string
	Name string
	// Activity は、放送中のスレッドの勢いと視聴者数 (#490)。放送中のスレッドがないか、勢いのデータがなければ nil。
	Activity *Activity
}

// Activity は、実況のチャンネルの、放送中のスレッドの盛り上がり。
type Activity struct {
	// Force は、勢い (1 分あたりのコメントの数)。
	Force int
	// Viewers は、見ている人の数。
	Viewers int
}

// Comment は、過去ログのコメント。
type Comment struct {
	// At は、コメントを投稿した時刻。
	At time.Time
	// Mail は、コメントの色や位置などのコマンド (184 shita big yellow など)。
	Mail    string
	Content string
	// UserID は、投稿したユーザーの匿名の ID。ミュートに使う (#488)。
	UserID string
}

// ClientOptions は、Client の設定。
type ClientOptions struct {
	// NXJikkyoURL と KakologURL は、テストで差し替える。空なら既定の URL を使う。
	NXJikkyoURL string
	KakologURL  string
	HTTPClient  *http.Client
	Clock       clock.Clock
	// LiveRetryDelays は、テストで差し替える。nil なら既定の間隔を使う。
	LiveRetryDelays []time.Duration
}

// Client は、NX-Jikkyo のチャンネルの一覧とライブのコメントと、過去ログ API から過去ログを取る。
type Client struct {
	nxJikkyoURL string
	kakologURL  string
	http        *http.Client
	clock       clock.Clock
	// liveRetryDelays は、NX-Jikkyo との WebSocket が切れてからつなぎ直すまでの間隔。
	liveRetryDelays []time.Duration

	// refreshes は、チャンネルの一覧の取得を、同時に 1 つにまとめる。
	refreshes singleflight.Group

	mu sync.Mutex
	// channels は、取得したチャンネルの一覧。fetchedAt は、一覧を取得できた時刻。
	channels  map[string]*Channel
	fetchedAt time.Time
	// attemptedAt と fetchErr は、最後に取得を試みた時刻と、そのときのエラー。
	attemptedAt time.Time
	fetchErr    error
	// refreshing は、一覧を取得している最中かどうか。waitOver は、その取得を待つのをやめるときに閉じる。
	// 待つ長さは取得ごとに数え、取得の最中に続けて来た要求が、それぞれ staleWait ずつ待たないようにする。
	refreshing bool
	waitOver   chan struct{}
}

// NewHTTPClient は、実況の通信を recorder に記録する HTTP クライアントを返す。
func NewHTTPClient(recorder *netactivity.Recorder) *http.Client {
	return netactivity.NewClient(recorder, netactivity.PurposeJikkyoChannels, netactivity.ClientOptions{Transport: nil, Timeout: requestTimeout, CheckRedirect: nil})
}

// NewClient は Client を返す。
func NewClient(opts *ClientOptions) *Client {
	var o ClientOptions
	if opts != nil {
		o = *opts
	}
	if o.NXJikkyoURL == "" {
		o.NXJikkyoURL = DefaultNXJikkyoURL
	}
	if o.KakologURL == "" {
		o.KakologURL = DefaultKakologURL
	}
	if o.HTTPClient == nil {
		o.HTTPClient = NewHTTPClient(nil)
	}
	if o.Clock == nil {
		o.Clock = new(clock.Real)
	}

	if len(o.LiveRetryDelays) == 0 {
		o.LiveRetryDelays = defaultLiveRetryDelays()
	}

	return &Client{
		nxJikkyoURL: o.NXJikkyoURL, kakologURL: o.KakologURL, http: o.HTTPClient, clock: o.Clock, liveRetryDelays: o.LiveRetryDelays,
		refreshes: singleflight.Group{}, mu: sync.Mutex{}, channels: nil, fetchedAt: time.Time{}, attemptedAt: time.Time{}, fetchErr: nil,
		refreshing: false, waitOver: nil,
	}
}

// Channel は、NX-Jikkyo が今扱っているチャンネルのうち、ID が id のものを返す。扱っていなければ nil を返す。
// チャンネルの一覧は、しばらく使い回す。
//
// 一覧が古くなっていたら、再取得を始めてから staleWait まで待ち、間に合わなければ前に取った一覧を返す。
// 一覧を一度も取れていなければ、同じく staleWait まで待ち、間に合わなければ ErrChannelsPending を返す。
// 直前の取得に失敗していたら、NX-Jikkyo が落ちているものとして、再取得を待たない。
// 取得はロックの外で行い、同時の取得は 1 つにまとめる。NX-Jikkyo が応答しなくても、ほかの要求を止めない。
func (c *Client) Channel(ctx context.Context, id string) (*Channel, error) {
	c.mu.Lock()
	now := c.clock.Now()
	stale := c.channels == nil || now.Sub(c.fetchedAt) >= channelsTTL
	retry := c.fetchErr == nil || now.Sub(c.attemptedAt) >= channelsRetryAfter
	channels, fetchErr := c.channels, c.fetchErr
	refresh := stale && retry
	if refresh && !c.refreshing {
		over := make(chan struct{})
		time.AfterFunc(staleWait, func() { close(over) })
		c.refreshing, c.waitOver = true, over
	}
	waitOver := c.waitOver
	// 再取得は、ロックを放す前に始める。放した後に始めると、その間に別の再取得が終わったときに、相乗りできずにもう一度問い合わせる。
	// 取得そのものは別の goroutine で進むので、ロックしたまま応答を待つことはない。
	var refreshed <-chan singleflight.Result
	if refresh {
		refreshed = c.refreshChannels(ctx)
	}
	c.mu.Unlock()

	// 直前の取得に失敗していれば、再取得は裏で進め、待たずに返す。
	if refreshed != nil && fetchErr == nil {
		fresh, err := awaitRefresh(ctx, refreshed, waitOver)
		if err == nil {
			return fresh[id], nil
		}
		if channels == nil {
			return nil, err
		}
	}
	if channels == nil {
		return nil, fetchErr
	}

	return channels[id], nil
}

// awaitRefresh は、再取得した一覧を、over が閉じるまで待つ。間に合わなければ ErrChannelsPending を返す。
func awaitRefresh(ctx context.Context, refreshed <-chan singleflight.Result, over <-chan struct{}) (map[string]*Channel, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-over:
		return nil, ErrChannelsPending
	case result := <-refreshed:
		if result.Err != nil {
			return nil, result.Err
		}
		channels, _ := result.Val.(map[string]*Channel)

		return channels, nil
	}
}

// Comments は、実況のチャンネル id の、from から to までの過去ログを、投稿した時刻の順に返す。
func (c *Client) Comments(ctx context.Context, id string, from, to time.Time) ([]*Comment, error) {
	query := url.Values{
		"starttime": {strconv.FormatInt(from.Unix(), 10)},
		"endtime":   {strconv.FormatInt(to.Unix(), 10)},
		"format":    {"json"},
	}
	var body struct {
		Error  string `json:"error"`
		Packet []struct {
			Chat struct {
				Date     string `json:"date"`
				DateUsec string `json:"date_usec"`
				Mail     string `json:"mail"`
				Content  string `json:"content"`
				UserID   string `json:"user_id"`
			} `json:"chat"`
		} `json:"packet"`
	}
	if err := c.getJSON(netactivity.WithPurpose(ctx, netactivity.PurposeJikkyoKakolog), c.kakologURL+"/api/kakolog/"+url.PathEscape(id)+"?"+query.Encode(), &body); err != nil {
		return nil, fmt.Errorf("failed to fetch the jikkyo comments: %w", err)
	}
	// 過去ログ API は、取得できない理由を 200 で返す。
	if body.Error != "" {
		return nil, fmt.Errorf("%w: %s", ErrKakolog, body.Error)
	}
	comments := make([]*Comment, 0, len(body.Packet))
	for _, packet := range body.Packet {
		seconds, err := strconv.ParseInt(packet.Chat.Date, 10, 64)
		if err != nil {
			continue
		}
		// date_usec がないコメントもあるので、そのときは秒の単位で扱う。
		micros, _ := strconv.ParseInt(packet.Chat.DateUsec, 10, 64)
		comments = append(comments, &Comment{
			At: time.Unix(seconds, micros*int64(time.Microsecond)), Mail: packet.Chat.Mail, Content: packet.Chat.Content, UserID: packet.Chat.UserID,
		})
	}
	slices.SortStableFunc(comments, func(a, b *Comment) int { return a.At.Compare(b.At) })

	return comments, nil
}

// refreshChannels は、チャンネルの一覧を再取得し始め、その結果を受け取るチャネルを返す。再取得している最中なら、それに相乗りする。
// 取得は、呼び出した要求を取りやめても続ける。ほかの要求も、その結果を待っているからである。
// 取得を試みた時刻には、取得を終えた時刻を入れる。打ち切るまで待った分だけ、再取得を控える時間が縮まないようにする。
func (c *Client) refreshChannels(ctx context.Context) <-chan singleflight.Result {
	return c.refreshes.DoChan("channels", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), channelsTimeout)
		defer cancel()
		channels, err := c.fetchChannels(fetchCtx)
		c.mu.Lock()
		defer c.mu.Unlock()
		now := c.clock.Now()
		c.attemptedAt, c.fetchErr, c.refreshing = now, err, false
		if err != nil {
			return nil, err
		}
		c.channels, c.fetchedAt = channels, now

		return channels, nil
	})
}

func (c *Client) fetchChannels(ctx context.Context) (map[string]*Channel, error) {
	var body []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Threads []struct {
			Status string `json:"status"`
			// JikkyoForce と Viewers は、値がなければ null で届く。
			JikkyoForce *int `json:"jikkyo_force"`
			Viewers     *int `json:"viewers"`
			// Comments は、スレッドのコメントの累計。
			Comments int `json:"comments"`
		} `json:"threads"`
	}
	if err := c.getJSON(ctx, c.nxJikkyoURL+"/api/v1/channels", &body); err != nil {
		return nil, fmt.Errorf("failed to fetch the jikkyo channels: %w", err)
	}
	channels := make(map[string]*Channel, len(body))
	for _, channel := range body {
		var activity *Activity
		for _, thread := range channel.Threads {
			if thread.Status == threadActive {
				activity = newActivity(thread.JikkyoForce, thread.Viewers, thread.Comments)

				break
			}
		}
		channels[channel.ID] = &Channel{ID: channel.ID, Name: channel.Name, Activity: activity}
	}

	return channels, nil
}

// newActivity は、放送中のスレッドの値から Activity を返す。
// 勢いが分からないときと、勢いが 0 で、見ている人かスレッドのコメントも 0 のときは、実況が使われていないものとして nil を返す。
func newActivity(force, viewers *int, comments int) *Activity {
	if force == nil {
		return nil
	}
	watching := 0
	if viewers != nil {
		watching = *viewers
	}
	if *force == 0 && (watching == 0 || comments == 0) {
		return nil
	}

	return &Activity{Force: *force, Viewers: watching}
}

func (c *Client) getJSON(ctx context.Context, rawURL string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return fmt.Errorf("failed to create a request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send a request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// 本文を読み切って、接続を使い回せるようにする。
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))

		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(v); err != nil {
		return fmt.Errorf("failed to decode the response: %w", err)
	}

	return nil
}
