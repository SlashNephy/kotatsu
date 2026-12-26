package aribcaption_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/testutil/tstest"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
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
	// wantText は、captionSegment のセグメントから取り出す字幕の文。
	wantText = "日本あ"
	// stateCompleted は、録り終えた録画の状態。
	stateCompleted = "completed"
	// filesKey は、録画の完了のイベントの、セグメントの一覧のキー。
	filesKey = "files"
	// recordingsVersion は、録画の変更を通知するチャンネルのバージョンを読む SQL。
	recordingsVersion = "SELECT coalesce((SELECT version FROM change_versions WHERE channel = 'recordings'), 0)"
)

// 字幕の文の 8 単位符号 (ARIB STD-B24)。初めは GL が漢字、GR がひらがな。
const (
	// nihon は「日本」(漢字、GL)。
	nihon = "\x46\x7C\x4B\x5C"
	// hiraganaA は「あ」(ひらがな、GR)。
	hiraganaA = "\xA2"
	// clearScreen は、画面の消去 (CS)。
	clearScreen = "\x0C"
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
	clk := clocktest.NewFake(time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, $2, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $3, $3)`, serviceID, sid, clk.Now())
	require.NoError(t, err)
	dir := t.TempDir()

	return &fixture{pool: pool, clock: clk, dir: dir, store: kago.New(map[string]string{poolID: dir}, nil), inserter: inserter}
}

// segmentAt は、録画を始めてから start 後に書き始めた、内容が data のセグメント。
type segmentAt struct {
	name  string
	start time.Duration
	data  []byte
}

// recording は、状態が state で、segments のセグメントを持つ録画を作る。録画を始めた日時は、今の 1 時間前。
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
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, s.name), s.data, 0o600))
		_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
			VALUES ($1, $2, 'segment', $3, $4, $5, $6, $6, $6)`, id.New(), recordingID, poolID, s.name, len(s.data), recordedFrom.Add(s.start))
		require.NoError(t, err)
	}

	return recordingID
}

func (f *fixture) worker() *aribcaption.Worker {
	return aribcaption.NewWorker(f.pool, f.store, f.clock, slog.New(slog.DiscardHandler))
}

func work(t *testing.T, worker *aribcaption.Worker, recordingID uuid.UUID) error {
	t.Helper()

	return worker.Work(t.Context(), &river.Job[aribcaption.Args]{JobRow: new(rivertype.JobRow), Args: aribcaption.Args{RecordingID: recordingID}})
}

// storedCue は、DB の cues に書いた字幕。
type storedCue struct {
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
	Text    string `json:"text"`
}

// stored は、録画の ARIB 字幕の文と、検索の gram を読む。
func (f *fixture) stored(t *testing.T, recordingID uuid.UUID) ([]storedCue, []string) {
	t.Helper()

	row, err := sqlc.New(f.pool).GetRecordingARIBCaptions(t.Context(), recordingID)
	require.NoError(t, err)
	assert.Equal(t, int32(aribcaption.ExtractorVersion), row.ExtractorVersion)
	var cues []storedCue
	require.NoError(t, json.Unmarshal(row.Cues, &cues))
	var grams []string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT search_grams FROM recording_arib_captions WHERE recording_id = $1", recordingID).Scan(&grams))

	return cues, grams
}

// version は、録画の変更を通知するチャンネルのバージョンを返す。
func (f *fixture) version(t *testing.T) int64 {
	t.Helper()

	var version int64
	require.NoError(t, f.pool.QueryRow(t.Context(), recordingsVersion).Scan(&version))

	return version
}

// captionSegment は、最初の I フレームの PTS が base 秒で、at 秒に「日本」、at+3 秒に「あ」を出し、at+5 秒に画面を消すセグメントを作る。
func captionSegment(base, at uint64) []byte {
	s := tstest.NewStream(sid).Frame((base - 1) * sec).Keyframe(base * sec).Management(base * sec)
	s.Statement(at*sec, []byte(clearScreen+nihon)).Statement((at+3)*sec, []byte(hiraganaA)).Statement((at+5)*sec, []byte(clearScreen))

	return s.Keyframe((at + 10) * sec).Bytes()
}

// TestWorker は、セグメントごとの字幕を、最初の I フレームを 0 にした時間に、セグメントを書き始めた時間を足して、録画を始めた日時からの時間に
// そろえて書くことを確認する。字幕の文から検索の gram も作り、録画の変更を通知する。
func TestWorker(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, stateCompleted,
		segmentAt{name: segmentA, start: 0, data: captionSegment(100, 102)},
		segmentAt{name: segmentB, start: 10 * time.Minute, data: captionSegment(500, 520)})
	before := f.version(t)

	require.NoError(t, work(t, f.worker(), recordingID))

	cues, grams := f.stored(t, recordingID)
	assert.Equal(t, []storedCue{
		{StartMs: 2000, EndMs: 7000, Text: wantText},
		{StartMs: (10*60 + 20) * 1000, EndMs: (10*60 + 25) * 1000, Text: wantText},
	}, cues)
	assert.Subset(t, grams, []string{"日本", "本あ"})
	assert.Greater(t, f.version(t), before)
}

// TestWorkerAlignsAfterPTSGoesBack は、途切れた録画を 1 本につないだファイルで、途切れた間に放送局の PTS が戻っても、つなぎ目より後の字幕を、
// 録画を始めた日時からの時間 (途切れた区間を含む) で書くことを確認する。再生の画面は、この時刻から途切れた区間を除いた位置へ移る (設計書 6.1、7.2)。
func TestWorkerAlignsAfterPTSGoesBack(t *testing.T) {
	t.Parallel()

	// 10 分録った所で途切れ、1 分後から録り直した録画。
	const (
		first   = 20000
		joint   = 600
		gapped  = 60
		oneGap  = `[{"from": %q, "to": %q}]`
		minutes = 60
	)
	tests := []struct {
		name string
		// after は、つなぎ目の後の最初の映像の PTS (秒)。
		after uint64
		// recorded は、途切れた区間を記録しているかどうか。
		recorded bool
		// want は、つなぎ目の後の最初の映像の、録画を始めた日時からの時間 (秒)。
		want int64
	}{
		{name: "PTS が続いている", after: first + joint + gapped, recorded: true, want: joint + gapped},
		{name: "録った長さより短く戻る", after: first + joint - 5*minutes, recorded: true, want: joint + gapped},
		{name: "録った長さより長く戻る", after: first + joint - 60*minutes, recorded: true, want: joint + gapped},
		{name: "途切れた区間の記録がなければ、前の映像の続きとする", after: first + joint - 60*minutes, recorded: false, want: joint},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			stream := tstest.NewStream(sid).Keyframe(first * sec).Management(first * sec)
			stream.Statement((first+590)*sec, []byte(clearScreen+nihon)).Statement((first+595)*sec, []byte(clearScreen))
			video(stream, (first+joint)*sec-29*sec/30)
			stream.Tables()
			video(stream, tt.after*sec)
			stream.Statement((tt.after+5)*sec, []byte(clearScreen+nihon)).Statement((tt.after+10)*sec, []byte(clearScreen))
			stream.Statement((tt.after+590)*sec, []byte(clearScreen+nihon)).Keyframe((tt.after + 600) * sec)
			recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: stream.Bytes()})
			recordedFrom := f.clock.Now().Add(-time.Hour)
			_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $2 WHERE recording_id = $1",
				recordingID, recordedFrom.Add((joint+gapped+600)*time.Second))
			require.NoError(t, err)
			if tt.recorded {
				gaps := fmt.Sprintf(oneGap, recordedFrom.Add(joint*time.Second).Format(time.RFC3339), recordedFrom.Add((joint+gapped)*time.Second).Format(time.RFC3339))
				_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET gaps = $2 WHERE id = $1", recordingID, gaps)
				require.NoError(t, err)
			}

			require.NoError(t, work(t, f.worker(), recordingID))

			cues, _ := f.stored(t, recordingID)
			assert.Equal(t, []storedCue{
				{StartMs: 590_000, EndMs: 595_000, Text: "日本"},
				{StartMs: (tt.want + 5) * 1000, EndMs: (tt.want + 10) * 1000, Text: "日本"},
				{StartMs: (tt.want + 590) * 1000, EndMs: (tt.want + 600) * 1000, Text: "日本"},
			}, cues)
		})
	}
}

// TestWorkerAlignsAfterPTSIsRenumbered は、2 度途切れた録画を 1 本につないだファイルで、途切れた間に放送局の PTS が別の値に変わっても、
// 続く PTS と見分けて字幕の時刻を求めることを確認する。PTS が先へ飛んだように見えるときと、元の値の続きに戻るときを含む。
func TestWorkerAlignsAfterPTSIsRenumbered(t *testing.T) {
	t.Parallel()

	// 100 秒ずつの 3 つの部分を、1 分ずつ途切れて録った録画。字幕は、どの部分でも 50 秒から 55 秒まで出る。
	const (
		length = 100
		gapped = 60
		first  = 20000
		second = first + length + gapped
		third  = second + length + gapped
		hour   = 3600
	)
	tests := []struct {
		name string
		// starts は、それぞれの部分の最初の映像の PTS (秒)。
		starts [3]uint64
		// shifted は、2 つ目の部分の字幕の時刻がずれる長さ (秒)。
		shifted int64
	}{
		{name: "PTS が続いている", starts: [3]uint64{first, second, third}},
		{name: "5 分戻り、次の途切れで元の続きに戻る", starts: [3]uint64{first, second - 300, third}},
		// 元の続きに戻った所を、PTS が続いているとしても、録画の終わりを 1 分より長くは過ぎない。
		{name: "2 分戻り、次の途切れで元の続きに戻る", starts: [3]uint64{first, second - 120, third}},
		{name: "1 時間先へ飛び、次の途切れで元の続きに戻る", starts: [3]uint64{first, second + hour, third}},
		{name: "20 時間の PTS が 0 から始まり、そのまま続く", starts: [3]uint64{20 * hour, 0, length + gapped}},
		// 飛んだ先が録画の終わりより前なので、映像が欠けただけの PTS と見分けられない。それでも、元の続きに戻った後はずれない。
		{name: "100 秒先へ飛び、次の途切れで元の続きに戻る", starts: [3]uint64{first, second + 100, third}, shifted: 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordedFrom := f.clock.Now().Add(-time.Hour)
			stream := tstest.NewStream(sid).Management(tt.starts[0] * sec)
			gaps := []aribcaption.Gap{}
			for i, start := range tt.starts {
				if i > 0 {
					to := recordedFrom.Add(time.Duration(i*(length+gapped)) * time.Second)
					gaps = append(gaps, aribcaption.Gap{From: to.Add(-gapped * time.Second), To: to})
				}
				stream.Tables()
				for half := range uint64(length * 2) {
					stream.Keyframe(start*sec + half*sec/2)
					switch half {
					case 100:
						stream.Statement((start+50)*sec, []byte(clearScreen+nihon))
					case 110:
						stream.Statement((start+55)*sec, []byte(clearScreen))
					}
				}
			}
			recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: stream.Bytes()})
			_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = $2 WHERE recording_id = $1",
				recordingID, recordedFrom.Add((third-first+length)*time.Second))
			require.NoError(t, err)
			encoded, err := json.Marshal(gaps)
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), "UPDATE recordings SET gaps = $2 WHERE id = $1", recordingID, encoded)
			require.NoError(t, err)

			require.NoError(t, work(t, f.worker(), recordingID))

			cues, _ := f.stored(t, recordingID)
			require.Len(t, cues, 3)
			// 途切れた所では、前の部分の最後のフレームの時刻に次の部分の最初のフレームをつなぐので、フレームの間隔だけ短くなる。
			for i, want := range []int64{50, second - first + 50 + tt.shifted, third - first + 50} {
				assert.InDelta(t, want*1000, cues[i].StartMs, 1000)
				assert.Equal(t, cues[i].StartMs+5000, cues[i].EndMs)
			}
		})
	}
}

// TestWorkerAlignsCaptionBeforeFirstVideo は、つなぎ目の後の字幕が、つなぎ目の後の最初の映像の PES より先に届いても、
// つなぎ目より後の字幕として時刻を求めることを確認する。次のセグメントは映像の PES の途中から始まることがある。
func TestWorkerAlignsCaptionBeforeFirstVideo(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	stream := tstest.NewStream(sid).Keyframe(20000 * sec).Management(20000 * sec)
	stream.Statement(20599*sec, []byte(clearScreen+nihon))
	video(stream, 20600*sec)
	// つなぎ目の前の字幕と、PTS が 5 分戻った後の字幕が、どちらも映像の PES の間に届く。
	stream.Statement(20601*sec, []byte(clearScreen)).Statement(20301*sec, []byte(clearScreen+nihon))
	video(stream, 20300*sec)
	stream.Statement(20305*sec, []byte(clearScreen))
	recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: stream.Bytes()})

	require.NoError(t, work(t, f.worker(), recordingID))

	cues, _ := f.stored(t, recordingID)
	require.Len(t, cues, 2)
	// 映像は 600 秒の少し後 (video の最後のフレーム) でつながる。
	assert.Equal(t, int64(599_000), cues[0].StartMs)
	assert.Equal(t, int64(601_000), cues[0].EndMs)
	assert.InDelta(t, 602_000, cues[1].StartMs, 100)
	assert.InDelta(t, 606_000, cues[1].EndMs, 100)
}

// video は、PTS が from から続く、1 秒分の映像の PES を足す。
func video(stream *tstest.Stream, from uint64) {
	stream.Keyframe(from)
	for i := range uint64(29) {
		stream.Frame(from + (i+1)*sec/30)
	}
}

// TestWorkerRecordsEmptyCaptions は、字幕のない録画も、取り出したことが分かるよう、空の字幕で書くことを確認する。
func TestWorkerRecordsEmptyCaptions(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, stateCompleted,
		segmentAt{name: segmentA, start: 0, data: tstest.NewStream(sid).Keyframe(100 * sec).Keyframe(110 * sec).Bytes()})

	require.NoError(t, work(t, f.worker(), recordingID))

	cues, grams := f.stored(t, recordingID)
	assert.Empty(t, cues)
	assert.Empty(t, grams)
}

// TestWorkerReplaces は、取り出し直したら、前の字幕を置き換えることを確認する。
func TestWorkerReplaces(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: captionSegment(100, 102)})
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_arib_captions (recording_id, extractor_version, extracted_at, cues, search_grams)
		VALUES ($1, 0, $2, '[{"startMs":0,"endMs":1,"text":"古い"}]', '{古い}')`, recordingID, f.clock.Now())
	require.NoError(t, err)

	require.NoError(t, work(t, f.worker(), recordingID))

	cues, grams := f.stored(t, recordingID)
	assert.Equal(t, []storedCue{{StartMs: 2000, EndMs: 7000, Text: wantText}}, cues)
	assert.NotContains(t, grams, "古い")
}

// TestWorkerCollectsUnknownDRCS は、置き換える文字を引けなかった外字を、見つけた録画と一緒に集めることを確認する (#2926)。
func TestWorkerCollectsUnknownDRCS(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	// DRCS-1 を G1 に指示し (ESC 0x29 0x20 0x41)、呼び出して符号 0x21 を書く。
	drcsCharacter := []byte{0x1B, 0x29, 0x20, 0x41, 0x0E, 0x21, 0x0F}
	pattern := []byte{0x12, 0x34}
	stream := tstest.NewStream(sid).Frame(99 * sec).Keyframe(100 * sec).Management(100 * sec)
	stream.DRCSStatement(102*sec, 4, 4, pattern, append([]byte(clearScreen), drcsCharacter...))
	recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: stream.Keyframe(110 * sec).Bytes()})

	require.NoError(t, work(t, f.worker(), recordingID))

	cues, _ := f.stored(t, recordingID)
	assert.Equal(t, []storedCue{{StartMs: 2000, EndMs: 10000, Text: "〓"}}, cues)
	var width, occurrences int
	var stored []byte
	var firstRecording uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT width, pattern, occurrences, first_recording_id FROM unknown_drcs WHERE md5 = $1`,
		ts.DRCSDigests(pattern, 4, 4, 2)[0]).Scan(&width, &stored, &occurrences, &firstRecording))
	assert.Equal(t, 4, width)
	assert.Equal(t, pattern, stored)
	assert.Equal(t, 1, occurrences)
	assert.Equal(t, recordingID, firstRecording)
}

// TestWorkerCancels は、取り出せない録画のジョブを、やり直さずに取りやめることを確認する。
func TestWorkerCancels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture) uuid.UUID
	}{
		{
			name:  "録画が消えた",
			setup: func(*testing.T, *fixture) uuid.UUID { return id.New() },
		},
		{
			name: "録画中",
			setup: func(t *testing.T, f *fixture) uuid.UUID {
				t.Helper()

				return f.recording(t, "recording", segmentAt{name: segmentA, start: 0, data: captionSegment(100, 102)})
			},
		},
		{
			name: "セグメントがない",
			setup: func(t *testing.T, f *fixture) uuid.UUID {
				t.Helper()

				return f.recording(t, stateCompleted)
			},
		},
		{
			name: "マウントしていないプールのセグメントがある",
			setup: func(t *testing.T, f *fixture) uuid.UUID {
				t.Helper()

				recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: captionSegment(100, 102)})
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
					VALUES ($1, $2, 'segment', 'other', 'b.m2ts', 2, $3, $3, $3)`, id.New(), recordingID, f.clock.Now())
				require.NoError(t, err)

				return recordingID
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			err := work(t, f.worker(), tt.setup(t, f))
			var cancel *river.JobCancelError
			require.ErrorAs(t, err, &cancel)
		})
	}
}

// TestWorkerSnoozesWhileLocked は、ほかでセグメントをつないでいる間は、読まずに後でやり直すことを確認する。
func TestWorkerSnoozesWhileLocked(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: captionSegment(100, 102)})
	conn, err := f.pool.Acquire(t.Context())
	require.NoError(t, err)
	defer conn.Release()
	locked, err := sqlc.New(conn).TryLockRecordingJoin(t.Context(), recordingID.String())
	require.NoError(t, err)
	require.True(t, locked)

	err = work(t, f.worker(), recordingID)
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
}

// TestEnqueuer は、TS のセグメントを書いた録画を終えたら、設定にかかわらず、取り出すジョブを重いジョブのキューに入れることを確認する。
func TestEnqueuer(t *testing.T) {
	t.Parallel()

	oneSegment := func() []map[string]string { return []map[string]string{{"poolId": poolID, "path": segmentA}} }
	tests := []struct {
		name    string
		kind    domain.NotificationKind
		payload map[string]any
		want    bool
	}{
		{
			name: "録画を終えたら、取り出すジョブを入れる", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: oneSegment()}, want: true,
		},
		{
			name: "字幕を自動生成しない設定の録画でも、取り出す", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: oneSegment(), "generateCaptions": false}, want: true,
		},
		{
			name: "セグメントのない録画では、何もしない", kind: domain.NotificationKindRecordingCompleted,
			payload: map[string]any{filesKey: []map[string]string{}}, want: false,
		},
		{
			name: "録画の失敗では、何もしない", kind: domain.NotificationKindRecordingFailed,
			payload: map[string]any{filesKey: oneSegment()}, want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := id.New()
			tt.payload["recordingId"] = recordingID.String()
			require.NoError(t, notification.Emit(t.Context(), f.pool, f.clock, tt.kind, tt.payload))
			_, err := notification.NewDispatcher(f.pool, f.clock, aribcaption.NewEnqueuer(f.inserter)).DispatchOnce(t.Context())
			require.NoError(t, err)

			want := map[uuid.UUID]string{}
			if tt.want {
				want[recordingID] = jobs.QueueMedia
			}
			assert.Equal(t, want, f.queued(t))
		})
	}
}

// queued は、入れた取り出しのジョブを、録画の ID ごとのキューの名前で返す。
func (f *fixture) queued(t *testing.T) map[uuid.UUID]string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT queue, args FROM river_job WHERE kind = $1", new(aribcaption.Args).Kind())
	require.NoError(t, err)
	defer rows.Close()
	queued := map[uuid.UUID]string{}
	for rows.Next() {
		var queue string
		var raw json.RawMessage
		require.NoError(t, rows.Scan(&queue, &raw))
		var args aribcaption.Args
		require.NoError(t, json.Unmarshal(raw, &args))
		queued[args.RecordingID] = queue
	}
	require.NoError(t, rows.Err())

	return queued
}

// TestWorkerSnoozesWhileFinalizing は、つないだファイルへの置き換えが終わるまでは、ディスクのセグメントがつなぐ前のままなので、
// 読まずに後でやり直すことを確認する (#1719)。
func TestWorkerSnoozesWhileFinalizing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.recording(t, stateCompleted, segmentAt{name: segmentA, start: 0, data: captionSegment(100, 102)})
	_, err := f.pool.Exec(t.Context(), `INSERT INTO river_job (args, kind, max_attempts, queue, priority, state, scheduled_at)
		VALUES (jsonb_build_object('recordingId', $1::text), $2, 3, 'media', 1, 'available', now())`,
		recordingID.String(), new(segjoin.FinalizeArgs).Kind())
	require.NoError(t, err)

	err = work(t, f.worker(), recordingID)
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
}
