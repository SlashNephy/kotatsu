// Command e2erecording は、録画中に mikan を入れ替える場面を、本物のプロセスで立てて確認する E2E テストを流す (#2195、docs/testing.md)。
//
// PostgreSQL とモックのチューナーサーバーを使い、kotatsu の neko と複数の mikan を別のプロセスで動かす。録画中に録っている mikan に
// SIGTERM を送り、ほかの mikan が引き継いで、録画が失敗にならず、続きが録れることを見る。場面は次のとおり。
//
//   - unreadable-settings: 引き継いだ mikan が、セグメントを作る前に録画設定を読めない。system_settings のカラムを改名して、
//     ローリング更新で新しいスキーマが古いバイナリの読むカラムを消したときと同じエラー (42703) を返させる。
//   - outdated-mikan: 古いバイナリの mikan と、新しいスキーマの DB が重なる。古いバイナリ (最新のマイグレーションを知らない) の mikan は、
//     新しいバイナリの mikan がいれば引き継ぎを受けず、新しいバイナリの mikan が引き継ぐ。
//   - crashed-mikan: 録っている mikan が、引き継がずに落ちる (SIGKILL)。ほかの mikan が、リースが切れてから取り、続きを録る。
//     落ちてから取るまでの間は、途切れた区間になる。
//   - database-error-at-end: 予定の終わりをまたいで、録画を終える記録が DB のエラーで書けない。録画を失敗にせず、書けるようになってから終える。
//   - handover-before-start: 予定の開始の前で待っている (ストリームをまだ開いていない) 担当の mikan を止める。止めた mikan は、
//     ほかの mikan が担当を取った時点で、引き継ぎを待つ時間の上限を待たずに止まり、ほかの mikan が録る。
//   - vanished-program: 番組の予約で録っている番組を、放送中に上流が別のイベントに差し替える (設計書 3.3)。番組表では古い番組を
//     消えた時刻で終わらせるが、予約の終わりは縮めず、録画は予定の終わりまで録って、番組を見失ったと記録する (設計書 5.1)。
//   - replaced-from-start: 番組の予約で録っている番組を、放送中に上流がその番組の開始から始まる別のイベントに差し替える (#2910)。
//     差し替えた番組が予定の開始を占めるので、予約がなければ放送されなかったとみなして消すが、予約のある番組は消さず、
//     vanished-program と同じく消えた時刻で終わらせ、録画は予定の終わりまで録って、番組を見失ったと記録する。
//   - cancelled-after-start: 終わりの未定なニュースを番組の予約で録っている間に、局がニュースの間の番組を取り消し、ニュースの後の番組を
//     別のイベントで出し直す (#2910)。ニュースの終わりは出し直した番組の開始とし、予約もそこで終え、取り消した番組は番組表から消す。
//   - stop-recording: 録画中に予約を消して、録画を中止する。予定の終わりを待たずに止まり、中止になって、録れたファイルが確定した名前で残る。
//     失敗には数えず、失敗の通知も出さない (設計書 5.5)。
//   - stop-without-mikan: 録っている mikan が落ちた後に予約を消す。録画を終える mikan がいないので、neko が録画を中止にする。
//     失敗には数えず、中止の通知の rules は、mikan が中止にしたときと同じく空の配列にする (設計書 5.5、6.2)。
//   - time-reservation-links: アニメとドラマの作品に結びついた番組と、同じ時刻に始まる時刻予約を並べて録る。番組の予約の録画には
//     結びつきをコピーし、時刻予約の録画にはコピーしない (設計書 3.8、3.9)。
//   - handover-overtime: 終了時刻が未定になった番組を、予定の終わりを過ぎて録っている mikan を止める。引き継いだ mikan は、残された録画として
//     終えずに、番組の終わりが決まるまで続きを録る (設計書 5.1、5.4)。
//   - yield-tuner: チューナーが 1 本しかなく、後ろの優先度の高い予約に本編の終わりを削られた録画で、番組の終わりが未定になる。
//     延長せずに予定の終わりでチューナーを譲り、後ろの予約を始まりから録る (設計書 5.1)。
//   - cut-stream: 録画中にチューナーサーバーがストリームを切る。すぐに開き直して次のセグメントに続きを録り、どちらのセグメントも、
//     書き終えて残る (設計書 5.2)。
//   - cut-while-splicing: タイムシフトで録っているサービスに録画が加わり、優先度を上げて開き直した直後に、前のストリームが次のデータを
//     届けずに切れる。録画もタイムシフトも切らずに、新しいストリームで録り続ける (設計書 5.7、#3282)。
//   - relay-overtime: 予定の終わりから 1 時間を過ぎて延長している録画の番組が、臨時のサブチャンネルへリレーする。neko がリレー先の番組の
//     予約を作り、続きを録る (設計書 4.6)。
//   - daily-program: 毎日同じ番組名とサブタイトルで流れ、話数のない番組を、同じエピソードをまとめるルールで録る。前の日に録画済みでも、
//     同じエピソードとみなさずに予約し、録り終える (設計書 4.4)。
//   - delayed-after-start: チューナーが 1 本しかなく、録り始めた後に番組が繰り下がる。待っている間に始まる別のチャンネルの予約を、
//     始まる前に競合にして通知し、待っている録画を中止すれば、その予約を始まりから録る (設計書 4.5、#3306)。
//   - lost-commit: 録画の完了を確定した直後に、応答を受け取る前に DB との接続が切れる。録画を 1 度だけ終え、記録のパスにファイルが残る。
//
// 開発と検証にだけ使うエントリーポイントなので、配布するものには入れない (設計書 11.5)。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const (
	// leadTime は、予約を作ってから録画の予定の開始までの時間。neko が番組表を取り込み、担当の行を書く間を見込む。
	leadTime = 20 * time.Second
	// recordFor は、予約の長さ。引き継ぎの前後に録る分と、引き継ぎを待つ時間の上限 (20 秒) を収める。
	recordFor = 2 * time.Minute
	// pollInterval は、DB の状態を読み直す間隔。
	pollInterval = 200 * time.Millisecond
	// stateRecording は、録画中の状態。
	stateRecording = "recording"
	// statePartial は、途切れた区間のある録画の状態。
	statePartial = "partial"
	// stateCompleted と stateCompletedWithErrors は、録画を終えたと見なす状態。
	stateCompleted           = "completed"
	stateCompletedWithErrors = "completed_with_errors"
	// stepTimeout は、1 つの段階が済むのを待つ時間の上限。
	stepTimeout = time.Minute
	// pendingLeadTime は、handover-before-start で、予約を作ってから予定の開始までの時間。担当の行を書くのは予定の開始の 2 分前からなので、
	// mikan はすぐに担当を取り、ストリームを開くまで (予定の開始の前のマージンとチューニングの時間の分だけ前) 待つ。
	pendingLeadTime = time.Minute
	// pendingRecordFor は、handover-before-start の予約の長さ。引き継いだ mikan が録画を終えることを見るだけなので、短くする。
	pendingRecordFor = 30 * time.Second
	// pendingStopTimeout は、handover-before-start で、止めた mikan が止まるまでの時間の上限。引き継ぎを待つ時間の上限 (20 秒) より短くする。
	pendingStopTimeout = 10 * time.Second
	// firstAddressPort と addressPorts は、プロセスが待ち受けるポートを選ぶ範囲の、始まりと数 (20000〜29999)。
	// ポート 0 で待ち受けるソケットや外へつなぐ接続に OS が割り当てる範囲 (Linux の既定は 32768〜60999) と重ならないようにする。
	firstAddressPort = 20000
	addressPorts     = 10000
	// addressStride は、プロセス ID が 1 違うときに、ポートを探し始める位置をずらす数。
	addressStride = 101
)

func main() {
	os.Exit(run())
}

type options struct {
	kotatsu     string
	oldKotatsu  string
	databaseURL string
	tsPath      string
	scenarios   []string
	work        string
}

func run() int {
	var opts options
	var scenarios string
	flag.StringVar(&opts.kotatsu, "kotatsu", "./bin/kotatsu", "kotatsu binary to test")
	flag.StringVar(&opts.oldKotatsu, "old-kotatsu", "", "kotatsu binary that does not know the latest migration (for outdated-mikan)")
	flag.StringVar(&opts.databaseURL, "database-url", os.Getenv("KOTATSU_DATABASE_URL"), "PostgreSQL URL where the test may create databases")
	flag.StringVar(&opts.tsPath, "ts", "backend/testdata/ts/test.ts", "TS file the fake tuner server streams")
	flag.StringVar(&scenarios, "scenario",
		"unreadable-settings,outdated-mikan,crashed-mikan,database-error-at-end,handover-before-start,vanished-program,replaced-program,replaced-from-start,cancelled-after-start,lost-commit,stalled-database,stop-recording,stop-without-mikan,time-reservation-links,handover-overtime,yield-tuner,cut-stream,cut-while-splicing,relay-overtime,daily-program,delayed-after-start",
		"comma-separated scenarios to run")
	flag.StringVar(&opts.work, "work", "", "directory for the logs and the recordings (a temporary directory when empty)")
	flag.Parse()
	opts.scenarios = strings.Split(scenarios, ",")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := runAll(ctx, logger, &opts); err != nil {
		logger.ErrorContext(ctx, "e2e recording test failed", slog.Any("error", err))

		return 1
	}
	logger.InfoContext(ctx, "e2e recording test passed")

	return 0
}

func runAll(ctx context.Context, logger *slog.Logger, opts *options) error {
	if opts.databaseURL == "" {
		return errors.New("-database-url (or KOTATSU_DATABASE_URL) is required")
	}
	if opts.work == "" {
		dir, err := os.MkdirTemp("", "kotatsu-e2e-recording-")
		if err != nil {
			return fmt.Errorf("failed to create the work directory: %w", err)
		}
		opts.work = dir
	}
	ts, err := os.ReadFile(opts.tsPath)
	if err != nil {
		return fmt.Errorf("failed to read the TS file: %w", err)
	}
	for _, name := range opts.scenarios {
		scenario, ok := scenarioOf(name)
		if !ok {
			return fmt.Errorf("unknown scenario %q", name)
		}
		logger := logger.With(slog.String("scenario", name))
		logger.InfoContext(ctx, "starting the scenario", slog.String("work", filepath.Join(opts.work, name)))
		env, err := newStack(ctx, logger, opts, name, ts)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		err = scenario(ctx, env)
		env.close(ctx)
		if err != nil {
			return fmt.Errorf("%s: %w (logs in %s)", name, err, env.dir)
		}
		logger.InfoContext(ctx, "the scenario passed")
		// 録画は大きいので、通った場面の録画は消し、後の場面が保存先の空きを見込めるようにする。ログは残す。
		// 終わりの未定な番組の録画は、予定の終わりまでの分 (1 時間で約 11GB) の空きを見込む。
		for _, sub := range []string{"recordings", "timeshift"} {
			if err := os.RemoveAll(filepath.Join(env.dir, sub)); err != nil {
				return fmt.Errorf("%s: failed to remove the recordings: %w", name, err)
			}
		}
	}

	return nil
}

// scenarioOf は、名前 name の場面を返す。
func scenarioOf(name string) (func(ctx context.Context, s *stack) error, bool) {
	scenario, ok := map[string]func(ctx context.Context, s *stack) error{
		"unreadable-settings":    unreadableSettings,
		"outdated-mikan":         outdatedMikan,
		"crashed-mikan":          crashedMikan,
		"database-error-at-end":  databaseErrorAtEnd,
		"handover-before-start":  handoverBeforeStart,
		"vanished-program":       vanishedProgram,
		"replaced-program":       replacedProgram,
		"replaced-from-start":    replacedFromStart,
		"cancelled-after-start":  cancelledAfterStart,
		"stop-recording":         stopRecording,
		"stop-without-mikan":     stopWithoutMikan,
		"time-reservation-links": timeReservationLinks,
		"yield-tuner":            yieldTuner,
		"cut-stream":             cutStream,
		"cut-while-splicing":     cutWhileSplicing,
		"lost-commit":            lostCommit,
		"handover-overtime":      handoverOvertime,
		"relay-overtime":         relayOvertime,
		"daily-program":          dailyProgram,
		"delayed-after-start":    delayedAfterStart,
		"stalled-database":       stalledDatabase,
	}[name]

	return scenario, ok
}

// unreadableSettings は、引き継いだ mikan がセグメントを作る前に録画設定を読めなくても、録画を失敗にせず、続きを録ることを確認する。
func unreadableSettings(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	first, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	second, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	// 引き継ぐ mikan が登録簿に載ってから録り始める。載る前に止めると、引き継ぐ mikan がいないとみなされる。
	for _, p := range []*process{first, second} {
		if err := s.waitForAlive(ctx, p); err != nil {
			return err
		}
	}
	rec, err := s.reserveAndRecord(ctx)
	if err != nil {
		return err
	}
	holder, other := first, second
	if rec.holder == second.address {
		holder, other = second, first
	}

	// 引き継ぐ mikan が、録画設定を読めないようにする。ローリング更新で、新しいスキーマが古いバイナリの読むカラムを消した間と同じエラーを返す。
	column, err := s.anyColumn(ctx, "system_settings")
	if err != nil {
		return err
	}
	if err := s.exec(ctx, fmt.Sprintf("ALTER TABLE system_settings RENAME COLUMN %s TO %s_e2e", column, column)); err != nil {
		return err
	}
	before, err := s.segments(ctx, rec)
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "made the recording settings unreadable; stopping the mikan that records", slog.String("mikan", holder.name))
	if err := holder.terminate(); err != nil {
		return err
	}
	if err := s.waitForTakeOver(ctx, rec, before, other); err != nil {
		return err
	}
	if err := s.exec(ctx, fmt.Sprintf("ALTER TABLE system_settings RENAME COLUMN %s_e2e TO %s", column, column)); err != nil {
		return err
	}
	if err := holder.wait(stepTimeout); err != nil {
		return err
	}

	return s.waitForCompletion(ctx, rec)
}

// outdatedMikan は、古いバイナリの mikan と新しいスキーマの DB が重なっても、古いバイナリの mikan は引き継ぎを受けず、
// 新しいバイナリの mikan が引き継いで、録画が失敗にならないことを確認する。
func outdatedMikan(ctx context.Context, s *stack) error {
	if s.opts.oldKotatsu == "" {
		return errors.New("-old-kotatsu is required")
	}
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	holder, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	rec, err := s.reserveAndRecord(ctx)
	if err != nil {
		return err
	}
	// 古いバイナリの mikan は、録画を始めた後に加わる。録画中の更新では、新しいバイナリの mikan と古いバイナリの mikan が並ぶ。
	// 新しいバイナリの CompatibleSince が最新のマイグレーションなら、kotatsu migrate が記録した下限で、古いバイナリは起動できない。
	// 古いバイナリが動いていたところに更新が来た場面を作るため、下限を下げてから起動し、起動した後に上げる。
	if err := s.exec(ctx, "UPDATE schema_compatibility SET min_binary_version = 0"); err != nil {
		return err
	}
	outdated, err := s.start(ctx, s.opts.oldKotatsu, "mikan")
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, outdated); err != nil {
		return err
	}
	// 新しいバイナリの kotatsu migrate が、古いバイナリの知らないマイグレーションを当て、動かしてよいバイナリの下限を上げたことにする。
	// 古いバイナリは、起動するときに下限を確認するので、起動した後に上げる。
	if err := s.exec(ctx, "UPDATE schema_compatibility SET min_binary_version = $1", database.LatestVersion()); err != nil {
		return err
	}

	// Kubernetes のローリング更新と同じく、新しいバイナリの mikan が立ってから、録っている mikan を止める。
	// 止まる mikan は、止まり始めたときに登録簿から外れるので、引き継ぎを任せられるのは、新しく立った mikan だけである。
	upToDate, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, upToDate); err != nil {
		return err
	}
	before, err := s.segments(ctx, rec)
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "stopping the mikan that records; the outdated mikan must not take over", slog.String("mikan", holder.name))
	if err := holder.terminate(); err != nil {
		return err
	}
	if err := s.waitForTakeOverBy(ctx, rec, before, upToDate, outdated); err != nil {
		return err
	}
	// 引き継いだ後も、古いバイナリの mikan が担当を取らないことを見る。
	if err := s.ensureNotHeldBy(ctx, rec, outdated, 5*time.Second); err != nil {
		return err
	}
	if err := holder.wait(stepTimeout); err != nil {
		return err
	}

	return s.waitForCompletion(ctx, rec)
}

// crashedMikan は、録っている mikan が引き継がずに落ちても、ほかの mikan がリースが切れてから取り、続きを録ることを確認する。
// 落ちてから取るまでの間は途切れた区間になるので、録画は途切れあり (partial) になる。
func crashedMikan(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	first, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	second, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	// 引き継ぐ mikan が登録簿に載ってから録り始める。載る前に止めると、引き継ぐ mikan がいないとみなされる。
	for _, p := range []*process{first, second} {
		if err := s.waitForAlive(ctx, p); err != nil {
			return err
		}
	}
	rec, err := s.reserveAndRecord(ctx)
	if err != nil {
		return err
	}
	holder, other := first, second
	if rec.holder == second.address {
		holder, other = second, first
	}
	before, err := s.segments(ctx, rec)
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "crashing the mikan that records", slog.String("mikan", holder.name))
	if err := holder.crash(); err != nil {
		return err
	}
	if err := s.waitForTakeOver(ctx, rec, before, other); err != nil {
		return err
	}

	return s.waitForEnd(ctx, rec, []string{statePartial}, 2)
}

// databaseErrorAtEnd は、予定の終わりをまたいで、録画を終える記録が DB のエラーで書けなくても、録画を失敗にせず、
// 書けるようになってから完了にすることを確認する。
func databaseErrorAtEnd(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "mikan"); err != nil {
		return err
	}
	rec, err := s.reserveAndRecord(ctx)
	if err != nil {
		return err
	}
	// 予定の終わり (終わりのマージンを含む) の前に、録画を終えるときに書く途切れた区間のカラムを改名する。
	if err := sleep(ctx, time.Until(rec.endAt.Add(-5*time.Second))); err != nil {
		return err
	}
	if err := s.exec(ctx, "ALTER TABLE recordings RENAME COLUMN gaps TO gaps_e2e"); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "made the recordings unwritable across the planned end")
	// 予定の終わりの後も、DB のエラーの間 (やり直しの上限は 5 分) は、録画を失敗にしない。
	if err := sleep(ctx, time.Until(rec.endAt.Add(45*time.Second))); err != nil {
		return err
	}
	if err := s.exec(ctx, "ALTER TABLE recordings RENAME COLUMN gaps_e2e TO gaps"); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "made the recordings writable again")

	return s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1)
}

// handoverBeforeStart は、予定の開始の前で待っている (ストリームをまだ開いていない) 担当の mikan を止めたとき、
// ほかの mikan が担当を取った時点で、止めた mikan が引き継ぎを待つ時間の上限を待たずに止まり、ほかの mikan が録ることを確認する。
func handoverBeforeStart(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	first, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	second, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	for _, p := range []*process{first, second} {
		if err := s.waitForAlive(ctx, p); err != nil {
			return err
		}
	}
	rec, err := s.reserve(ctx, pendingLeadTime, pendingRecordFor)
	if err != nil {
		return err
	}
	var holderAddress string
	err = s.eventually(ctx, "a mikan takes the assignment", stepTimeout, func(ctx context.Context) (bool, error) {
		address, err := s.assignmentHolder(ctx, rec)
		holderAddress = address

		return address != "", err
	})
	if err != nil {
		return err
	}
	holder, other := first, second
	if holderAddress == second.address {
		holder, other = second, first
	}
	// 担当を取った mikan が、まだ録り始めていない (ストリームを開いていない) ことを確認してから止める。
	state, err := s.state(ctx, rec)
	if err != nil {
		return err
	}
	if state.segments > 0 {
		return errors.New("the mikan started recording before it was stopped; the scenario needs a longer lead time")
	}
	s.logger.InfoContext(ctx, "stopping the mikan that waits for the planned start", slog.String("mikan", holder.name))
	stoppedAt := time.Now()
	if err := holder.terminate(); err != nil {
		return err
	}
	if err := holder.wait(pendingStopTimeout); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "the mikan stopped", slog.String("mikan", holder.name), slog.Duration("took", time.Since(stoppedAt)))
	log, err := s.root.ReadFile(holder.name + ".log")
	if err != nil {
		return fmt.Errorf("failed to read the log: %w", err)
	}
	if strings.Contains(string(log), "no mikan took over the recording in time") {
		return fmt.Errorf("%s waited for the successor to open the stream", holder.name)
	}
	// 引き継ぐ mikan がいないとみなして手放しても、すぐに止まるので、引き継いだことをログで確認する。
	if !strings.Contains(string(log), "another mikan took over the recording") {
		return fmt.Errorf("%s stopped without handing over the assignment", holder.name)
	}
	// ほかの mikan が担当を取り、予定の開始に録り始めるまで待つ。
	err = s.eventually(ctx, other.name+" starts recording", pendingLeadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)
		if err != nil {
			return false, err
		}

		return state.holder == other.address && state.segments > 0, nil
	})
	if err != nil {
		return err
	}

	return s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1)
}

// vanishedEventID と replacingEventID は、vanished-program で、録る番組と、放送中に差し替える番組の EID。
// モックのチューナーサーバーが合成する番組の EID (1 から 14) と重ならないようにする。
const (
	vanishedEventID = 40000
	// replacedEventID は、replaced-program で録画中に番組名を変える番組の eventId。
	replacedEventID  = 40002
	replacingEventID = 40001
	// replacedFromStartEventID と replacingFromStartEventID は、replaced-from-start で、録る番組と、その開始から差し替える番組の eventId。
	replacedFromStartEventID  = 40003
	replacingFromStartEventID = 40004
	// newsEventID、cancelledEventID、resumedEventID は、cancelled-after-start で、終わりの未定なニュース、ニュースの間に取り消す番組、
	// ニュースの後に出し直す番組の eventId。
	newsEventID      = 40005
	cancelledEventID = 40006
	resumedEventID   = 40007
	// serviceIDBase は、Mirakurun のサービス ID を組み立てる基数 (networkId × 100000 + serviceId)。
	serviceIDBase = 100_000
)

// vanishedProgram は、番組の予約で録っている番組を、放送中に上流が別のイベントに差し替えても、予約の終わりを縮めず、
// 録画が予定の終わりまで録って、番組を見失ったと記録することを確認する (設計書 3.3、5.1)。番組表では、古い番組を消えた時刻で終わらせる。
func vanishedProgram(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	mikan, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, mikan); err != nil {
		return err
	}
	serviceID, err := s.firstService(ctx)
	if err != nil {
		return err
	}
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)
	// 番組の時刻はミリ秒で持つので、そろえる。
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	program := &faketuner.Program{
		ID: faketuner.ProgramID(network, service, vanishedEventID), EventID: vanishedEventID, ServiceID: service, NetworkID: network,
		StartAt: startAt.UnixMilli(), Duration: recordFor.Milliseconds(), IsFree: true,
		Name: "E2E の差し替えられる番組", Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
		RelatedItems: []*faketuner.RelatedItem{},
	}
	rec, err := s.recordProgram(ctx, serviceID, program)
	if err != nil {
		return err
	}
	// 放送が始まってから少し録った後に、上流が番組を別のイベントに差し替える。
	if err := sleep(ctx, time.Until(startAt.Add(20*time.Second))); err != nil {
		return err
	}
	if err := s.replaceOnAir(ctx, program); err != nil {
		return err
	}
	endAt := startAt.Add(recordFor)
	// 番組表では、古い番組を消えた時刻で終わらせ、消えた時刻を残す。
	err = s.eventually(ctx, "the vanished program is ended", stepTimeout, func(ctx context.Context) (bool, error) {
		var programEnd time.Time
		var vanished *time.Time
		err := s.pool.QueryRow(ctx, "SELECT end_at, vanished_at FROM programs WHERE service_id = $1 AND event_id = $2",
			serviceID, vanishedEventID).Scan(&programEnd, &vanished)
		if err != nil {
			return false, err
		}

		return vanished != nil && programEnd.Equal(*vanished) && programEnd.Before(endAt), nil
	})
	if err != nil {
		return err
	}
	if err := s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
		return err
	}

	return s.checkLostRecording(ctx, rec, endAt)
}

// replacedFromStart は、番組の予約で録っている番組を、放送中に上流がその番組の開始から始まる別のイベントに差し替えても、
// 予約のある番組を消さず、消えた時刻で終わらせ、録画が予定の終わりまで録って、番組を見失ったと記録することを確認する (設計書 3.3、#2910)。
func replacedFromStart(ctx context.Context, s *stack) error {
	serviceID, err := s.startRecordingStack(ctx)
	if err != nil {
		return err
	}
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	program := &faketuner.Program{
		ID: faketuner.ProgramID(network, service, replacedFromStartEventID), EventID: replacedFromStartEventID, ServiceID: service, NetworkID: network,
		StartAt: startAt.UnixMilli(), Duration: recordFor.Milliseconds(), IsFree: true,
		Name: "E2E の開始から差し替えられる番組", Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
		RelatedItems: []*faketuner.RelatedItem{},
	}
	rec, err := s.recordProgram(ctx, serviceID, program)
	if err != nil {
		return err
	}
	if err := sleep(ctx, time.Until(startAt.Add(20*time.Second))); err != nil {
		return err
	}
	// 上流が番組を同じ開始と終わりの別のイベントに差し替える。差し替えた番組が予定の開始を占める。
	if err := s.fake.RemoveProgram(program.ID); err != nil {
		return err
	}
	replacement := *program
	replacement.ID = faketuner.ProgramID(network, service, replacingFromStartEventID)
	replacement.EventID = replacingFromStartEventID
	replacement.Name = "E2E の開始から差し替えた番組"
	s.fake.AddProgram(&replacement)
	endAt := startAt.Add(recordFor)
	err = s.eventually(ctx, "the reserved program is ended, not deleted", stepTimeout, func(ctx context.Context) (bool, error) {
		var programEnd time.Time
		var vanished *time.Time
		err := s.pool.QueryRow(ctx, "SELECT end_at, vanished_at FROM programs WHERE service_id = $1 AND event_id = $2",
			serviceID, replacedFromStartEventID).Scan(&programEnd, &vanished)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, errors.New("the reserved program was deleted")
		}
		if err != nil {
			return false, err
		}

		return vanished != nil && programEnd.Equal(*vanished) && programEnd.Before(endAt), nil
	})
	if err != nil {
		return err
	}
	if err := s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
		return err
	}

	return s.checkLostRecording(ctx, rec, endAt)
}

// cancelledAfterStart は、終わりの未定なニュースを番組の予約で録っている間に、局がニュースの間の番組を取り消し、ニュースの後の番組を
// 別のイベントで出し直したら、ニュースの終わりを出し直した番組の開始とし、予約と録画もそこで終え、取り消した番組を番組表から消すことを確認する
// (設計書 3.3、4.6、#2910)。
func cancelledAfterStart(ctx context.Context, s *stack) error {
	serviceID, err := s.startRecordingStack(ctx)
	if err != nil {
		return err
	}
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	newProgram := func(eventID int, name string, startAt time.Time, duration time.Duration) *faketuner.Program {
		return &faketuner.Program{
			ID: faketuner.ProgramID(network, service, eventID), EventID: eventID, ServiceID: service, NetworkID: network,
			StartAt: startAt.UnixMilli(), Duration: duration.Milliseconds(), IsFree: true,
			Name: name, Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
			RelatedItems: []*faketuner.RelatedItem{},
		}
	}
	// Mirakurun は、終了時刻が未定の番組の長さを 1 ミリ秒で返す。
	news := newProgram(newsEventID, "E2E の臨時ニュース", startAt, time.Millisecond)
	cancelled := newProgram(cancelledEventID, "E2E の取り消される番組", startAt.Add(20*time.Second), 20*time.Second)
	// モックの番組表に初めからある番組は、30 分ごとに切り替わる。番組表を組み直すまでに次の番組が始まると、
	// ニュースの終わりを、出し直した番組ではなくその番組の開始と推し量るので、先に消しておく。
	s.fake.ForgetPrograms(network, service)
	s.fake.AddProgram(cancelled)
	rec, err := s.recordProgram(ctx, serviceID, news)
	if err != nil {
		return err
	}
	// ニュースは 45 秒で終わり、局は番組表を組み直す。上流は、取り消した番組とニュースを消し、ニュースの後の番組を出し直す。
	resumedAt := startAt.Add(45 * time.Second)
	if err := sleep(ctx, time.Until(startAt.Add(50*time.Second))); err != nil {
		return err
	}
	// 消したと届いたときに出し直した番組が上流にあるよう、先に足す。
	s.fake.AddProgram(newProgram(resumedEventID, "E2E の出し直した番組", resumedAt, recordFor))
	if err := s.fake.RemoveProgram(cancelled.ID); err != nil {
		return err
	}
	if err := s.fake.RemoveProgram(news.ID); err != nil {
		return err
	}
	err = s.eventually(ctx, "the news ends when the resumed program starts", stepTimeout, func(ctx context.Context) (bool, error) {
		var programEnd time.Time
		var undecided bool
		var vanished *time.Time
		err := s.pool.QueryRow(ctx, "SELECT end_at, end_undecided, vanished_at FROM programs WHERE service_id = $1 AND event_id = $2",
			serviceID, newsEventID).Scan(&programEnd, &undecided, &vanished)
		if err != nil {
			return false, err
		}

		return !undecided && vanished == nil && programEnd.Equal(resumedAt), nil
	})
	if err != nil {
		return err
	}
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID, cancelledEventID).Scan(&n); err != nil {
		return err
	}
	if n != 0 {
		return errors.New("the cancelled program is still in the guide")
	}
	err = s.eventually(ctx, "the reservation ends when the news ends", stepTimeout, func(ctx context.Context) (bool, error) {
		var end time.Time
		err := s.pool.QueryRow(ctx, "SELECT end_at FROM reservations WHERE id = $1", rec.reservationID).Scan(&end)

		return end.Equal(resumedAt), err
	})
	if err != nil {
		return err
	}

	return s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1)
}

// startRecordingStack は、マイグレーションを流し、neko と mikan を 1 つ立て、番組表を取り込んだ最初のサービスの ID を返す。
func (s *stack) startRecordingStack(ctx context.Context) (int64, error) {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return 0, err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return 0, err
	}
	mikan, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return 0, err
	}
	if err := s.waitForAlive(ctx, mikan); err != nil {
		return 0, err
	}

	return s.firstService(ctx)
}

// replacedProgram は、録画中に局が同じイベント ID のまま番組名を変えて別の番組に差し替えたら、録画は差し替わった番組を録り終え、
// 予約を作ったときの番組名を残して、完了の通知で本来の番組が録画されなかったことを伝えることを確認する (#2908)。
func replacedProgram(ctx context.Context, s *stack) error {
	if err := s.migrate(ctx, s.opts.kotatsu); err != nil {
		return err
	}
	if _, err := s.start(ctx, s.opts.kotatsu, "neko"); err != nil {
		return err
	}
	mikan, err := s.start(ctx, s.opts.kotatsu, "mikan")
	if err != nil {
		return err
	}
	if err := s.waitForAlive(ctx, mikan); err != nil {
		return err
	}
	serviceID, err := s.firstService(ctx)
	if err != nil {
		return err
	}
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	const reservedName, replacedName = "E2E のドキュメンタリー", "E2E のニュース"
	program := &faketuner.Program{
		ID: faketuner.ProgramID(network, service, replacedEventID), EventID: replacedEventID, ServiceID: service, NetworkID: network,
		StartAt: startAt.UnixMilli(), Duration: recordFor.Milliseconds(), IsFree: true,
		Name: reservedName, Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
		RelatedItems: []*faketuner.RelatedItem{},
	}
	rec, err := s.recordProgram(ctx, serviceID, program)
	if err != nil {
		return err
	}
	// 放送が始まってから少し録った後に、局が同じイベント ID のまま番組名をニュースに変える。
	if err := sleep(ctx, time.Until(startAt.Add(20*time.Second))); err != nil {
		return err
	}
	if err := s.fake.RenameProgram(program.ID, replacedName); err != nil {
		return err
	}
	// 予約の追従が、予約と録画の番組名を書き換えても、予約を作ったときの番組名は残す。
	err = s.eventually(ctx, "the recording follows the new name", stepTimeout, func(ctx context.Context) (bool, error) {
		var name string
		var reserved *string
		err := s.pool.QueryRow(ctx, "SELECT name, reserved_name FROM recordings WHERE reservation_id = $1", rec.reservationID).Scan(&name, &reserved)

		return name == replacedName && reserved != nil && *reserved == reservedName, err
	})
	if err != nil {
		return err
	}
	if err := s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
		return err
	}
	var replaced *string
	err = s.pool.QueryRow(ctx, `SELECT e.payload->>'replacedProgramName' FROM notification_events e
		JOIN recordings r ON e.payload->>'recordingId' = r.id::text
		WHERE e.kind = 'recording_completed' AND r.reservation_id = $1 ORDER BY e.occurred_at DESC LIMIT 1`, rec.reservationID).Scan(&replaced)
	if err != nil {
		return fmt.Errorf("failed to read the completion notification: %w", err)
	}
	if replaced == nil {
		return fmt.Errorf("the completion notification does not say the replaced program; want %q", reservedName)
	}
	if *replaced != reservedName {
		return fmt.Errorf("the completion notification says the replaced program is %q; want %q", *replaced, reservedName)
	}

	return nil
}

// recordProgram は、番組 program をモックのチューナーサーバーに足し、番組表に取り込まれたら番組の予約を作り、録画が始まるまで待つ。
// 返す録画の endAt は、割り当てが決めた予定の終わり (終わりのマージンを含む)。
func (s *stack) recordProgram(ctx context.Context, serviceID int64, program *faketuner.Program) (*recording, error) {
	s.fake.AddProgram(program)
	err := s.eventually(ctx, "the program is imported", stepTimeout, func(ctx context.Context) (bool, error) {
		var n int
		err := s.pool.QueryRow(ctx, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID, program.EventID).Scan(&n)

		return n == 1, err
	})
	if err != nil {
		return nil, err
	}
	clk := clock.Real{}
	reservation, _, err := reserve.NewReservations(clk, audit.NewRecorder(clk)).CreateProgram(ctx, s.pool, audit.System("e2e"), &reserve.ProgramInput{
		ServiceID: serviceID, EventID: int64(program.EventID), FollowEventRelay: false, Overrides: nil, EnableExisting: false,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to reserve: %w", err)
	}
	rec := &recording{reservationID: reservation.ID, endAt: time.Time{}, holder: ""}
	err = s.eventually(ctx, "the reservation is assigned", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		var planned *time.Time
		err := s.pool.QueryRow(ctx, "SELECT planned_end_at FROM reservations WHERE id = $1", reservation.ID).Scan(&planned)
		if err != nil || planned == nil {
			return false, err
		}
		rec.endAt = *planned

		return true, nil
	})
	if err != nil {
		return nil, err
	}
	err = s.eventually(ctx, "a mikan starts recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)

		return err == nil && state.segments > 0, err
	})
	if err != nil {
		return nil, err
	}

	return rec, nil
}

// replaceOnAir は、放送中の番組 program を上流から消し、今から元の終わりまでの別のイベントの番組に差し替える。
// ニュースの延長などで差し替えたときと同じく、program の remove と create のイベントを送る。
func (s *stack) replaceOnAir(ctx context.Context, program *faketuner.Program) error {
	now := time.Now().Truncate(time.Millisecond)
	if err := s.fake.RemoveProgram(program.ID); err != nil {
		return err
	}
	replacement := *program
	replacement.ID = faketuner.ProgramID(program.NetworkID, program.ServiceID, replacingEventID)
	replacement.EventID = replacingEventID
	replacement.StartAt = now.UnixMilli()
	replacement.Duration = program.StartAt + program.Duration - replacement.StartAt
	replacement.Name = "E2E の差し替えた番組"
	s.fake.AddProgram(&replacement)
	s.logger.InfoContext(ctx, "replaced the program on air", slog.Time("at", now))

	return nil
}

// checkLostRecording は、録画 rec の予約の終わりが番組の元の終わり endAt のままで、録画が予定の終わりまで録り、
// 番組を見失ったと記録したことを確認する。
func (s *stack) checkLostRecording(ctx context.Context, rec *recording, endAt time.Time) error {
	var reservationEnd time.Time
	var recordedUntil *time.Time
	var lost bool
	err := s.pool.QueryRow(ctx, `SELECT r.end_at, rec.recorded_until, rec.program_lost
		FROM reservations r JOIN recordings rec ON rec.reservation_id = r.id WHERE r.id = $1`, rec.reservationID).
		Scan(&reservationEnd, &recordedUntil, &lost)
	if err != nil {
		return fmt.Errorf("failed to read the recording: %w", err)
	}
	if !reservationEnd.Equal(endAt) {
		return fmt.Errorf("the reservation ends at %s; want %s", reservationEnd, endAt)
	}
	if recordedUntil == nil || recordedUntil.Before(rec.endAt.Add(-5*time.Second)) {
		return fmt.Errorf("the recording stopped at %v before the planned end %s", recordedUntil, rec.endAt)
	}
	if !lost {
		return errors.New("the recording does not record that the program was lost")
	}

	return nil
}

// firstService は、番組表を取り込むのを待ってから、最初のサービスの ID を返す。
func (s *stack) firstService(ctx context.Context) (int64, error) {
	var serviceID int64
	err := s.eventually(ctx, "the services are imported", stepTimeout, func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, "SELECT id FROM services ORDER BY id LIMIT 1").Scan(&serviceID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return err == nil, err
	})

	return serviceID, err
}

// stack は、1 つの場面の、DB、モックのチューナーサーバー、kotatsu のプロセス。
type stack struct {
	logger *slog.Logger
	opts   *options
	dir    string
	// root は、dir を開いたもの。ログのファイルを、dir の外に作らないようにする。
	root  *os.Root
	url   string
	pool  *pgxpool.Pool
	tuner *httptest.Server
	// fake は、tuner のモックのチューナーサーバー。場面が EPG を変えるのに使う。
	fake      *faketuner.Server
	processes []*process
	// environ は、場面が kotatsu のプロセスに足す環境変数。
	environ []string
}

func newStack(ctx context.Context, logger *slog.Logger, opts *options, name string, ts []byte) (*stack, error) {
	dir := filepath.Join(opts.work, name)
	for _, sub := range []string{"recordings", "data"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("failed to create the directory: %w", err)
		}
	}
	dbURL, err := createDatabase(ctx, opts.databaseURL, "kotatsu_e2e_"+strings.ReplaceAll(name, "-", "_"))
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to the database: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		pool.Close()

		return nil, fmt.Errorf("failed to open the work directory: %w", err)
	}
	fake := faketuner.New(faketuner.DefaultOptions(time.Now(), ts))
	tuner := httptest.NewServer(fake)

	return &stack{
		logger: logger, opts: opts, dir: dir, root: root, url: dbURL, pool: pool, tuner: tuner, fake: fake, processes: []*process{},
		environ: []string{},
	}, nil
}

// createDatabase は、admin の PostgreSQL に、名前 name の空の DB を作り直し、その DB の URL を返す。
func createDatabase(ctx context.Context, admin, name string) (string, error) {
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return "", fmt.Errorf("failed to connect to the database: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
		return "", fmt.Errorf("failed to drop the database: %w", err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		return "", fmt.Errorf("failed to create the database: %w", err)
	}

	return replaceDatabase(admin, name)
}

// replaceDatabase は、URL admin の DB の名前を name にした URL を返す。
func replaceDatabase(admin, name string) (string, error) {
	u, err := url.Parse(admin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("the database URL must be a URL: %q", admin)
	}
	u.Path = "/" + name
	u.RawPath = ""

	return u.String(), nil
}

func (s *stack) close(ctx context.Context) {
	for _, p := range s.processes {
		if err := p.kill(); err != nil {
			s.logger.WarnContext(ctx, "failed to stop a process", slog.Any("error", err))
		}
	}
	s.tuner.Close()
	s.pool.Close()
	if err := s.root.Close(); err != nil {
		s.logger.WarnContext(ctx, "failed to close the work directory", slog.Any("error", err))
	}
}

func (s *stack) exec(ctx context.Context, sql string, args ...any) error {
	if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("failed to run %q: %w", sql, err)
	}

	return nil
}

// migrate は、binary の kotatsu migrate を流す。
func (s *stack) migrate(ctx context.Context, binary string) error {
	cmd := exec.CommandContext(ctx, binary, "migrate")
	cmd.Env = s.env("127.0.0.1:0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("kotatsu migrate failed: %w\n%s", err, out)
	}

	return nil
}

// env は、kotatsu のプロセスに渡す環境変数を返す。mikan は、同じプールとデータディレクトリを共有する。
func (s *stack) env(listen string) []string {
	environ := append(os.Environ(),
		"KOTATSU_DATABASE_URL="+s.url,
		"KOTATSU_AUTH_SECRET_KEY=kotatsu-e2e-only-secret-key-do-not-use",
		"KOTATSU_TUNER_URL="+s.tuner.URL+"/",
		"KOTATSU_STORAGE_POOLS=main="+filepath.Join(s.dir, "recordings"),
		"KOTATSU_STORAGE_DATA_DIR="+filepath.Join(s.dir, "data"),
		"KOTATSU_SERVER_LISTEN="+listen,
		"KOTATSU_METRICS_LISTEN=127.0.0.1:0",
	)

	return append(environ, s.environ...)
}

// process は、kotatsu のロールのプロセス。
type process struct {
	name    string
	address string
	cmd     *exec.Cmd
	done    chan error
}

// start は、binary の role を、空いているポートで待ち受けさせて起動する。
func (s *stack) start(ctx context.Context, binary, role string) (*process, error) {
	return s.startOn(ctx, binary, role, s.url)
}

// startOn は、start と同じく起動し、DB には dbURL でつながせる。
func (s *stack) startOn(ctx context.Context, binary, role, dbURL string) (*process, error) {
	address, err := s.freeAddress(ctx)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%s-%d", role, len(s.processes)+1)
	log, err := s.root.Create(name + ".log")
	if err != nil {
		return nil, fmt.Errorf("failed to create the log file: %w", err)
	}
	// 止めるのは、SIGTERM を送る terminate か、場面を終えるときの kill である。ctx が終わったら (割り込み)、止める。
	cmd := exec.CommandContext(ctx, binary, role)
	// 同じ名前の環境変数は、後に書いたものが使われる。
	cmd.Env = append(s.env(address), "KOTATSU_DATABASE_URL="+dbURL)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		_ = log.Close()

		return nil, fmt.Errorf("failed to start %s: %w", name, err)
	}
	p := &process{name: name, address: address, cmd: cmd, done: make(chan error, 1)}
	go func() {
		p.done <- cmd.Wait()
		_ = log.Close()
	}()
	s.processes = append(s.processes, p)
	s.logger.InfoContext(ctx, "started a process", slog.String("process", name), slog.String("binary", binary), slog.String("address", address))

	return p, nil
}

// freeAddress は空いているポートのアドレスを返す。空きを確認してからプロセスが使うまでの間に取られないよう、次のように選ぶ。
//   - ポート 0 で待ち受けるソケット (neko と mikan のメトリクスなど) や外へつなぐ接続に OS が割り当てる範囲を避ける。
//   - 次に起動するプロセスにも同じポートを選ばないよう、この場面で既に選んだものを避ける。
//
// 同じ範囲のポートを番号で指定して待ち受けるほかのプログラムには、確認した後に取られることがある。
func (s *stack) freeAddress(ctx context.Context) (string, error) {
	var config net.ListenConfig
	var lastErr error
	// 同じマシンで同時に流すほかの e2erecording と同じポートから探し始めないよう、プロセス ID でずらす。
	// プロセス ID が隣り合うことが多いので、1 つの場面で起動するプロセスの数より大きい間隔を空ける。
	start := os.Getpid()*addressStride + len(s.processes)
	for i := range addressPorts {
		address := fmt.Sprintf("127.0.0.1:%d", firstAddressPort+(start+i)%addressPorts)
		if slices.ContainsFunc(s.processes, func(p *process) bool { return p.address == address }) {
			continue
		}
		ln, err := config.Listen(ctx, "tcp", address)
		if err != nil {
			lastErr = err

			continue
		}
		if err := ln.Close(); err != nil {
			return "", fmt.Errorf("failed to release a free port: %w", err)
		}

		return address, nil
	}

	return "", fmt.Errorf("failed to find a free port: %w", lastErr)
}

// terminate は、プロセスに SIGTERM を送る。Kubernetes が Pod を止めるときと同じ。
func (p *process) terminate() error {
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		return fmt.Errorf("failed to stop %s: %w", p.name, err)
	}

	return nil
}

// crash は、プロセスを SIGKILL で止める。引き継ぎも登録簿から外れることもせずに、落ちたことにする。
func (p *process) crash() error {
	if err := p.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		return fmt.Errorf("failed to kill %s: %w", p.name, err)
	}

	return nil
}

// wait は、プロセスが終わるまで、timeout まで待つ。
func (p *process) wait(timeout time.Duration) error {
	select {
	case err := <-p.done:
		p.done <- err
		if err != nil {
			return fmt.Errorf("%s exited with an error: %w", p.name, err)
		}

		return nil
	case <-time.After(timeout):
		return fmt.Errorf("%s did not stop in %s", p.name, timeout)
	}
}

// exited は、プロセスが終わったかどうかを返す。
func (p *process) exited() bool {
	select {
	case err := <-p.done:
		p.done <- err

		return true
	default:
		return false
	}
}

// kill は、まだ動いていれば、プロセスを止める。
func (p *process) kill() error {
	select {
	case err := <-p.done:
		p.done <- err

		return nil
	default:
	}
	if err := p.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("failed to kill %s: %w", p.name, err)
	}
	// 止めたので終わり方は問わないが、wait でまた読めるよう、戻しておく。
	err := <-p.done
	p.done <- err

	return nil
}

// recording は、録画している予約。
type recording struct {
	reservationID uuid.UUID
	endAt         time.Time
	// holder は、録画を始めた mikan の、登録簿のアドレス。
	holder string
}

// reserveAndRecord は、番組表を取り込み、mikan がそろうのを待ってから、すぐに始まる時刻予約を作り、録画が始まるまで待つ。
func (s *stack) reserveAndRecord(ctx context.Context) (*recording, error) {
	rec, err := s.reserve(ctx, leadTime, recordFor)
	if err != nil {
		return nil, err
	}
	err = s.eventually(ctx, "a mikan starts recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)
		if err != nil {
			return false, err
		}
		if state.segments == 0 || state.holder == "" {
			return false, nil
		}
		rec.holder = state.holder

		return true, nil
	})
	if err != nil {
		return nil, err
	}
	s.logger.InfoContext(ctx, "a mikan started recording", slog.String("holder", rec.holder))
	// 引き継ぐ前に、少し録っておく。
	time.Sleep(10 * time.Second)

	return rec, nil
}

// reserve は、番組表を取り込むのを待ってから、lead 後に始まり、length の長さの時刻予約を作る。
func (s *stack) reserve(ctx context.Context, lead, length time.Duration) (*recording, error) {
	serviceID, err := s.firstService(ctx)
	if err != nil {
		return nil, err
	}
	clk := clock.Real{}
	startAt := time.Now().Add(lead).Truncate(time.Second)
	reservation, err := reserve.NewReservations(clk, audit.NewRecorder(clk)).CreateTime(ctx, s.pool, audit.System("e2e"), &reserve.TimeInput{
		ServiceID: serviceID, StartAt: startAt, EndAt: startAt.Add(length), Name: "E2E の録画", Overrides: nil,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to reserve: %w", err)
	}

	return &recording{reservationID: reservation.ID, endAt: startAt.Add(length), holder: ""}, nil
}

// assignmentHolder は、予約の録画を担当する mikan の、登録簿のアドレスを返す。担当の行がないか、誰も担当を持っていなければ空。
func (s *stack) assignmentHolder(ctx context.Context, rec *recording) (string, error) {
	var address string
	err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT i.address FROM recording_assignments a JOIN instances i ON i.id = a.holder AND i.role = 'mikan'
		WHERE a.reservation_id = $1), '')`, rec.reservationID).Scan(&address)
	if err != nil {
		return "", fmt.Errorf("failed to read the assignment: %w", err)
	}

	return address, nil
}

// recordingState は、録画と担当の状態。
type recordingState struct {
	state         string
	failureReason string
	segments      int
	// drops と judgedDrops は、録画のドロップの数と、判定対象のドロップ (映像と音声) の数。bytes は、セグメントの大きさの合計。
	drops, judgedDrops, bytes int64
	// holder は、担当の mikan の登録簿のアドレス。誰も担当を持っていなければ空。
	holder string
}

func (s *stack) state(ctx context.Context, rec *recording) (*recordingState, error) {
	var state recordingState
	err := s.pool.QueryRow(ctx, `SELECT r.state, coalesce(r.failure_reason, ''),
		(SELECT count(*) FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment'),
		r.drops, r.judged_drops,
		(SELECT coalesce(sum(f.size), 0) FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment'),
		coalesce((SELECT i.address FROM recording_assignments a JOIN instances i ON i.id = a.holder AND i.role = 'mikan'
			WHERE a.reservation_id = r.reservation_id), '')
		FROM recordings r WHERE r.reservation_id = $1`, rec.reservationID).
		Scan(&state.state, &state.failureReason, &state.segments, &state.drops, &state.judgedDrops, &state.bytes, &state.holder)
	if errors.Is(err, pgx.ErrNoRows) {
		return &recordingState{state: "", failureReason: "", segments: 0, drops: 0, judgedDrops: 0, bytes: 0, holder: ""}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the recording: %w", err)
	}

	return &state, nil
}

// waitForAlive は、mikan が登録簿に載るまで待つ。
func (s *stack) waitForAlive(ctx context.Context, p *process) error {
	return s.eventually(ctx, p.name+" is registered", stepTimeout, func(ctx context.Context) (bool, error) {
		if p.exited() {
			return false, fmt.Errorf("%s exited", p.name)
		}
		var n int
		err := s.pool.QueryRow(ctx, "SELECT count(*) FROM instances WHERE role = 'mikan' AND address = $1", p.address).Scan(&n)

		return n > 0, err
	})
}

// segments は、録画のセグメントの数を返す。録っている mikan を止める前に読み、引き継いだ mikan が書き始めたかの基準にする。
func (s *stack) segments(ctx context.Context, rec *recording) (int, error) {
	state, err := s.state(ctx, rec)
	if err != nil {
		return 0, err
	}

	return state.segments, nil
}

// waitForTakeOver は、mikan to が録画を引き継ぎ、セグメントが before より増えるまで待つ。その間に録画が失敗になったら、失敗にする。
func (s *stack) waitForTakeOver(ctx context.Context, rec *recording, before int, to *process) error {
	return s.waitForTakeOverBy(ctx, rec, before, to, nil)
}

// waitForTakeOverBy は、waitForTakeOver と同じく待つ。待つ間に、mikan not (nil でなければ) が担当を取ったら、失敗にする。
func (s *stack) waitForTakeOverBy(ctx context.Context, rec *recording, before int, to, not *process) error {
	err := s.eventually(ctx, to.name+" takes over the recording", stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)
		if err != nil {
			return false, err
		}
		if state.state == "failed" {
			return false, fmt.Errorf("the recording failed during the handover: %s", state.failureReason)
		}
		if not != nil && state.holder == not.address {
			return false, fmt.Errorf("%s took over the recording", not.name)
		}

		return state.holder == to.address && state.segments > before, nil
	})
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "the recording was taken over", slog.String("mikan", to.name))

	return nil
}

// ensureNotHeldBy は、d の間、mikan p が録画の担当を取らないことを確認する。
func (s *stack) ensureNotHeldBy(ctx context.Context, rec *recording, p *process, d time.Duration) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		state, err := s.state(ctx, rec)
		if err != nil {
			return err
		}
		if state.holder == p.address {
			return fmt.Errorf("%s took over the recording", p.name)
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return err
		}
	}

	return nil
}

// waitForCompletion は、予定の終わりの後に録画が終わるまで待ち、完了 (completed か completed_with_errors) になったこと、
// 引き継いで分かれたセグメントがあることを確認する。
func (s *stack) waitForCompletion(ctx context.Context, rec *recording) error {
	return s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 2)
}

// waitForEnd は、予定の終わりの後に録画が終わるまで待ち、状態が states のどれかで、セグメントが minSegments 以上あることを確認する。
func (s *stack) waitForEnd(ctx context.Context, rec *recording, states []string, minSegments int) error {
	var final *recordingState
	err := s.eventually(ctx, "the recording finishes", max(time.Until(rec.endAt), 0)+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)
		if err != nil {
			return false, err
		}
		final = state

		return state.state != stateRecording, nil
	})
	if err != nil {
		return err
	}
	if !slices.Contains(states, final.state) {
		return fmt.Errorf("the recording ended as %s (%s)", final.state, final.failureReason)
	}
	if final.segments < minSegments {
		return fmt.Errorf("the recording has %d segments; the mikan that took over did not record", final.segments)
	}
	// モックのチューナーサーバーは同じ TS を繰り返して流すので、つなぎ目でドロップが出る。周回の数と比較できるよう、ログに出す。
	s.logger.InfoContext(ctx, "the recording finished", slog.String("state", final.state), slog.Int("segments", final.segments),
		slog.Int64("drops", final.drops), slog.Int64("judged_drops", final.judgedDrops), slog.Int64("bytes", final.bytes))

	return nil
}

// anyColumn は、テーブル table の、主キーでないカラムの 1 つを返す。
func (s *stack) anyColumn(ctx context.Context, table string) (string, error) {
	var column string
	err := s.pool.QueryRow(ctx, `SELECT column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = $1 AND column_name <> 'id' ORDER BY ordinal_position LIMIT 1`, table).Scan(&column)
	if err != nil {
		return "", fmt.Errorf("failed to find a column of %s: %w", table, err)
	}

	return column, nil
}

// eventually は、check が true を返すまで、timeout まで読み直す。check がエラーを返したら、待たずに返す。
func (s *stack) eventually(ctx context.Context, what string, timeout time.Duration, check func(ctx context.Context) (bool, error)) error {
	deadline := time.Now().Add(timeout)
	for {
		ok, err := check(ctx)
		if err != nil {
			return fmt.Errorf("while waiting until %s: %w", what, err)
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting until %s", what)
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
		return nil
	}
}
