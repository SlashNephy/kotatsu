// Command faketuner は、開発とテストのためのモックのチューナーサーバーを起動する。
//
// Mirakurun 互換の API を持ち、合成した EPG とイベントを返し、testdata/ts/test.ts を繰り返し流す。
// --demo-interval を指定すると、その間隔で放送中の番組を延長し、番組の update イベントを発生させる。
// --demo-relay を指定すると、その間隔で、最初のサービスの放送中の番組を 2 分後に終わらせ、--demo-relay-to のサービスへイベントリレーで続ける。
// --control を指定すると、E2E テストが EPG を変える制御用のエンドポイントを、そのアドレスで開く (controlHandler)。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

func main() {
	os.Exit(run())
}

func run() int {
	listen := flag.String("listen", "127.0.0.1:40772", "address to listen on")
	tsPath := flag.String("ts", "testdata/ts/test.ts", "TS file to stream; null packets are streamed when the file does not exist")
	demoInterval := flag.Duration("demo-interval", 0, "extend the airing program at this interval to emit events (0 disables)")
	demoRelay := flag.Duration("demo-relay", 0, "relay the airing program of the first service at this interval (0 disables)")
	demoRelayTo := flag.Int64("demo-relay-to", 0x7FE0*serviceIDBase+0x0401, "Mirakurun service ID that -demo-relay relays to")
	control := flag.String("control", "", "address of the control endpoint that E2E tests use to change the EPG (empty disables)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	demo := &demoOptions{interval: *demoInterval, relay: *demoRelay, relayTo: *demoRelayTo}
	if err := serve(ctx, logger, *listen, *control, *tsPath, demo); err != nil {
		logger.ErrorContext(ctx, "faketuner exited with an error", slog.Any("error", err))

		return 1
	}

	return 0
}

// demoOptions は、開発の画面で試すために、番組を変えるデモの設定。
type demoOptions struct {
	// interval は、放送中の番組を延長する間隔。
	interval time.Duration
	// relay は、最初のサービスの番組をイベントリレーで続けさせる間隔。relayTo は、リレー先のサービスの、Mirakurun のサービス ID。
	relay   time.Duration
	relayTo int64
}

func serve(ctx context.Context, logger *slog.Logger, listen, control, tsPath string, demo *demoOptions) error {
	ts, err := os.ReadFile(tsPath)
	if errors.Is(err, fs.ErrNotExist) {
		logger.WarnContext(ctx, "TS file not found; streaming null packets", slog.String("path", tsPath))
	} else if err != nil {
		return fmt.Errorf("failed to read the TS file: %w", err)
	}

	opts := faketuner.DefaultOptions(time.Now(), ts)
	server := faketuner.New(opts)

	if demo.interval > 0 {
		go extendAiringProgram(ctx, logger, server, opts.Programs, demo.interval)
	}
	if demo.relay > 0 {
		first := opts.Channels[0].Services[0]
		go relayAiringProgram(ctx, logger, server, first.NetworkID, first.ServiceID, demo.relayTo, demo.relay)
	}

	ln, err := httpserver.Listen(ctx, listen)
	if err != nil {
		return err
	}
	if control == "" {
		return httpserver.Serve(ctx, logger, ln, server)
	}
	controlListener, err := httpserver.Listen(ctx, control)
	if err != nil {
		return errors.Join(err, ln.Close())
	}
	// どちらかが止まったら、もう一方も止める。
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	controlErr := make(chan error, 1)
	go func() {
		defer cancel()
		controlErr <- httpserver.Serve(ctx, logger, controlListener, controlHandler(logger, server))
	}()
	err = httpserver.Serve(ctx, logger, ln, server)
	cancel()

	return errors.Join(err, <-controlErr)
}

const (
	// maxControlBody は、制御用のエンドポイントで受け付ける本文の大きさの上限。
	maxControlBody = 1 << 16
	// replacedEventIDBase は、放送中の番組を差し替えるときに足す番組の EID の始まり。
	replacedEventIDBase = 50000
	// minReplacedDuration は、差し替えた後の番組を放送する長さの下限。差し替えてすぐ次の番組に移ると、差し替えた番組が画面に出るのを確認できない。
	minReplacedDuration = 2 * time.Minute
)

// replaceRequest は、POST /replace-airing の本文。
type replaceRequest struct {
	// ServiceID は、放送中の番組を差し替えるサービスの、Mirakurun のサービス ID。
	ServiceID int64 `json:"serviceId"`
	// Name と Description は、差し替えた後の番組の番組名と概要。
	Name        string `json:"name"`
	Description string `json:"description"`
}

// controlHandler は、制御用のエンドポイントを返す。
//   - POST /replace-airing: 本文のサービスで放送中の番組を消し、今から元の終わりまでの別の番組に差し替える。
//     元の終わりまでが短ければ、次の番組も消し、その終わりまで延ばす。
//     ニュースの延長などで、放送中の番組を別のイベントに差し替えたときと同じく、program の remove と create のイベントを送る (設計書 3.3)。
//     差し替えた後の番組を JSON で返す。
func controlHandler(logger *slog.Logger, server *faketuner.Server) http.Handler {
	mux := http.NewServeMux()
	var replaced atomic.Int64
	mux.HandleFunc("POST /replace-airing", func(w http.ResponseWriter, r *http.Request) {
		var req replaceRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxControlBody))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}
		network, service := int(req.ServiceID/serviceIDBase), int(req.ServiceID%serviceIDBase)
		// 番組の時刻はミリ秒で持つので、そろえる。
		now := time.Now().Truncate(time.Millisecond)
		airing := server.AiringProgram(network, service, now)
		if airing == nil {
			http.Error(w, "no airing program to replace", http.StatusConflict)

			return
		}
		if err := server.RemoveProgram(airing.ID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}
		endAt := airing.StartAt + airing.Duration
		if endAt-now.UnixMilli() < minReplacedDuration.Milliseconds() {
			if following := server.AiringProgram(network, service, time.UnixMilli(endAt)); following != nil {
				if err := server.RemoveProgram(following.ID); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)

					return
				}
				endAt = following.StartAt + following.Duration
			}
		}
		eventID := replacedEventIDBase + int((replaced.Add(1)-1)%1000)
		replacement := *airing
		replacement.ID = faketuner.ProgramID(network, service, eventID)
		replacement.EventID = eventID
		replacement.StartAt = now.UnixMilli()
		replacement.Duration = endAt - replacement.StartAt
		replacement.Name = req.Name
		replacement.Description = req.Description
		replacement.Extended = nil
		replacement.RelatedItems = nil
		server.AddProgram(&replacement)
		logger.InfoContext(r.Context(), "replaced the airing program",
			slog.Int64("removed", airing.ID), slog.Int64("added", replacement.ID), slog.Time("at", now))
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(&replacement); err != nil {
			logger.WarnContext(r.Context(), "failed to write the replacement", slog.Any("error", err))
		}
	})

	return mux
}

// extendAiringProgram は、interval ごとに放送中の番組の 1 つを 5 分延長する。
func extendAiringProgram(ctx context.Context, logger *slog.Logger, server *faketuner.Server, programs []*faketuner.Program, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		now := time.Now().UnixMilli()
		for _, p := range programs {
			if p.StartAt <= now && now < p.StartAt+p.Duration {
				if err := server.ExtendProgram(p.ID, 5*time.Minute); err != nil {
					logger.WarnContext(ctx, "failed to extend the program", slog.Any("error", err))
				}

				break
			}
		}
	}
}

const (
	// serviceIDBase は、Mirakurun のサービス ID を組み立てる基数 (networkId × 100000 + serviceId)。
	serviceIDBase = 100_000
	// relayLead は、デモで番組を終わらせてリレー先へ移るまでの時間。
	relayLead = 2 * time.Minute
	// relayEventIDBase は、デモで足すリレー先の番組の EID の始まり。
	relayEventIDBase = 60000
)

// relayAiringProgram は、interval ごとに、サービスの放送中の番組を relayLead 後に終わらせ、サービス to へイベントリレーで続ける (#2791)。
// 実際の放送と同じく、リレー先の番組は、移った時点で初めて EPG に出す。リレー先のサービスでその時刻に放送している番組は、その時刻で終わらせる。
func relayAiringProgram(ctx context.Context, logger *slog.Logger, server *faketuner.Server, networkID, serviceID int, to int64, interval time.Duration) {
	toNetwork, toService := int(to/serviceIDBase), int(to%serviceIDBase)
	for n := 0; ; n++ {
		eventID := relayEventIDBase + n%1000
		// 番組の時刻はミリ秒で持つので、そろえる。そろえないと、終わりが 1 ミリ秒ずれて、次の番組を探し損ねる。
		at := time.Now().Add(relayLead).Truncate(time.Millisecond)
		program, err := announceRelay(server, networkID, serviceID, toNetwork, toService, eventID, at)
		if err != nil {
			logger.WarnContext(ctx, "failed to relay the program", slog.Any("error", err))
		} else {
			logger.InfoContext(ctx, "relaying the program", slog.Int64("program_id", program.ID), slog.Time("at", at), slog.Int64("to", to))
			select {
			case <-ctx.Done():
				return
			case <-time.After(relayLead):
			}
			addRelayedProgram(ctx, logger, server, program, toNetwork, toService, eventID, at)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// announceRelay は、サービスの放送中の番組を時刻 at に終わらせ、リレー先を EPG に載せる。
// 元のサービスでも、at からは次の番組を放送する。
func announceRelay(server *faketuner.Server, networkID, serviceID, toNetwork, toService, eventID int, at time.Time) (*faketuner.Program, error) {
	program := server.AiringProgram(networkID, serviceID, time.Now())
	if program == nil {
		return nil, errors.New("no airing program to relay")
	}
	start := time.UnixMilli(program.StartAt)
	end := start.Add(time.Duration(program.Duration) * time.Millisecond)
	// リレー先へ移る時刻より前に終わる番組は、延ばさずに次の回へ回す。次の番組の長さが負にならないようにする。
	if end.Before(at) {
		return nil, errors.New("the airing program ends before the relay")
	}
	var moveNext error
	if next := server.AiringProgram(networkID, serviceID, end); next != nil && next.ID != program.ID {
		moveNext = server.RescheduleProgram(next.ID, at, time.UnixMilli(next.StartAt+next.Duration).Sub(at))
	}
	items := []*faketuner.RelatedItem{{Type: "relay", NetworkID: toNetwork, ServiceID: toService, EventID: eventID}}
	if err := errors.Join(
		moveNext,
		server.RescheduleProgram(program.ID, start, at.Sub(start)),
		server.ChangeProgramRelatedItems(program.ID, items),
	); err != nil {
		return nil, err
	}

	return program, nil
}

// addRelayedProgram は、リレー先のサービスに、from の続きの番組を時刻 at から足す。
func addRelayedProgram(ctx context.Context, logger *slog.Logger, server *faketuner.Server, from *faketuner.Program, network, service, eventID int, at time.Time) {
	end := at.Add(30 * time.Minute)
	if airing := server.AiringProgram(network, service, at); airing != nil {
		start := time.UnixMilli(airing.StartAt)
		end = start.Add(time.Duration(airing.Duration) * time.Millisecond)
		if err := server.RescheduleProgram(airing.ID, start, at.Sub(start)); err != nil {
			logger.WarnContext(ctx, "failed to end the airing program of the relay target", slog.Any("error", err))
		}
	}
	relayed := *from
	relayed.ID = faketuner.ProgramID(network, service, eventID)
	relayed.EventID = eventID
	relayed.NetworkID = network
	relayed.ServiceID = service
	relayed.StartAt = at.UnixMilli()
	relayed.Duration = end.Sub(at).Milliseconds()
	relayed.RelatedItems = nil
	server.AddProgram(&relayed)
}
