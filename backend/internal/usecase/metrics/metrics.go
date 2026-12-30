// Package metrics は、/metrics で公開する Kotatsu のメトリクスを集める (設計書 11.3)。
//
// 録画、予約、チューナー、保存先プール、ジョブのキュー、タイムシフトのバッファは、どのインスタンスからも同じ DB を読むので、どのインスタンスの /metrics も、クラスター全体の同じ値を返す。
// 集計するときは、インスタンスをまたいで足さず、max などで 1 つにまとめる。
// OTLP では、これらをクラスターの範囲として、neko のリースを持つインスタンスだけが送る (#962)。
// ラベルには、番組名のように視聴の傾向が分かる値を入れない。
package metrics

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

const (
	// Namespace は、Kotatsu のメトリクスの名前の接頭辞。
	Namespace = "kotatsu"
	// collectTimeout は、1 回の収集で DB を読む時間の上限。
	collectTimeout = 5 * time.Second
	// leaseName は、neko のリースの名前。neko を読み込むと循環するので、同じ値を持つ。
	leaseName = "neko"
)

// FailureCountsCreated は、kotatsu_recording_failures_total の作成の時刻を返す。失敗の累計を数え始めたバージョンの日付で、どのインスタンスでも変わらない。
// 管理者が累計を 0 に戻した理由は、戻した日時を作成の時刻にする (#1035)。
// 値は DB に持つので、送るインスタンスが替わっても続く。作成の時刻も同じにして、OTLP の受け手がカウンターのリセットとみなさないようにする (#962)。
func FailureCountsCreated() time.Time {
	return time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
}

// DBCollector は、DB から、録画、予約、担当、チューナー、保存先プール、River のキュー、タイムシフトのバッファの状態を、収集のたびに読む。
// どのインスタンスでも同じ値になるものだけを集める。neko のリースを持っているかは、LeaderCollector で集める。
type DBCollector struct {
	pool   *pgxpool.Pool
	clock  clock.Clock
	logger *slog.Logger

	recordings       *prometheus.Desc
	failures         *prometheus.Desc
	failuresTotal    *prometheus.Desc
	lastFailure      *prometheus.Desc
	activePackets    *prometheus.Desc
	activeBitrate    *prometheus.Desc
	reservations     *prometheus.Desc
	assignments      *prometheus.Desc
	tuners           *prometheus.Desc
	poolBytes        *prometheus.Desc
	poolThreshold    *prometheus.Desc
	poolMeasured     *prometheus.Desc
	poolMeasuredAge  *prometheus.Desc
	jobs             *prometheus.Desc
	timeshiftBuffer  *prometheus.Desc
	collectionErrors *prometheus.Desc
}

var _ prometheus.Collector = new(DBCollector)

// liveStatsFreshness は、録画中の録画の様子を、今の値とみなす長さ (#829)。mikan は 10 秒ごとに書くので、その 3 回分にする。
const liveStatsFreshness = 30 * time.Second

// NewDBCollector は DBCollector を返す。
func NewDBCollector(pool *pgxpool.Pool, clk clock.Clock, logger *slog.Logger) *DBCollector {
	desc := func(name, help string, labels ...string) *prometheus.Desc {
		return prometheus.NewDesc(prometheus.BuildFQName(Namespace, "", name), help, labels, nil)
	}

	return &DBCollector{
		pool: pool, clock: clk, logger: logger,
		recordings:       desc("recordings", "Number of recordings by state.", "state"),
		failures:         desc("recording_failures", "Number of failed recordings by failure reason.", "reason"),
		failuresTotal:    desc("recording_failures_total", "Number of recordings that have failed, by failure reason. Deleting recordings does not decrease it.", "reason"),
		lastFailure:      desc("recording_last_failure_timestamp_seconds", "Time when a recording last failed, by failure reason.", "reason"),
		activePackets:    desc("recording_active_packets", "Dropped, errored, and scrambled packets of the recordings in progress.", "kind"),
		activeBitrate:    desc("recording_active_bitrate_bps", "Sum of the latest bitrates of the recordings in progress, in bits per second."),
		reservations:     desc("reservations", "Number of reservations that have not ended, by assignment state, or disabled.", "state"),
		assignments:      desc("recording_assignments", "Number of recording assignments by state.", "state"),
		tuners:           desc("tuners", "Whether each tuner of the tuner server is in the state (1) or not (0).", "index", "name", "remote", "state"),
		poolBytes:        desc("storage_pool_bytes", "Size and available space of the storage pools, as last measured by the capacity check.", "pool", "kind"),
		poolThreshold:    desc("storage_pool_threshold_bytes", "Free space that the capacity check keeps in the storage pools by deleting old recordings. 0 means it deletes nothing.", "pool"),
		poolMeasured:     desc("storage_pool_last_measured_timestamp_seconds", "Time when the capacity check last measured the storage pools.", "pool"),
		poolMeasuredAge:  desc("storage_pool_measurement_age_seconds", "Seconds since the capacity check last measured the storage pools.", "pool"),
		jobs:             desc("river_jobs", "Number of River jobs waiting or running, by queue and state.", "queue", "state"),
		timeshiftBuffer:  desc("timeshift_buffer_seconds", "Length of the timeshift buffer, from the start of the oldest chunk to the end of the newest, by configured service. 0 if no chunk is buffered.", "service_id"),
		collectionErrors: desc("metrics_collection_errors", "Number of metric groups that could not be read from the database in this scrape."),
	}
}

// Describe は、集めるメトリクスの説明を送る。
func (c *DBCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{
		c.recordings, c.failures, c.failuresTotal, c.lastFailure, c.activePackets, c.activeBitrate, c.reservations, c.assignments, c.tuners, c.poolBytes, c.poolThreshold, c.poolMeasured, c.poolMeasuredAge, c.jobs, c.timeshiftBuffer, c.collectionErrors,
	} {
		ch <- d
	}
}

// Collect は、DB を読んでメトリクスを送る。読めなかったグループは送らず、その数を metrics_collection_errors で示す。
func (c *DBCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), collectTimeout)
	defer cancel()

	failed := 0
	for _, collect := range []func(context.Context, chan<- prometheus.Metric) error{
		c.collectRecordings, c.collectReservations, c.collectAssignments, c.collectTuners, c.collectStoragePools, c.collectJobs, c.collectTimeshift,
	} {
		if err := collect(ctx, ch); err != nil {
			c.logger.WarnContext(ctx, "failed to collect metrics", slog.Any("error", err))
			failed++
		}
	}
	ch <- prometheus.MustNewConstMetric(c.collectionErrors, prometheus.GaugeValue, float64(failed))
}

func (c *DBCollector) collectRecordings(ctx context.Context, ch chan<- prometheus.Metric) error {
	q := sqlc.New(c.pool)
	states, err := q.CountRecordingsByState(ctx)
	if err != nil {
		return err
	}
	for _, row := range states {
		ch <- prometheus.MustNewConstMetric(c.recordings, prometheus.GaugeValue, float64(row.Count), row.State.String())
	}
	reasons, err := q.CountRecordingFailures(ctx)
	if err != nil {
		return err
	}
	for _, row := range reasons {
		ch <- prometheus.MustNewConstMetric(c.failures, prometheus.GaugeValue, float64(row.Count), row.Reason)
	}
	// 失敗の累計は、録画を消しても減らない (#960)。一度も失敗していない理由は、累計を 0 で送り、時刻は送らない。
	counts, err := q.ListRecordingFailureCounts(ctx)
	if err != nil {
		return err
	}
	for _, row := range counts {
		// 管理者が累計を 0 に戻したら、戻した日時を作成の時刻にし、受け手にカウンターのリセットを伝える (#1035)。
		created := FailureCountsCreated()
		if row.ResetAt != nil {
			created = *row.ResetAt
		}
		ch <- prometheus.MustNewConstMetricWithCreatedTimestamp(c.failuresTotal, prometheus.CounterValue, float64(row.Count), created, row.Reason.String())
		if row.LastFailedAt != nil {
			ch <- prometheus.MustNewConstMetric(c.lastFailure, prometheus.GaugeValue, float64(row.LastFailedAt.Unix()), row.Reason.String())
		}
	}
	packets, err := q.SumActiveRecordingPackets(ctx)
	if err != nil {
		return err
	}
	for kind, value := range map[string]int64{"drop": packets.Drops, "error": packets.Errors, "scrambled": packets.Scrambled} {
		ch <- prometheus.MustNewConstMetric(c.activePackets, prometheus.GaugeValue, float64(value), kind)
	}
	// 録画中の録画の直近のビットレートの合計 (#829)。書いたバイト数の合計は、録画を終えると減り、rate() が実際にはない増加を出すので、
	// mikan が計測したビットレートを足して出す。
	bitrate, err := q.SumActiveRecordingBitrate(ctx, c.clock.Now().Add(-liveStatsFreshness))
	if err != nil {
		return err
	}
	ch <- prometheus.MustNewConstMetric(c.activeBitrate, prometheus.GaugeValue, float64(bitrate))

	return nil
}

// collectReservations は、予約を状態ごとに数える。件数が 0 の状態も送り、系列が途切れないようにする。
func (c *DBCollector) collectReservations(ctx context.Context, ch chan<- prometheus.Metric) error {
	row, err := sqlc.New(c.pool).CountReservationsByState(ctx, c.clock.Now())
	if err != nil {
		return err
	}
	for state, value := range map[string]int64{
		"ok": row.Ok, "partial": row.Partial, "conflict": row.Conflict, "pending": row.Pending, "disabled": row.Disabled,
	} {
		ch <- prometheus.MustNewConstMetric(c.reservations, prometheus.GaugeValue, float64(value), state)
	}

	return nil
}

func (c *DBCollector) collectAssignments(ctx context.Context, ch chan<- prometheus.Metric) error {
	rows, err := sqlc.New(c.pool).CountRecordingAssignmentsByState(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		ch <- prometheus.MustNewConstMetric(c.assignments, prometheus.GaugeValue, float64(row.Count), row.State.String())
	}

	return nil
}

// collectTuners は、チューナーと状態の組ごとに、当てはまれば 1、当てはまらなければ 0 を送る (#3332)。
// 0 も送るのは、状態が変わっても系列が途切れないようにするため。同じ名前のチューナーが 2 本あってもラベルの組が重ならないよう、番号も付ける。
func (c *DBCollector) collectTuners(ctx context.Context, ch chan<- prometheus.Metric) error {
	tuners, err := sqlc.New(c.pool).ListTuners(ctx)
	if err != nil {
		return err
	}
	for _, tuner := range tuners {
		// 故障は、使えるかどうかより先に見る。
		current := "unavailable"
		switch {
		case tuner.IsFault:
			current = "fault"
		case tuner.IsAvailable:
			current = "available"
		}
		for _, state := range []string{"available", "unavailable", "fault"} {
			value := 0.0
			if state == current {
				value = 1
			}
			ch <- prometheus.MustNewConstMetric(c.tuners, prometheus.GaugeValue, value,
				strconv.FormatInt(tuner.TunerIndex, 10), tuner.Name, strconv.FormatBool(tuner.IsRemote), state)
		}
	}

	return nil
}

// collectStoragePools は、容量の管理が計測して残した、保存先プールの容量と空き容量を送る (#957)。計測していないプールは送らない。
// 計測した時刻と、それから経った秒数を送るので、容量の管理が止まって値が古くなったことが分かる。
// 経った秒数は、今の時刻を返す関数 (PromQL の time()) のない OTLP の送り先でも監視できるように送る (#2010)。
func (c *DBCollector) collectStoragePools(ctx context.Context, ch chan<- prometheus.Metric) error {
	rows, err := sqlc.New(c.pool).ListStoragePoolMeasurements(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		ch <- prometheus.MustNewConstMetric(c.poolBytes, prometheus.GaugeValue, float64(row.TotalBytes), row.ID, "total")
		ch <- prometheus.MustNewConstMetric(c.poolBytes, prometheus.GaugeValue, float64(row.FreeBytes), row.ID, "available")
		ch <- prometheus.MustNewConstMetric(c.poolThreshold, prometheus.GaugeValue, float64(row.MinFreeBytes), row.ID)
		ch <- prometheus.MustNewConstMetric(c.poolMeasured, prometheus.GaugeValue, float64(row.MeasuredAt.Unix()), row.ID)
		ch <- prometheus.MustNewConstMetric(c.poolMeasuredAge, prometheus.GaugeValue, max(c.clock.Now().Sub(row.MeasuredAt).Seconds(), 0), row.ID)
	}

	return nil
}

// collectJobs は、River のジョブのうち、待っているものと動いているものを数える。River のテーブルは sqlc のスキーマにないので、直接読む。
func (c *DBCollector) collectJobs(ctx context.Context, ch chan<- prometheus.Metric) error {
	rows, err := c.pool.Query(ctx, `SELECT queue, state::text, count(*) FROM river_job
		WHERE state IN ('available', 'scheduled', 'retryable', 'running') GROUP BY queue, state`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var queue, state string
		var count int64
		if err := rows.Scan(&queue, &state, &count); err != nil {
			return err
		}
		ch <- prometheus.MustNewConstMetric(c.jobs, prometheus.GaugeValue, float64(count), queue, state)
	}

	return rows.Err()
}

// collectTimeshift は、タイムシフトで録るチャンネルごとに、バッファの長さを送る。ラベルの数は、録るチャンネルの数に抑える。
// チャンクがまだないチャンネルも 0 として送り、系列が途切れないようにする。外したチャンネルのチャンクは、残っていても送らない。
func (c *DBCollector) collectTimeshift(ctx context.Context, ch chan<- prometheus.Metric) error {
	q := sqlc.New(c.pool)
	now := c.clock.Now()
	channels, err := q.ListTimeshiftChannelStatuses(ctx, now)
	if err != nil {
		return err
	}
	ranges, err := q.ListTimeshiftBufferRanges(ctx, now)
	if err != nil {
		return err
	}
	seconds := make(map[int64]float64, len(ranges))
	for _, row := range ranges {
		seconds[row.ServiceID] = row.BufferedUntil.Sub(row.BufferedFrom).Seconds()
	}
	for _, row := range channels {
		ch <- prometheus.MustNewConstMetric(c.timeshiftBuffer, prometheus.GaugeValue, seconds[row.ServiceID], strconv.FormatInt(row.ServiceID, 10))
	}

	return nil
}
