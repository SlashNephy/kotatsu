package cmdetect_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/ffprogress"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect/logo"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

const (
	poolID = "main"
	// serviceID は、テストのサービスの ID。放送のサービス ID (sid) は 1024。
	serviceID = 3273601024
	sid       = 1024
	// segmentA と segmentB は、テストの録画のセグメントの名前。
	segmentA = "a.m2ts"
	segmentB = "b.m2ts"
	// filesKey は、録画の完了のイベントの、セグメントの一覧のキー。
	filesKey = "files"
	// detectKey は、録画の完了のイベントの、CM の区間を見分けるかどうかのキー。
	detectKey = "detectCm"
)

type fixture struct {
	pool     *pgxpool.Pool
	clock    *clocktest.Fake
	dir      string
	store    *kago.Store
	inserter *jobs.Client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	inserter, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, $2, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $3, $3)`, serviceID, sid, clk.Now())
	require.NoError(t, err)
	dir := t.TempDir()

	return &fixture{
		pool: pool, clock: clk, dir: dir, store: kago.New(map[string]string{poolID: dir}, nil).WithDataDir(t.TempDir()), inserter: inserter,
	}
}

// segmentAt は、録画を始めてから start 後に書き始めたセグメント。
type segmentAt struct {
	name  string
	start time.Duration
}

// recording は、状態が state で、segments のセグメントを持つ録画を作る。
func (f *fixture) recording(t *testing.T, state string, segments ...segmentAt) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	recordedFrom := f.clock.Now().Add(-time.Hour)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, drops, errors, scrambled, recorded_from, recorded_until, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $4, $5, false, 0, 0, 0, $3, $4, $3, $3)`,
		recordingID, serviceID, recordedFrom, recordedFrom.Add(30*time.Minute), state)
	require.NoError(t, err)
	for _, s := range segments {
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, s.name), []byte("ts"), 0o600))
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
			VALUES ($1, $2, 'segment', $3, $4, 2, $5, $5, $5)`, id.New(), recordingID, poolID, s.name, recordedFrom.Add(s.start))
		require.NoError(t, err)
	}

	return recordingID
}

// fakeDetector は、ファイルの名前ごとに決めた区間を返す Detector。名前のないファイルでは、映像がないとする。
type fakeDetector struct {
	sections map[string][]cmdetect.Section
	// inputs は、渡されたファイルの名前とサービス ID。
	inputs []cmdetect.Input
}

var _ cmdetect.Detector = new(fakeDetector)

func (*fakeDetector) Name() string { return "fake" }

func (*fakeDetector) Version() int32 { return 3 }

func (d *fakeDetector) Detect(_ context.Context, input *cmdetect.Input) ([]cmdetect.Section, error) {
	d.inputs = append(d.inputs, cmdetect.Input{Path: filepath.Base(input.Path), ServiceID: input.ServiceID, Progress: nil, Program: input.Program, Gaps: input.Gaps})
	sections, ok := d.sections[filepath.Base(input.Path)]
	if !ok {
		return nil, cmdetect.ErrNoVideo
	}

	return sections, nil
}

func (f *fixture) detect(t *testing.T, detector cmdetect.Detector, recordingID uuid.UUID) error {
	t.Helper()

	worker := cmdetect.NewDetectWorkerWith(f.pool, f.store, f.clock, func() (cmdetect.Detector, error) { return detector, nil })

	return worker.Work(t.Context(), &river.Job[cmdetect.DetectArgs]{JobRow: new(rivertype.JobRow), Args: cmdetect.DetectArgs{RecordingID: recordingID}})
}

// sections は、録画の、見分け方 fake の区間を、始まりの順に返す。
func (f *fixture) sections(t *testing.T, recordingID uuid.UUID) [][2]time.Duration {
	t.Helper()

	rows, err := f.pool.Query(t.Context(),
		"SELECT start_offset_ms, end_offset_ms FROM recording_cm_sections WHERE recording_id = $1 AND detector = 'fake' ORDER BY start_offset_ms", recordingID)
	require.NoError(t, err)
	got := [][2]time.Duration{}
	for rows.Next() {
		var start, end int64
		require.NoError(t, rows.Scan(&start, &end))
		got = append(got, [2]time.Duration{time.Duration(start) * time.Millisecond, time.Duration(end) * time.Millisecond})
	}
	require.NoError(t, rows.Err())

	return got
}

func TestDetectWorker(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 区間は、セグメントの始まりを足して、録画を始めた日時からの時間にする。
	recordingID := f.recording(t, "completed",
		segmentAt{name: segmentA, start: 0},
		segmentAt{name: segmentB, start: 20 * time.Minute},
		segmentAt{name: "empty.m2ts", start: 29 * time.Minute})
	detector := &fakeDetector{sections: map[string][]cmdetect.Section{
		segmentA: {{Start: time.Minute, End: 2 * time.Minute}, {Start: 1190 * time.Second, End: 1200 * time.Second}},
		// 1 つ目のセグメントの終わりに続く区間は、1 つにまとめる。
		segmentB: {{Start: 0, End: 30 * time.Second}, {Start: 5 * time.Minute, End: 6 * time.Minute}},
	}}
	require.NoError(t, f.detect(t, detector, recordingID))

	assert.Equal(t, [][2]time.Duration{
		{time.Minute, 2 * time.Minute},
		{1190 * time.Second, 1230 * time.Second},
		{25 * time.Minute, 26 * time.Minute},
	}, f.sections(t, recordingID))
	// TS の中から、録画したサービスのストリームを選ばせる。映像のないセグメントは飛ばす。
	assert.Equal(t, []cmdetect.Input{
		{Path: segmentA, ServiceID: sid, Gaps: []cmdetect.Section{}},
		{Path: segmentB, ServiceID: sid, Gaps: []cmdetect.Section{}},
		{Path: "empty.m2ts", ServiceID: sid, Gaps: []cmdetect.Section{}},
	}, detector.inputs)

	var version int32
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT detector_version FROM recording_cm_detections WHERE recording_id = $1 AND detector = 'fake'", recordingID).Scan(&version))
	assert.Equal(t, int32(3), version)

	// 見分け直したら、前の区間を置き換える。CM が見つからなくても、見分けた記録は残す。
	require.NoError(t, f.detect(t, &fakeDetector{sections: map[string][]cmdetect.Section{segmentA: {}, segmentB: {}}}, recordingID))
	assert.Empty(t, f.sections(t, recordingID))
	var detections int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM recording_cm_detections WHERE recording_id = $1", recordingID).Scan(&detections))
	assert.Equal(t, 1, detections)
}

// reportingDetector は、ファイルの名前ごとに決めた区間と添え書きを返す Detector (#1508)。
type reportingDetector struct {
	fakeDetector

	reports map[string]*cmdetect.Report
}

var _ cmdetect.Reporter = new(reportingDetector)

func (d *reportingDetector) DetectWithReport(ctx context.Context, input *cmdetect.Input) ([]cmdetect.Section, *cmdetect.Report, error) {
	sections, err := d.Detect(ctx, input)

	return sections, d.reports[filepath.Base(input.Path)], err
}

// TestDetectWorkerReport は、見分け方の添え書きを、セグメントをまとめて記録することを確認する (#1508)。
// 映像の欠けは足し合わせ、理由はセグメントの番号を付けて並べる。理由のないセグメントは並べない。
func TestDetectWorkerReport(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, "completed",
		segmentAt{name: segmentA, start: 0},
		segmentAt{name: segmentB, start: 20 * time.Minute})
	detector := &reportingDetector{
		sections: map[string][]cmdetect.Section{segmentA: {}, segmentB: {}}, inputs: []cmdetect.Input{},
		reports: map[string]*cmdetect.Report{
			segmentA: {Note: "", Missing: 1500 * time.Millisecond},
			segmentB: {Note: "the logo cannot be used", Missing: 2 * time.Second},
		},
	}
	require.NoError(t, f.detect(t, detector, recordingID))

	var note string
	var missing int64
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT note, video_missing_ms FROM recording_cm_detections WHERE recording_id = $1 AND detector = 'fake'", recordingID).Scan(&note, &missing))
	assert.Equal(t, "segment 2: the logo cannot be used", note)
	assert.Equal(t, int64(3500), missing)

	// 添え書きを返さない見分け方で見分け直したら、理由と欠けを消す。
	require.NoError(t, f.detect(t, &fakeDetector{sections: map[string][]cmdetect.Section{segmentA: {}, segmentB: {}}, inputs: []cmdetect.Input{}}, recordingID))
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT note, video_missing_ms FROM recording_cm_detections WHERE recording_id = $1 AND detector = 'fake'", recordingID).Scan(&note, &missing))
	assert.Empty(t, note)
	assert.Zero(t, missing)
}

// materialDetector は、ファイルの名前ごとに決めた区間と材料を返し、材料からは redetected の区間を返す Detector (#1507)。
type materialDetector struct {
	fakeDetector

	// redetected は、材料から判定し直したときに返す区間。redetectable が false なら、材料だけでは決められないとする。
	redetected   []cmdetect.Section
	redetectable bool
	redetects    int
}

var _ cmdetect.MaterialDetector = new(materialDetector)

func (d *materialDetector) DetectWithMaterial(
	ctx context.Context, input *cmdetect.Input,
) ([]cmdetect.Section, *cmdetect.Report, *cmdetect.Material, error) {
	sections, err := d.Detect(ctx, input)
	material := &cmdetect.Material{
		Fps: 30, Duration: time.Second, Corner: logo.TopRight, Box: logo.Box{X: 0, Y: 0, W: 1, H: 1},
		Times: []float64{0}, Measures: []logo.Measure{{Score: 0.5, Brightness: 0, Texture: 0}}, Gaps: input.Gaps,
	}

	return sections, &cmdetect.Report{Note: "", Missing: 0}, material, err
}

func (d *materialDetector) Redetect(*cmdetect.Material, *cmdetect.Program) ([]cmdetect.Section, *cmdetect.Report, bool) {
	d.redetects++
	if !d.redetectable {
		return nil, nil, false
	}

	return d.redetected, &cmdetect.Report{Note: "", Missing: 0}, true
}

// TestDetectWorkerMaterials は、見分けた材料を残し、次に見分けるときは、読み直さずに材料から判定し直すことを確認する (#1507)。
// 材料だけで決められないか、セグメントが変わったか、形式のバージョンが違えば、読み直す。
func TestDetectWorkerMaterials(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: 0}, segmentAt{name: segmentB, start: 20 * time.Minute})
	detector := &materialDetector{
		sections: map[string][]cmdetect.Section{
			segmentA: {{Start: time.Minute, End: 2 * time.Minute}}, segmentB: {},
		}, inputs: []cmdetect.Input{},
		redetected:   []cmdetect.Section{{Start: 3 * time.Minute, End: 4 * time.Minute}},
		redetectable: true,
		redetects:    0,
	}
	materials := func() int {
		t.Helper()
		var count int
		require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM recording_cm_materials WHERE recording_id = $1 AND detector = 'fake'", recordingID).Scan(&count))

		return count
	}

	// 1 回目は読み、材料を残す。
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 2)
	assert.Equal(t, 1, materials())
	assert.Equal(t, [][2]time.Duration{{time.Minute, 2 * time.Minute}}, f.sections(t, recordingID))

	// 2 回目は読まずに、材料から判定し直す。どちらのセグメントも、材料からの区間になる。
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 2)
	assert.Equal(t, 2, detector.redetects)
	assert.Equal(t, [][2]time.Duration{{3 * time.Minute, 4 * time.Minute}, {23 * time.Minute, 24 * time.Minute}}, f.sections(t, recordingID))

	// 材料だけで決められなければ、読み直す。
	detector.redetectable = false
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 4)
	assert.Equal(t, [][2]time.Duration{{time.Minute, 2 * time.Minute}}, f.sections(t, recordingID))

	// 形式のバージョンが違う材料は使わずに、読み直す。
	detector.redetectable = true
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_cm_materials SET format_version = 0 WHERE recording_id = $1", recordingID)
	require.NoError(t, err)
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 6)

	// セグメントが変わった (大きさが変わった) ら、材料を使わずに読み直す。
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET size = size + 1 WHERE recording_id = $1 AND path = $2", recordingID, segmentB)
	require.NoError(t, err)
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 8)

	// 映像のないセグメントがあって材料が揃わなければ、前の材料を消す。
	delete(detector.sections, segmentB)
	detector.redetectable = false
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Equal(t, 0, materials())
}

// TestDetectWorkerGaps は、録画の途切れた区間のうち、ファイルの途中に入るものだけを、セグメントを書き始めた日時からの時間で渡すことと、
// 途切れた区間が材料を残したときと違えば、材料を使わずに読み直すことを確認する (設計書 5.4、6.1)。
func TestDetectWorkerGaps(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// セグメントは、録画を始めて 1 分後から 20 分後まで。冒頭と終わりの途切れは、ファイルの中にない。
	recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: time.Minute})
	recordedFrom := f.clock.Now().Add(-time.Hour)
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $1 WHERE recording_id = $2", recordedFrom.Add(20*time.Minute), recordingID)
	require.NoError(t, err)
	setGaps := func(gaps ...[2]time.Duration) {
		t.Helper()
		type gap struct {
			From time.Time `json:"from"`
			To   time.Time `json:"to"`
		}
		encoded := make([]gap, 0, len(gaps))
		for _, g := range gaps {
			encoded = append(encoded, gap{From: recordedFrom.Add(g[0]), To: recordedFrom.Add(g[1])})
		}
		_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET gaps = $1 WHERE id = $2", encoded, recordingID)
		require.NoError(t, err)
	}
	detector := &materialDetector{
		sections: map[string][]cmdetect.Section{segmentA: {}}, inputs: []cmdetect.Input{},
		redetected: []cmdetect.Section{}, redetectable: true, redetects: 0,
	}

	// 途切れた区間を残していなかったころの材料と同じ、途切れのない材料を残す。
	require.NoError(t, f.detect(t, detector, recordingID))
	require.Len(t, detector.inputs, 1)
	assert.Empty(t, detector.inputs[0].Gaps)

	setGaps([2]time.Duration{0, time.Minute}, [2]time.Duration{5 * time.Minute, 6 * time.Minute}, [2]time.Duration{20 * time.Minute, 30 * time.Minute})
	require.NoError(t, f.detect(t, detector, recordingID))
	require.Len(t, detector.inputs, 2)
	assert.Equal(t, []cmdetect.Section{{Start: 4 * time.Minute, End: 5 * time.Minute}}, detector.inputs[1].Gaps)
	assert.Equal(t, 0, detector.redetects)

	// 途切れた区間が同じなら、材料から判定し直す。
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 2)
	assert.Equal(t, 1, detector.redetects)
}

// TestDetectWorkerProgram は、セグメントが 1 つの録画にだけ、番組表の時刻を、セグメントを書き始めた日時からの時間で渡すことを確認する (#1506)。
func TestDetectWorkerProgram(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 録画の番組は、録画を始めた日時から 30 分。セグメントは、録画を始めて 5 分後に書き始めた。
	single := f.recording(t, "completed", segmentAt{name: segmentA, start: 5 * time.Minute})
	detector := &fakeDetector{sections: map[string][]cmdetect.Section{segmentA: {}, segmentB: {}}, inputs: []cmdetect.Input{}}
	require.NoError(t, f.detect(t, detector, single))
	require.Len(t, detector.inputs, 1)
	assert.Equal(t, &cmdetect.Program{Start: -5 * time.Minute, Duration: 30 * time.Minute}, detector.inputs[0].Program)

	// セグメントが分かれた録画には、番組のウィンドウを録画全体の時間で置く必要があるので、渡さない。
	split := f.recording(t, "completed", segmentAt{name: "c.m2ts", start: 0}, segmentAt{name: "d.m2ts", start: 10 * time.Minute})
	detector.sections["c.m2ts"], detector.sections["d.m2ts"] = []cmdetect.Section{}, []cmdetect.Section{}
	detector.inputs = []cmdetect.Input{}
	require.NoError(t, f.detect(t, detector, split))
	require.Len(t, detector.inputs, 2)
	assert.Nil(t, detector.inputs[0].Program)
	assert.Nil(t, detector.inputs[1].Program)
}

// windowDetector は、録画全体で番組のウィンドウを置ける materialDetector (#1506)。ProgramWindows に渡された値を残し、
// Redetect では、ウィンドウを渡されたら windowed の区間を、渡されなければ materialDetector の区間を返す。
type windowDetector struct {
	materialDetector

	windowed []cmdetect.Section
	// starts と program は、ProgramWindows に渡された値。programs は、Redetect に渡された番組の時刻。
	starts   []time.Duration
	program  *cmdetect.Program
	programs []*cmdetect.Program
}

var _ cmdetect.WindowDetector = new(windowDetector)

func (d *windowDetector) ProgramWindows(materials []*cmdetect.Material, starts []time.Duration, program *cmdetect.Program) ([]*cmdetect.Program, bool) {
	d.starts, d.program = starts, program
	programs := make([]*cmdetect.Program, 0, len(materials))
	for _, s := range starts {
		programs = append(programs, &cmdetect.Program{Start: program.Start - s, Duration: program.Duration, Fixed: true})
	}

	return programs, true
}

func (d *windowDetector) Redetect(m *cmdetect.Material, program *cmdetect.Program) ([]cmdetect.Section, *cmdetect.Report, bool) {
	d.programs = append(d.programs, program)
	if program != nil && program.Fixed {
		return d.windowed, &cmdetect.Report{Note: "", Missing: 0}, true
	}

	return d.materialDetector.Redetect(m, program)
}

// TestDetectWorkerSplitProgramWindow は、セグメントが分かれた録画では、見分けた後に、録画全体で番組のウィンドウを置き、
// セグメントごとのウィンドウで材料から判定し直すことを確認する (#1506)。材料から判定し直すときも、同じウィンドウを置く。
func TestDetectWorkerSplitProgramWindow(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// 番組は録画を始めた日時から 30 分。セグメントは録画を始めて 1 分後と 20 分後に書き始めた。
	recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: time.Minute}, segmentAt{name: segmentB, start: 20 * time.Minute})
	detector := &windowDetector{
		sections: map[string][]cmdetect.Section{segmentA: {{Start: 0, End: time.Minute}}, segmentB: {}}, inputs: []cmdetect.Input{},
		redetected: []cmdetect.Section{}, redetectable: false, redetects: 0,
		windowed: []cmdetect.Section{{Start: 0, End: 2 * time.Minute}},
		starts:   []time.Duration{}, program: nil, programs: []*cmdetect.Program{},
	}

	// 読んだ回は、ウィンドウなしで見分けた後に録画全体で置いたウィンドウで判定し直す。
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 2)
	assert.Nil(t, detector.inputs[0].Program)
	assert.Equal(t, []time.Duration{time.Minute, 20 * time.Minute}, detector.starts)
	assert.Equal(t, &cmdetect.Program{Start: 0, Duration: 30 * time.Minute, Fixed: false}, detector.program)
	assert.Equal(t, []*cmdetect.Program{
		{Start: -time.Minute, Duration: 30 * time.Minute, Fixed: true},
		{Start: -20 * time.Minute, Duration: 30 * time.Minute, Fixed: true},
	}, detector.programs)
	assert.Equal(t, [][2]time.Duration{{time.Minute, 3 * time.Minute}, {20 * time.Minute, 22 * time.Minute}}, f.sections(t, recordingID))

	// 材料から判定し直す回も同じウィンドウで判定する。読み直さない。
	detector.programs = []*cmdetect.Program{}
	detector.windowed = []cmdetect.Section{{Start: 0, End: 3 * time.Minute}}
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Len(t, detector.inputs, 2)
	assert.Len(t, detector.programs, 2)
	assert.Equal(t, [][2]time.Duration{{time.Minute, 4 * time.Minute}, {20 * time.Minute, 23 * time.Minute}}, f.sections(t, recordingID))
}

// TestDetectWorkerProgramStart は、番組が遅れて始まった録画では、実際に放送中になった日時を番組の始まりにすることを確認する (#1506)。
// 時刻どおりの放送と、録画を番組の途中から始めた録画では、番組表の始まりのままにする。
func TestDetectWorkerProgramStart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// segmentStart は、セグメントを書き始めた日時の、番組表の始まりからの時間。
		segmentStart time.Duration
		// broadcastStarted は、実際に放送中になった日時の、番組表の始まりからの時間。nil なら記録していない。
		broadcastStarted *time.Duration
		// want は、番組の始まりの、セグメントを書き始めた日時からの時間。
		want time.Duration
	}{
		{name: "放送中になった日時を記録していなければ、番組表の始まり", segmentStart: 0, broadcastStarted: nil, want: 0},
		{name: "見つけるまでの数秒の遅れは、番組表の始まり", segmentStart: 0, broadcastStarted: new(3 * time.Second), want: 0},
		{name: "遅れて始まった放送は、放送中になった日時", segmentStart: 0, broadcastStarted: new(45 * time.Minute), want: 45 * time.Minute},
		// 録画を番組の 10 分後から始めると、放送中になったのを見つけるのは、録画を始めた直後になる。
		{name: "録画を番組の途中から始めたら、番組表の始まり", segmentStart: 10 * time.Minute, broadcastStarted: new(10*time.Minute + 3*time.Second), want: -10 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: tt.segmentStart})
			if tt.broadcastStarted != nil {
				_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET broadcast_started_at = start_at + $2 WHERE id = $1", recordingID, *tt.broadcastStarted)
				require.NoError(t, err)
			}
			detector := &fakeDetector{sections: map[string][]cmdetect.Section{segmentA: {}}, inputs: []cmdetect.Input{}}
			require.NoError(t, f.detect(t, detector, recordingID))
			require.Len(t, detector.inputs, 1)
			assert.Equal(t, &cmdetect.Program{Start: tt.want, Duration: 30 * time.Minute}, detector.inputs[0].Program)
		})
	}
}

// TestDetectWorkerWaitsForJoinedFile は、セグメントをつないだ後、つないだファイルに置き換えるまでは、見分けずに後でやり直すことを確認する (#1719)。
// 置き換えるまでは、DB の記録は 1 本でも、ディスクの最初のセグメントはまだつなぐ前のままである。
func TestDetectWorkerWaitsForJoinedFile(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: 0})
	tx, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	results, err := f.inserter.InsertManyTx(t.Context(), tx, []river.InsertManyParams{{
		Args: segjoin.FinalizeArgs{RecordingID: recordingID, FileID: id.New(), PoolID: poolID, Path: segmentA, Removed: []segjoin.File{}}, InsertOpts: nil,
	}})
	require.NoError(t, err)
	require.NoError(t, tx.Commit(t.Context()))
	detector := &fakeDetector{sections: map[string][]cmdetect.Section{segmentA: {{Start: time.Minute, End: 2 * time.Minute}}}}

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.detect(t, detector, recordingID), &snooze)
	assert.Empty(t, detector.inputs, "nothing is read before the joined file replaces the first segment")

	_, err = f.pool.Exec(t.Context(), "UPDATE river_job SET state = 'completed', finalized_at = now() WHERE id = $1", results[0].Job.ID)
	require.NoError(t, err)
	require.NoError(t, f.detect(t, detector, recordingID))
	assert.Equal(t, [][2]time.Duration{{time.Minute, 2 * time.Minute}}, f.sections(t, recordingID))
}

// progressDetector は、ファイルの名前ごとに決めた -progress のまとまりを、読んだバイト数と一緒に渡す Detector。区間は見つけない。
type progressDetector struct {
	// blocks は、ファイルの名前ごとの、渡すまとまり。read は、そのファイルから読んだバイト数。
	blocks map[string][]progressBlock
}

type progressBlock struct {
	read int64
	end  bool
}

var _ cmdetect.Detector = new(progressDetector)

func (*progressDetector) Name() string { return "fake" }

func (*progressDetector) Version() int32 { return 3 }

func (d *progressDetector) Detect(_ context.Context, input *cmdetect.Input) ([]cmdetect.Section, error) {
	for _, b := range d.blocks[filepath.Base(input.Path)] {
		input.Progress(&ffprogress.Block{Frame: 1, TotalSize: -1, DropFrames: -1, Bitrate: "", Speed: "", End: b.end}, b.read)
	}

	return []cmdetect.Section{}, nil
}

// TestDetectWorkerProgress は、セグメントを順に見分ける進み具合を、読んだバイト数をセグメントの大きさの合計で割って書き、
// 最後のセグメントの FFmpeg が書き終えたときだけ 1 にすることを確認する (#1511)。セグメントは、どれも 2 バイト。
func TestDetectWorkerProgress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		blocks map[string][]progressBlock
		want   float64
	}{
		{
			// 1 つ目のセグメントの progress=end では、終わりとみなさない。
			name:   "end of the first segment",
			blocks: map[string][]progressBlock{segmentA: {{read: 1}, {read: 2, end: true}}, segmentB: {{read: 1}}},
			want:   0.75,
		},
		{
			name:   "end of the last segment",
			blocks: map[string][]progressBlock{segmentA: {{read: 2, end: true}}, segmentB: {{read: 1}, {read: 2, end: true}}},
			want:   1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: 0}, segmentAt{name: segmentB, start: 20 * time.Minute})
			require.NoError(t, f.detect(t, &progressDetector{blocks: tt.blocks}, recordingID))
			var ratio float64
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT ratio FROM job_progress WHERE job_id = 0").Scan(&ratio))
			assert.InDelta(t, tt.want, ratio, 1e-9)
		})
	}
}

// recordingHook は、見分け終えたことを受け取り、そのトランザクションから見えた区間の数を保存する DetectedHook。
type recordingHook struct {
	err error
	// seen は、受け取った録画ごとの、トランザクションから見えた区間の数。
	seen map[uuid.UUID]int
}

var _ cmdetect.DetectedHook = new(recordingHook)

func (h *recordingHook) OnDetected(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID) error {
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM recording_cm_sections WHERE recording_id = $1", recordingID).Scan(&count); err != nil {
		return err
	}
	h.seen[recordingID] = count

	return h.err
}

// TestDetectWorkerHook は、見分けた区間を書いたトランザクションの中で、見分け終えたことを渡すことを確認する (#1510)。
// 受け取った側が失敗したら、区間も書かない。
func TestDetectWorkerHook(t *testing.T) {
	t.Parallel()

	errHook := errors.New("hook failed")
	tests := []struct {
		name         string
		err          error
		wantSections [][2]time.Duration
	}{
		{name: "detected", err: nil, wantSections: [][2]time.Duration{{time.Minute, 2 * time.Minute}}},
		{name: "hook fails", err: errHook, wantSections: [][2]time.Duration{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: 0})
			hook := &recordingHook{err: tt.err, seen: map[uuid.UUID]int{}}
			detector := &fakeDetector{sections: map[string][]cmdetect.Section{segmentA: {{Start: time.Minute, End: 2 * time.Minute}}}}
			worker := cmdetect.NewDetectWorkerWithHook(f.pool, f.store, f.clock, hook, func() (cmdetect.Detector, error) { return detector, nil })
			err := worker.Work(t.Context(), &river.Job[cmdetect.DetectArgs]{JobRow: new(rivertype.JobRow), Args: cmdetect.DetectArgs{RecordingID: recordingID}})
			require.ErrorIs(t, err, tt.err)
			// 書いたばかりの区間が、受け取った側から見える。
			assert.Equal(t, map[uuid.UUID]int{recordingID: 1}, hook.seen)
			assert.Equal(t, tt.wantSections, f.sections(t, recordingID))
		})
	}
}

func TestDetectWorkerCancels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state string
		// unmounted は、録画のセグメントを、マウントされていないプールに置くかどうか。
		unmounted bool
	}{
		{name: "録画中の録画は見分けない", state: "recording"},
		{name: "セグメントがマウントされていなければ取りやめる", state: "completed", unmounted: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, tt.state, segmentAt{name: segmentA, start: 0})
			if tt.unmounted {
				_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET pool_id = 'other' WHERE recording_id = $1", recordingID)
				require.NoError(t, err)
			}
			err := f.detect(t, &fakeDetector{sections: map[string][]cmdetect.Section{segmentA: {{Start: 0, End: time.Minute}}}}, recordingID)
			var cancel *rivertype.JobCancelError
			require.ErrorAs(t, err, &cancel)
			assert.Empty(t, f.sections(t, recordingID))
		})
	}
}

func TestDetectWorkerWithoutFFmpeg(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, "completed", segmentAt{name: segmentA, start: 0})
	worker := cmdetect.NewDetectWorkerWith(f.pool, f.store, f.clock, func() (cmdetect.Detector, error) {
		return nil, errors.Join(cmdetect.ErrFFmpegNotFound, errors.New("exec: not found"))
	})
	err := worker.Work(t.Context(), &river.Job[cmdetect.DetectArgs]{JobRow: new(rivertype.JobRow), Args: cmdetect.DetectArgs{RecordingID: recordingID}})
	var cancel *rivertype.JobCancelError
	require.ErrorAs(t, err, &cancel)
}

func TestRecordingSections(t *testing.T) {
	t.Parallel()

	ffmpegSections := []cmdetect.Section{{Start: 0, End: 59500 * time.Millisecond}, {Start: 10 * time.Minute, End: 690 * time.Second}}
	logoSections := []cmdetect.Section{{Start: 100 * time.Millisecond, End: 200 * time.Millisecond}}
	tests := []struct {
		name string
		// ffmpegAt と logoAt は、それぞれの見分け方で見分け終えた日時の、基準からのずれ。負なら見分けていない。
		ffmpegAt time.Duration
		logoAt   time.Duration
		// ffmpegVersion は、今の見分け方のバージョン。
		ffmpegVersion int32
		want          []cmdetect.Section
		// wantFromFirstPES は、区間の時刻が、最初の映像の PES からのものか (バージョン 1 の今の見分け方、#1811)。
		wantFromFirstPES bool
	}{
		{name: "見分けていなければ空", ffmpegAt: -1, logoAt: -1, ffmpegVersion: 2, want: []cmdetect.Section{}, wantFromFirstPES: false},
		{name: "1 つの見分け方だけなら、その区間", ffmpegAt: 0, logoAt: -1, ffmpegVersion: 2, want: ffmpegSections, wantFromFirstPES: false},
		{name: "見分け方を替えて見分け直したら、新しい見分け方の区間 (#1505)", ffmpegAt: 0, logoAt: time.Hour, ffmpegVersion: 1, want: logoSections, wantFromFirstPES: false},
		{name: "前の見分け方で見分け直したら、そちらの区間", ffmpegAt: 2 * time.Hour, logoAt: time.Hour, ffmpegVersion: 2, want: ffmpegSections, wantFromFirstPES: false},
		{name: "版 1 の今の見分け方の区間は、最初の映像の PES から", ffmpegAt: 0, logoAt: -1, ffmpegVersion: 1, want: ffmpegSections, wantFromFirstPES: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, "completed")
			for _, d := range []struct {
				name     string
				version  int32
				at       time.Duration
				sections []cmdetect.Section
			}{{"ffmpeg", tt.ffmpegVersion, tt.ffmpegAt, ffmpegSections}, {"logo", 1, tt.logoAt, logoSections}} {
				if d.at < 0 {
					continue
				}
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_cm_detections (recording_id, detector, detector_version, detected_at) VALUES ($1, $2, $3, $4)`,
					recordingID, d.name, d.version, f.clock.Now().Add(d.at))
				require.NoError(t, err)
				// 始まりの順でなく入れても、始まりの順に返す。
				for _, s := range slices.Backward(d.sections) {
					_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_cm_sections (recording_id, detector, start_offset_ms, end_offset_ms) VALUES ($1, $2, $3, $4)`,
						recordingID, d.name, s.Start.Milliseconds(), s.End.Milliseconds())
					require.NoError(t, err)
				}
			}

			got, fromFirstPES, err := cmdetect.RecordingSectionsWithOrigin(t.Context(), f.pool, recordingID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantFromFirstPES, fromFirstPES)
		})
	}
}

// oneSegment は、録画の完了のイベントに載せる、セグメント 1 つの一覧。
func oneSegment() []map[string]string {
	return []map[string]string{{"poolId": poolID, "path": segmentA}}
}

func TestEnqueuer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		kind    domain.NotificationKind
		payload map[string]any
		want    bool
		// wantDetector は、ジョブに載せる見分け方 (#1505)。
		wantDetector string
	}{
		{
			name: "見分ける設定の録画を終えたら、見分けるジョブを入れる", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: oneSegment(), detectKey: true}, want: true,
		},
		{
			name: "予約とルールで選んだ見分け方を、ジョブに載せる", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: oneSegment(), detectKey: true, "cmDetector": cmdetect.LogoDetectorName}, want: true, wantDetector: cmdetect.LogoDetectorName,
		},
		{
			name: "見分け方を選んでいなければ、ジョブに載せない", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: oneSegment(), detectKey: true, "cmDetector": ""}, want: true,
		},
		{
			name: "見分けない設定の録画では、何もしない", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: oneSegment(), detectKey: false}, want: false,
		},
		{
			name: "見分けるかどうかを載せていないイベント (前の版の mikan が出したもの) では、何もしない", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: oneSegment()}, want: false,
		},
		{
			name: "セグメントのない録画では、何もしない", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: []map[string]string{}, detectKey: true}, want: false,
		},
		{
			name: "録画の失敗では、何もしない", kind: domain.NotificationKindRecordingFailed,
			payload: map[string]any{filesKey: oneSegment(), detectKey: true}, want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := id.New()
			tt.payload["recordingId"] = recordingID.String()
			require.NoError(t, notification.Emit(t.Context(), f.pool, f.clock, tt.kind, tt.payload))
			_, err := notification.NewDispatcher(f.pool, f.clock, cmdetect.NewEnqueuer(f.inserter, f.clock)).DispatchOnce(t.Context())
			require.NoError(t, err)

			rows, err := f.pool.Query(t.Context(), "SELECT queue, args FROM river_job WHERE kind = 'recording_cm_detect'")
			require.NoError(t, err)
			defer rows.Close()
			queued := []uuid.UUID{}
			detectors := []string{}
			for rows.Next() {
				var queue string
				var raw json.RawMessage
				require.NoError(t, rows.Scan(&queue, &raw))
				assert.Equal(t, jobs.QueueCM, queue)
				var args cmdetect.DetectArgs
				require.NoError(t, json.Unmarshal(raw, &args))
				queued = append(queued, args.RecordingID)
				detectors = append(detectors, args.Detector)
			}
			require.NoError(t, rows.Err())
			// 入れたら、録画の詳細が見分けを待っていると出せるよう、録画の変更を通知する (#1571)。
			var version int64
			require.NoError(t, f.pool.QueryRow(t.Context(), recordingsVersion).Scan(&version))
			if tt.want {
				assert.Equal(t, []uuid.UUID{recordingID}, queued)
				assert.Equal(t, []string{tt.wantDetector}, detectors)
				assert.Equal(t, int64(1), version)
			} else {
				assert.Empty(t, queued)
				assert.Zero(t, version)
			}
		})
	}
}

// TestResolveDetector は、ジョブに載せた見分け方を使い、なければ全体の設定に従うことを確認する (#1505)。
func TestResolveDetector(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		requested string
		want      string
	}{
		{name: "局ロゴを選んでいれば、局ロゴで見分ける", requested: cmdetect.LogoDetectorName, want: cmdetect.LogoDetectorName},
		{
			name:      "FFmpeg を選んでいれば、全体の設定によらず FFmpeg で見分ける",
			requested: cmdetect.FFmpegDetectorName, want: cmdetect.FFmpegDetectorName,
		},
		{name: "選んでいなければ、全体の設定に従う", requested: "", want: cmdetect.LogoDetectorName},
		{name: "知らない見分け方なら、全体の設定に従う", requested: "unknown", want: cmdetect.LogoDetectorName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := cmdetect.ResolveDetector(tt.requested, func() (string, error) { return cmdetect.LogoDetectorName, nil })
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTimeLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		length time.Duration
		want   time.Duration
	}{
		{name: "長さが分からなければ 30 分", length: 0, want: 30 * time.Minute},
		{name: "30 分より短い録画は 30 分", length: 10 * time.Minute, want: 30 * time.Minute},
		{name: "30 分を超える録画は録画の長さ", length: 122 * time.Minute, want: 122 * time.Minute},
		{name: "とても長い録画は 2 時間 30 分で頭打ち", length: 6 * time.Hour, want: 150 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, cmdetect.TimeLimit(tt.length))
		})
	}
}
