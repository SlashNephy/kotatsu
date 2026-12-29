package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	// elapsed は、起動したときに、最初の番組の開始からたっている時間。日本時間の 0 時の直後はこれより短くなる (airingStart)。
	elapsed = 10 * time.Minute
	// programDuration は、番組の長さ。テストの途中で次の番組に替わらないよう、テストにかかる時間より十分に長くする。
	programDuration = time.Hour
	// extension は、1 回の延長で延ばす長さ。
	extension = 15 * time.Minute
	// bitrate は、testdata/ts/test.ts のビットレート。この速さで流すと実時間になる。
	bitrate = "1500000"
	// eitTimeLayout は、TSDuck の XML に書く番組の開始時刻の形。
	eitTimeLayout = "2006-01-02 15:04:05"
	// tspTimeLayout は、tsp の引数に渡す時刻の形。
	tspTimeLayout = "2006/01/02:15:04:05"

	// chunkSize は、受け手に 1 度に渡す長さ。TS のパケットの長さの倍数にし、受け手がパケットの途中から受け取らないようにする。
	chunkSize = 32 * 188
	// receiverBuffer は、受け手ごとのバッファに入るチャンクの数。約 8 秒分。
	receiverBuffer = 256
)

var errTSPExited = errors.New("tsp stopped")

//go:embed tables/*.xml
var tables embed.FS

// program は、番組表の番組。
type program struct {
	EventID  int           `json:"eventId"`
	Name     string        `json:"name"`
	StartAt  time.Time     `json:"startAt"`
	Duration time.Duration `json:"duration"`
}

// channel は、1 つのチューナーサーバーに向けた放送。1 つの tsp を動かし続け、受け手の全員に同じ TS を渡す。
// 接続ごとに tsp を起動すると、EIT のバージョン番号が毎回同じ値から始まり、選局し直したサーバーが番組の変更に気づかない。
// 実際の放送では、受信していない間も番号が進む。
type channel struct {
	logger *slog.Logger
	tsPath string
	// tablesDir には、差し込む SI のテーブルを置く。
	tablesDir string
	// eventsPath は、番組表を書いた EIT の XML。書き換えると、流している途中の TS の EIT も変わる。
	eventsPath string

	mu sync.Mutex
	// programs は、番組表。最初の番組が放送中である。
	programs  []*program
	receivers map[chan []byte]struct{}
}

func newChannel(logger *slog.Logger, tsPath, dir, name string, now time.Time) (*channel, error) {
	// サーバーによって英数字の全角と半角が替わるので、番組の名前には英数字を使わない。
	titles := []string{"一番目の番組", "二番目の番組", "三番目の番組", "四番目の番組", "五番目の番組", "六番目の番組"}
	start := airingStart(now)
	programs := make([]*program, 0, len(titles))
	for i, title := range titles {
		programs = append(programs, &program{
			EventID:  i + 1,
			Name:     title,
			StartAt:  start.Add(time.Duration(i) * programDuration),
			Duration: programDuration,
		})
	}
	eventsPath := filepath.Join(dir, "events-"+name+".xml")
	if err := writeEvents(eventsPath, programs); err != nil {
		return nil, err
	}

	return &channel{
		logger:     logger.With(slog.String("channel", name)),
		tsPath:     tsPath,
		tablesDir:  filepath.Join(dir, "tables"),
		eventsPath: eventsPath,
		mu:         sync.Mutex{},
		programs:   programs,
		receivers:  map[chan []byte]struct{}{},
	}, nil
}

// airingStart は now に放送中の番組の開始時刻を返す。
// eitinject は開始が前日の番組を EIT のスケジュールに載せず、スケジュールから番組表を作る mirakc には放送中の番組が届かない。
// そのため、10 分前が前日になるときは、開始をその日の 0 時にする (#3360)。
func airingStart(now time.Time) time.Time {
	now = inJST(now)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if start := now.Truncate(time.Minute).Add(-elapsed); start.After(midnight) {
		return start
	}

	return midnight
}

// inJST は、SI に書く日本時間にした時刻を返す。
func inJST(t time.Time) time.Time {
	return t.In(time.FixedZone("JST", 9*60*60))
}

// extend は、放送中の番組を by だけ延長し、後の番組を同じだけ繰り下げる。延長した番組を返す。
func (c *channel) extend(by time.Duration) (*program, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	extended := make([]*program, 0, len(c.programs))
	for i, p := range c.programs {
		moved := *p
		if i == 0 {
			moved.Duration += by
		} else {
			moved.StartAt = moved.StartAt.Add(by)
		}
		extended = append(extended, &moved)
	}
	if err := writeEvents(c.eventsPath, extended); err != nil {
		return nil, err
	}
	c.programs = extended

	return extended[0], nil
}

// broadcast は、ctx が終わるまで tsp を動かし、TS を受け手に渡す。tsp は自分では終わらないので、終わったらエラーを返す。
func (c *channel) broadcast(ctx context.Context) error {
	stderr := new(bytes.Buffer)
	cmd := exec.CommandContext(ctx, "tsp", tspArgs(c.tsPath, c.tablesDir, c.eventsPath, time.Now())...) //nolint:gosec // 引数は、起動時の設定だけから組み立てる
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to open the output of tsp: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start tsp: %w", err)
	}
	for {
		chunk := make([]byte, chunkSize)
		if _, err := io.ReadFull(stdout, chunk); err != nil {
			break
		}
		c.send(chunk)
	}
	err = cmd.Wait()
	if ctx.Err() == nil {
		return fmt.Errorf("tsp exited while broadcasting: %w: %s", errors.Join(errTSPExited, err), stderr.String())
	}

	return nil
}

// send は、chunk を受け手の全員に渡す。受け取りの遅い受け手には渡さずに進み、ほかの受け手を待たせない。
func (c *channel) send(chunk []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for receiver := range c.receivers {
		select {
		case receiver <- chunk:
		default:
			c.logger.Warn("dropped a chunk for a slow receiver")
		}
	}
}

// stream は、放送中の TS を、接続が切れるまで書く。
func (c *channel) stream(w http.ResponseWriter, r *http.Request) {
	receiver := make(chan []byte, receiverBuffer)
	c.mu.Lock()
	c.receivers[receiver] = struct{}{}
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.receivers, receiver)
		c.mu.Unlock()
	}()

	c.logger.InfoContext(r.Context(), "started streaming")
	w.Header().Set("Content-Type", "video/MP2T")
	controller := http.NewResponseController(w)
	for {
		select {
		case <-r.Context().Done():
			return
		case chunk := <-receiver:
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
		}
	}
}

// tspArgs は、now から始まる SI を載せて、TS を標準出力に流す tsp の引数を返す。
func tspArgs(tsPath, tablesDir, events string, now time.Time) []string {
	start := inJST(now).Format(tspTimeLayout)
	// inject は、テーブルを PID に繰り返し差し込む引数を返す。
	inject := func(pid, name string) []string {
		return []string{"-P", "inject", "--pid", pid, "--bitrate=3000", filepath.Join(tablesDir, name)}
	}

	return slices.Concat(
		// 流し始めの遅れと、延長が TS に載るまでの遅れを小さくするため、バッファを絞る。
		[]string{"--japan", "--realtime", "--max-input-packets", "64", "--max-flushed-packets", "64", "--buffer-size-mb", "1"},
		[]string{"-I", "file", "--infinite", tsPath},
		// 速さの調整は、入力のすぐ後に置く。後ろに置くと、TOT の時刻が進まなくなる。
		[]string{"-P", "regulate", "--bitrate", bitrate},
		[]string{"-P", "filter", "--negate", "--pid=0x10", "--pid=0x11", "--pid=0x12", "--pid=0x14"},
		[]string{"-P", "pat", "--nit", "0x10"},
		inject("0x10", "nit.xml"),
		inject("0x11", "sdt.xml"),
		inject("0x14", "tot.xml"),
		// ARIB の TOT は日本時間で送るので、UTC の時刻を求める timeref にも日本時間を渡す。
		[]string{"-P", "timeref", "--system-synchronous", "--start", start},
		[]string{"-P", "eitinject", "--time", start, "--wait-first-batch", "--files", events, "--actual", "--terrestrial", "--bitrate", "60000"},
		[]string{"-P", "continuity", "--fix"},
		[]string{"-O", "file"},
	)
}

type eitDocument struct {
	XMLName xml.Name  `xml:"tsduck"`
	EIT     *eitTable `xml:"EIT"`
}

type eitTable struct {
	Type              string      `xml:"type,attr"`
	Actual            bool        `xml:"actual,attr"`
	ServiceID         string      `xml:"service_id,attr"`
	TransportStreamID string      `xml:"transport_stream_id,attr"`
	OriginalNetworkID string      `xml:"original_network_id,attr"`
	Events            []*eitEvent `xml:"event"`
}

type eitEvent struct {
	EventID       int             `xml:"event_id,attr"`
	StartTime     string          `xml:"start_time,attr"`
	Duration      string          `xml:"duration,attr"`
	RunningStatus string          `xml:"running_status,attr"`
	CAMode        bool            `xml:"CA_mode,attr"`
	Short         *eitShortEvent  `xml:"short_event_descriptor"`
	Contents      []*eitEventKind `xml:"content_descriptor>content"`
}

type eitShortEvent struct {
	LanguageCode string `xml:"language_code,attr"`
	Name         string `xml:"event_name"`
	Text         string `xml:"text"`
}

// eitEventKind は、番組のジャンル。
type eitEventKind struct {
	Level1   int    `xml:"content_nibble_level_1,attr"`
	Level2   int    `xml:"content_nibble_level_2,attr"`
	UserByte string `xml:"user_byte,attr"`
}

// writeEvents は、番組表を TSDuck の XML で path に書く。
func writeEvents(path string, programs []*program) error {
	events := make([]*eitEvent, 0, len(programs))
	for _, p := range programs {
		minutes := int(p.Duration / time.Minute)
		events = append(events, &eitEvent{
			EventID:       p.EventID,
			StartTime:     inJST(p.StartAt).Format(eitTimeLayout),
			Duration:      fmt.Sprintf("%02d:%02d:00", minutes/60, minutes%60),
			RunningStatus: "undefined",
			CAMode:        false,
			Short:         &eitShortEvent{LanguageCode: "jpn", Name: p.Name, Text: "合成した映像と音声です。"},
			// 7 はアニメと特撮。
			Contents: []*eitEventKind{{Level1: 7, Level2: 0, UserByte: "0xFF"}},
		})
	}
	data, err := xml.MarshalIndent(&eitDocument{
		XMLName: xml.Name{Space: "", Local: "tsduck"},
		EIT: &eitTable{
			Type:              "0",
			Actual:            true,
			ServiceID:         "0x0400",
			TransportStreamID: "0x7FE0",
			OriginalNetworkID: "0x7FE0",
			Events:            events,
		},
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode the EIT: %w", err)
	}

	// 流している tsp が書きかけを読まないよう、別の名前で書いてから置き換える。
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, append([]byte(xml.Header), data...), 0o600); err != nil {
		return fmt.Errorf("failed to write the EIT: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("failed to replace the EIT: %w", err)
	}

	return nil
}
