package main

import (
	"bytes"
	"embed"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"
)

const (
	// elapsed は、起動したときに、最初の番組の開始からたっている時間。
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
)

// namePattern は、チューナーサーバーごとに分ける名前の形。フォルダの名前にも使う。
var namePattern = regexp.MustCompile(`^[a-z]+$`)

//go:embed tables/*.xml
var tables embed.FS

// program は、番組表の番組。
type program struct {
	EventID  int           `json:"eventId"`
	Name     string        `json:"name"`
	StartAt  time.Time     `json:"startAt"`
	Duration time.Duration `json:"duration"`
}

// antenna は、今の時刻の SI を載せた TS を流すアンテナ。
type antenna struct {
	logger *slog.Logger
	tsPath string
	// dir には、差し込む SI のテーブルと、名前ごとの EIT を置く。
	dir   string
	start time.Time

	mu sync.Mutex
	// programs は、名前ごとの番組表。最初の番組が放送中である。
	programs map[string][]*program
}

// inJST は、SI に書く日本時間にした時刻を返す。
func inJST(t time.Time) time.Time {
	return t.In(time.FixedZone("JST", 9*60*60))
}

func newAntenna(logger *slog.Logger, tsPath, dir string, now time.Time) (*antenna, error) {
	if err := os.CopyFS(dir, tables); err != nil {
		return nil, fmt.Errorf("failed to write the SI tables: %w", err)
	}

	return &antenna{
		logger:   logger,
		tsPath:   tsPath,
		dir:      dir,
		start:    now.Truncate(time.Minute).Add(-elapsed),
		mu:       sync.Mutex{},
		programs: map[string][]*program{},
	}, nil
}

// eventsFile は、name の番組表を書いた EIT の XML のパスを返す。初めての名前なら、番組表を作る。
func (a *antenna) eventsFile(name string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, err := a.schedule(name); err != nil {
		return "", err
	}

	return a.path(name), nil
}

// extend は、name の放送中の番組を by だけ延長し、後の番組を同じだけ繰り下げる。延長した番組を返す。
func (a *antenna) extend(name string, by time.Duration) (*program, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	current, err := a.schedule(name)
	if err != nil {
		return nil, err
	}
	extended := make([]*program, 0, len(current))
	for i, p := range current {
		moved := *p
		if i == 0 {
			moved.Duration += by
		} else {
			moved.StartAt = moved.StartAt.Add(by)
		}
		extended = append(extended, &moved)
	}
	if err := writeEvents(a.path(name), extended); err != nil {
		return nil, err
	}
	a.programs[name] = extended

	return extended[0], nil
}

// schedule は、name の番組表を返す。初めての名前なら、番組表を作って EIT の XML に書く。mu を取ってから呼ぶ。
func (a *antenna) schedule(name string) ([]*program, error) {
	if !namePattern.MatchString(name) {
		return nil, fmt.Errorf("invalid antenna name: %q", name)
	}
	if programs, ok := a.programs[name]; ok {
		return programs, nil
	}

	// サーバーによって英数字の全角と半角が替わるので、番組の名前には英数字を使わない。
	titles := []string{"一番目の番組", "二番目の番組", "三番目の番組", "四番目の番組", "五番目の番組", "六番目の番組"}
	programs := make([]*program, 0, len(titles))
	for i, title := range titles {
		programs = append(programs, &program{
			EventID:  i + 1,
			Name:     title,
			StartAt:  a.start.Add(time.Duration(i) * programDuration),
			Duration: programDuration,
		})
	}
	if err := writeEvents(a.path(name), programs); err != nil {
		return nil, err
	}
	a.programs[name] = programs

	return programs, nil
}

func (a *antenna) path(name string) string {
	return filepath.Join(a.dir, "events-"+name+".xml")
}

// stream は、events の番組表を載せた TS を、接続が切れるまで流す。
func (a *antenna) stream(w http.ResponseWriter, r *http.Request, events string) {
	ctx := r.Context()
	stderr := new(bytes.Buffer)
	cmd := exec.CommandContext(ctx, "tsp", tspArgs(a.tsPath, a.dir, events, time.Now())...) //nolint:gosec // 引数は、起動時の設定と、namePattern に合う名前から組み立てる
	cmd.Stdout = w
	cmd.Stderr = stderr
	w.Header().Set("Content-Type", "video/MP2T")
	a.logger.InfoContext(ctx, "started streaming", slog.String("events", filepath.Base(events)))
	err := cmd.Run()
	// 受け手が接続を切って終わるのがふつうで、そのときの tsp の失敗は記録しない。
	if ctx.Err() == nil {
		a.logger.ErrorContext(ctx, "tsp exited while streaming", slog.Any("error", err), slog.String("stderr", stderr.String()))
	}
}

// tspArgs は、now から始まる SI を載せて、TS を標準出力に流す tsp の引数を返す。
func tspArgs(tsPath, dir, events string, now time.Time) []string {
	start := inJST(now).Format(tspTimeLayout)
	// inject は、テーブルを PID に繰り返し差し込む引数を返す。
	inject := func(pid, name string) []string {
		return []string{"-P", "inject", "--pid", pid, "--bitrate=3000", filepath.Join(dir, "tables", name)}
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
		return errors.Join(errors.New("failed to write the EIT"), err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("failed to replace the EIT: %w", err)
	}

	return nil
}
