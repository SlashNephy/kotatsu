// Command fakeantenna は、実物のチューナーサーバーを CI で動かすために、放送波の代わりになる TS を HTTP で流す (#2966、docs/testing.md)。
//
// 合成した TS (testdata/ts/test.ts) を繰り返し、SI (NIT、SDT、TOT、EIT) を今の時刻のものに TSDuck の tsp で差し替える。
// tsp は接続ごとに起動する。1 つの tsp を使い回すと、同時に 1 つの接続しか受けられず、接続のない間に SI の時計が遅れるためである。
//
//   - GET /{name}/stream: TS を実時間で流し続ける。チューナーサーバーのチューナーのコマンドが受け取る
//   - POST /{name}/extend: 放送中の番組を延長し、後の番組を繰り下げる。流している途中の TS の EIT も変わる。延長した番組を JSON で返す
//   - GET /healthz: 接続を受けられるようになったら 200 を返す
//
// name はチューナーサーバーごとに分ける。番組表を name ごとに持つので、1 つのサーバーのテストで延長しても、ほかのサーバーには影響しない。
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
	"syscall"
	"time"

	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

func main() {
	os.Exit(run())
}

func run() int {
	listen := flag.String("listen", "127.0.0.1:8000", "address to listen on")
	tsPath := flag.String("ts", "testdata/ts/test.ts", "TS file to stream repeatedly")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	if err := serve(ctx, logger, *listen, *tsPath); err != nil {
		logger.ErrorContext(ctx, "fakeantenna exited with an error", slog.Any("error", err))

		return 1
	}

	return 0
}

func serve(ctx context.Context, logger *slog.Logger, listen, tsPath string) error {
	// 接続を受けてから流せないと分かるのでは、原因がチューナーサーバーのログにしか出ないので、先に確認する。
	if _, err := os.Stat(tsPath); err != nil {
		return fmt.Errorf("failed to find the TS file: %w", err)
	}
	dir, err := os.MkdirTemp("", "fakeantenna-")
	if err != nil {
		return fmt.Errorf("failed to create a working directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	a, err := newAntenna(logger, tsPath, dir, time.Now())
	if err != nil {
		return err
	}
	ln, err := httpserver.Listen(ctx, listen)
	if err != nil {
		return err
	}

	return httpserver.Serve(ctx, logger, ln, a.handler())
}

func (a *antenna) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /{name}/stream", func(w http.ResponseWriter, r *http.Request) {
		path, err := a.eventsFile(r.PathValue("name"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}
		a.stream(w, r, path)
	})
	mux.HandleFunc("POST /{name}/extend", func(w http.ResponseWriter, r *http.Request) {
		extended, err := a.extend(r.PathValue("name"), extension)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(extended); err != nil {
			a.logger.WarnContext(r.Context(), "failed to write the extended program", slog.Any("error", err))
		}
	})

	return mux
}
