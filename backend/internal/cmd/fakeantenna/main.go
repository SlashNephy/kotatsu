// Command fakeantenna は、実物のチューナーサーバーを CI で動かすために、放送波の代わりになる TS を HTTP で流す (#2966、docs/testing.md)。
//
// 合成した TS (testdata/ts/test.ts) を繰り返し、SI (NIT、SDT、TOT、EIT) を今の時刻のものに TSDuck の tsp で差し替える。
// 1 つのサーバーにつき 1 つの tsp を動かし続け、接続した全員に同じ TS を渡す。
//
//   - GET /{name}/stream: TS を実時間で流し続ける。チューナーサーバーのチューナーのコマンドが受け取る
//   - POST /{name}/extend: 放送中の番組を延長し、後の番組を繰り下げる。流している途中の TS の EIT も変わる。延長した番組を JSON で返す
//   - GET /healthz: 接続を受けられるようになったら 200 を返す
//
// name は、-names で渡した名前。番組表を name ごとに持つので、1 つのサーバーのテストで延長しても、ほかのサーバーには影響しない。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

func main() {
	os.Exit(run())
}

func run() int {
	listen := flag.String("listen", "127.0.0.1:8000", "address to listen on")
	tsPath := flag.String("ts", "testdata/ts/test.ts", "TS file to stream repeatedly")
	names := flag.String("names", "mirakurun,mirakc,mahiron", "comma-separated names of the tuner servers to broadcast to")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	if err := serve(ctx, logger, *listen, *tsPath, strings.Split(*names, ",")); err != nil {
		logger.ErrorContext(ctx, "fakeantenna exited with an error", slog.Any("error", err))

		return 1
	}

	return 0
}

func serve(ctx context.Context, logger *slog.Logger, listen, tsPath string, names []string) error {
	// 接続を受けてから流せないと分かるのでは、原因がチューナーサーバーのログにしか出ないので、先に確認する。
	if _, err := os.Stat(tsPath); err != nil {
		return fmt.Errorf("failed to find the TS file: %w", err)
	}
	dir, err := os.MkdirTemp("", "fakeantenna-")
	if err != nil {
		return fmt.Errorf("failed to create a working directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	if err := os.CopyFS(dir, tables); err != nil {
		return fmt.Errorf("failed to write the SI tables: %w", err)
	}

	group, ctx := errgroup.WithContext(ctx)
	channels := map[string]*channel{}
	for _, name := range names {
		c, err := newChannel(logger, tsPath, dir, name, time.Now())
		if err != nil {
			return err
		}
		channels[name] = c
	}
	ln, err := httpserver.Listen(ctx, listen)
	if err != nil {
		return err
	}

	for _, c := range channels {
		group.Go(func() error { return c.broadcast(ctx) })
	}
	group.Go(func() error { return httpserver.Serve(ctx, logger, ln, newHandler(logger, channels)) })

	return group.Wait()
}

func newHandler(logger *slog.Logger, channels map[string]*channel) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /{name}/stream", func(w http.ResponseWriter, r *http.Request) {
		c, ok := channels[r.PathValue("name")]
		if !ok {
			http.NotFound(w, r)

			return
		}
		c.stream(w, r)
	})
	mux.HandleFunc("POST /{name}/extend", func(w http.ResponseWriter, r *http.Request) {
		c, ok := channels[r.PathValue("name")]
		if !ok {
			http.NotFound(w, r)

			return
		}
		extended, err := c.extend(extension)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(extended); err != nil {
			logger.WarnContext(r.Context(), "failed to write the extended program", slog.Any("error", err))
		}
	})

	return mux
}
