package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// ErrTimeshiftNotFound は、サービスをタイムシフトで録っていないことを表す。
var ErrTimeshiftNotFound = errors.New("the service is not recorded for timeshift")

// TimeshiftSource は、タイムシフトのバッファのチャンクを、録画のセグメントと同じく、インデックスを使って連結して流す (設計書 5.7、7.2)。
// 同じストリームを区切っただけのチャンクは、バイトをそのままつなぎ、引き継ぎで重なったチャンクは切り詰める。
// バッファは終わらないので、書いている途中のチャンクの末尾まで読んだら、伸びるのと、次のチャンクができるのを待ちながら流し続ける。
type TimeshiftSource struct {
	db       sqlc.DBTX
	streamer *streamer
}

// NewTimeshiftSource は TimeshiftSource を返す。store は、このインスタンスのタイムシフトのディレクトリとデータディレクトリ。
// pollInterval が 0 なら 500 ミリ秒にする。
func NewTimeshiftSource(db sqlc.DBTX, store *kago.Store, pollInterval time.Duration) *TimeshiftSource {
	return &TimeshiftSource{db: db, streamer: newStreamer(store, pollInterval)}
}

// Open は、サービスのバッファを、from の時刻を再生の時間の起点にして開く。from より前に終わったチャンクは流さない。
// from がバッファの始まりより前か、チャンクの間の穴にあれば、その後の最初のチャンクから流し、位置は from からの時間で表す。
// ライブ視聴の画面は、開いたときのバッファの始まりを起点にし続けるので、古いチャンクを破棄した後も、位置をずらさないためである。
// タイムシフトのディレクトリがなければ ErrNotMounted、サービスを録っていなければ ErrTimeshiftNotFound、
// from より後のチャンクがなければ ErrNoSegment を返す。
func (s *TimeshiftSource) Open(ctx context.Context, serviceID int64, from time.Time) (*Recording, error) {
	return s.open(ctx, serviceID, from, time.Time{})
}

// timeshiftTimeline は、サービスのバッファの、since より後まで録ったチャンクの並び。
type timeshiftTimeline struct {
	source    *TimeshiftSource
	serviceID int64
	since     time.Time
	// until は、並びに入れるチャンクの始まりの上限。ゼロなら、since より後のチャンクをすべて入れる。
	// バッファの一部だけを読むときに、遠い先のチャンクのインデックスを読まないようにする (#2665)。
	until time.Time
}

var _ timeline = new(timeshiftTimeline)

// load は、チャンクを始まりの順に読む。前のチャンクの終わりと同じ時刻に始まったチャンクは、mikan が同じストリームを区切って
// 書き続けたもの (設計書 5.7) なので、続きとして扱う。
func (t *timeshiftTimeline) load(ctx context.Context) ([]*segment, error) {
	chunks, err := sqlc.New(t.source.db).ListTimeshiftChunksSince(ctx, sqlc.ListTimeshiftChunksSinceParams{ServiceID: t.serviceID, Since: t.since})
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift chunks: %w", err)
	}
	segments := make([]*segment, 0, len(chunks))
	for i := range chunks {
		chunk := &chunks[i]
		if !t.until.IsZero() && chunk.StartedAt.After(t.until) {
			break
		}
		seg := &segment{
			id: chunk.ID, poolID: kago.TimeshiftPoolID, path: chunk.Path, startedAt: chunk.StartedAt, endedAt: chunk.EndedAt,
			open: chunk.EndedAt == nil, continues: false, continued: false, index: []ts.IndexEntry{}, opener: nil, size: -1,
		}
		if i > 0 {
			prev := segments[i-1]
			seg.continues = prev.endedAt != nil && prev.endedAt.Equal(seg.startedAt)
			prev.continued = seg.continues
		}
		if seg.index, err = t.source.streamer.readIndex(kago.IndexLocation(chunk.ID)); err != nil {
			return nil, err
		}
		segments = append(segments, seg)
	}

	return segments, nil
}

// inProgress は、サービスをまだタイムシフトで録っているかを返す。録っている間は、チューナーを予約に渡したり、
// 録り直すのを待ったりしてチャンクが途切れても、次のチャンクができるのを待つ。
func (t *timeshiftTimeline) inProgress(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, database.FallbackQueryTimeout)
	defer cancel()
	exists, err := sqlc.New(t.source.db).TimeshiftChannelExists(ctx, t.serviceID)
	if err != nil {
		return false, fmt.Errorf("failed to check the timeshift channel: %w", err)
	}

	return exists, nil
}

// segmentClosed は、チャンクを書き終えたかどうかを返す。チャンクの行が消えたら、破棄したので、流すのをやめる。
func (t *timeshiftTimeline) segmentClosed(ctx context.Context, segmentID uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, database.FallbackQueryTimeout)
	defer cancel()
	endedAt, err := sqlc.New(t.source.db).GetTimeshiftChunkEnd(ctx, segmentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to get the timeshift chunk: %w", err)
	}

	return endedAt != nil, nil
}

// TimeshiftRun は、バッファのうち、mikan が同じストリームを区切って書き続けた、続いたチャンクの並び (#826)。
// 録画の開始が遅れたとき、mikan が、予定の開始からの分を、バッファから録画のセグメントにコピーするのに使う (設計書 5.7)。
type TimeshiftRun struct {
	// From は、コピーし始める時刻。並びの最初のチャンクの始まりか、OpenRuns に渡した from の遅いほう。
	From time.Time
	// To は、並びの最後のチャンクの終わり。書いている途中なら nil で、開いた時点の大きさまでコピーする。
	To        *time.Time
	recording *Recording
	// limits は、書いている途中のチャンクの、開いた時点の大きさ。そこまでをコピーする。
	limits map[uuid.UUID]int64
	// until は、コピーし終える時刻。ゼロなら、並びの終わりまでコピーする。
	until time.Time
	// lastWrite は、最後のチャンクが書いている途中なら、開いた時点のファイルの更新時刻。mikan が落ちて閉じられずに残ったチャンクは、
	// ここで書くのが止まっている。
	lastWrite *time.Time
}

// OpenRuns は、サービスのバッファのうち、from より後まで録ったチャンクを、続いたチャンクの並びごとに、始まりの順に開く。
// 並びの間は、チューナーを予約に渡したり、mikan が録り直したりして途切れた区間なので、録画では別のセグメントにする。
// 書いている途中のチャンクは、開いた時点の大きさまでをコピーし、伸びるのを待たない。録画の続きは、mikan がライブのストリームで書いているためである。
// タイムシフトのディレクトリがなければ ErrNotMounted、サービスを録っていなければ ErrTimeshiftNotFound を返す。
func (s *TimeshiftSource) OpenRuns(ctx context.Context, serviceID int64, from time.Time) ([]*TimeshiftRun, error) {
	if !s.streamer.store.HasTimeshiftDir() {
		return nil, ErrNotMounted
	}
	exists, err := sqlc.New(s.db).TimeshiftChannelExists(ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("failed to check the timeshift channel: %w", err)
	}
	if !exists {
		return nil, ErrTimeshiftNotFound
	}

	return s.openRuns(ctx, serviceID, from)
}

// OpenRange は、OpenRuns と同じく、サービスのバッファのうち from から to までを、続いたチャンクの並びごとに開く。
// to より後に始まった並びは返さない。並びは、to の位置か、その後の最初の I フレームの手前で切る (#1057)。
// 切った並びの To は to にする。放送が終わった番組を、バッファから録画に昇格するのに使う (設計書 5.7)。
// 昇格している範囲のチャンクは、サービスをタイムシフトから外しても破棄しないので、録っているかは確認しない。
// タイムシフトのディレクトリがなければ ErrNotMounted を返す。
func (s *TimeshiftSource) OpenRange(ctx context.Context, serviceID int64, from, to time.Time) ([]*TimeshiftRun, error) {
	if !s.streamer.store.HasTimeshiftDir() {
		return nil, ErrNotMounted
	}
	runs, err := s.openRuns(ctx, serviceID, from)
	if err != nil {
		return nil, err
	}
	result := []*TimeshiftRun{}
	for _, run := range runs {
		if !run.From.Before(to) {
			break
		}
		end := to
		switch {
		case run.To != nil:
			end = minTime(*run.To, to)
		case run.lastWrite != nil:
			// 閉じられずに残ったチャンクは、最後に書いた時刻までしか録れていない。録っている途中なら、今まで書いているので to まで。
			end = minTime(*run.lastWrite, to)
		}
		run.To = &end
		run.until = to
		result = append(result, run)
	}

	return result, nil
}

// open は、Open と同じくバッファを開く。until がゼロでなければ、until より後に始まったチャンクは並びに入れず、インデックスも読まない。
func (s *TimeshiftSource) open(ctx context.Context, serviceID int64, from, until time.Time) (*Recording, error) {
	if !s.streamer.store.HasTimeshiftDir() {
		return nil, ErrNotMounted
	}
	exists, err := sqlc.New(s.db).TimeshiftChannelExists(ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("failed to check the timeshift channel: %w", err)
	}
	if !exists {
		return nil, ErrTimeshiftNotFound
	}
	tl := &timeshiftTimeline{source: s, serviceID: serviceID, since: from, until: until}
	segments, err := tl.load(ctx)
	if err != nil {
		return nil, err
	}
	if len(segments) == 0 {
		return nil, ErrNoSegment
	}

	pruned, err := sqlc.New(s.db).ListPrunedTimeshiftChunks(ctx, sqlc.ListPrunedTimeshiftChunksParams{
		ServiceID: serviceID, Since: from, Until: segments[len(segments)-1].startedAt,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the pruned timeshift chunks: %w", err)
	}
	segments, pruned = skipIsolated(segments, pruned)
	first := segments[0].startedAt
	skip := from.Sub(first)
	if skip < 0 {
		skip = -positionAfterPruned(pruned, from, first)
	}

	return &Recording{streamer: s.streamer, timeline: tl, InProgress: true, segments: segments, skip: skip}, nil
}

// skipIsolated は、後のチャンクを先に破棄して、間の抜けた手前に残っているチャンクを、並び segments から除き、破棄したもの pruned に加えて返す。
// 録画に昇格している番組のチャンクは、保持時間を過ぎても残るので、後のチャンクが先に破棄される (設計書 5.7)。
// 残ったチャンクから位置を数えると、間の破棄したチャンクの分だけ、後のチャンクの位置がずれる。
// どちらの並びも始まりの順で、segments の最後の 1 つは除かない。
func skipIsolated(segments []*segment, pruned []sqlc.ListPrunedTimeshiftChunksRow) ([]*segment, []sqlc.ListPrunedTimeshiftChunksRow) {
	var prunedUntil time.Time
	for _, chunk := range pruned {
		prunedUntil = maxTime(prunedUntil, chunk.EndedAt)
	}
	for len(segments) > 1 && segments[0].endedAt != nil && segments[0].endedAt.Before(prunedUntil) {
		ended, next := *segments[0].endedAt, segments[1].startedAt
		// 間に破棄したチャンクがあれば、途切れを残していたかは、破棄したチャンクの記録で分かる。残っているチャンクが隣り合うときだけ確認する。
		adjacent := !slices.ContainsFunc(pruned, func(chunk sqlc.ListPrunedTimeshiftChunksRow) bool {
			return chunk.StartedAt.Before(next) && chunk.EndedAt.After(ended)
		})
		pruned = append(pruned, sqlc.ListPrunedTimeshiftChunksRow{
			StartedAt: segments[0].startedAt, EndedAt: ended,
			GapBeforeKept: false, GapAfterKept: adjacent && keptBetween(segments[0], segments[1]),
		})
		segments = segments[1:]
	}
	slices.SortStableFunc(pruned, func(a, b sqlc.ListPrunedTimeshiftChunksRow) int { return a.StartedAt.Compare(b.StartedAt) })

	return segments, pruned
}

// positionAfterPruned は、from を起点にした、残っている最初のチャンクの始まり first の再生の位置を返す。
// pruned は、破棄したチャンクのうち、from から first までに録っていたもの (始まりの順)。破棄する前と同じ位置になるように、
// 途切れた区間は、再生の時間に残していたもの (#3417) だけを含め、重なった区間は 1 度だけ数える。起点が途切れの中なら、次に録れているところまでの時間は含める。
// pruned がなければ、from から first までの時間を返す。
func positionAfterPruned(pruned []sqlc.ListPrunedTimeshiftChunksRow, from, first time.Time) time.Duration {
	if len(pruned) == 0 {
		return first.Sub(from)
	}
	// covered は、ここまでに数えた範囲の終わり。
	covered := maxTime(pruned[0].StartedAt, from)
	position := covered.Sub(from)
	// gapKept は、covered の後の途切れを再生の時間に残していたと、covered で終わるチャンクが記録しているかどうか。
	gapKept := false
	for _, chunk := range pruned {
		start, end := maxTime(chunk.StartedAt, covered), minTime(chunk.EndedAt, first)
		if !end.After(start) {
			continue
		}
		if gapKept || chunk.GapBeforeKept {
			position += keptLength(covered, start)
		}
		position += end.Sub(start)
		covered, gapKept = end, chunk.GapAfterKept
	}
	if gapKept {
		position += keptLength(covered, first)
	}

	return position
}

// keptLength は、再生の時間に残していたと記録された、from から to までの途切れの長さを返す。
// 残す途切れは ts.MaxKeyframeInterval までなので、それより長ければ 0 にする。終わりが始まりより後でないチャンクは、破棄しても記録に残らず、
// 隣のチャンクの記録だけが残って、離れたチャンクまでの長い途切れを残していたように見えるためである。
func keptLength(from, to time.Time) time.Duration {
	length := to.Sub(from)
	if length <= 0 || length > ts.MaxKeyframeInterval {
		return 0
	}

	return length
}

// openRuns は、OpenRuns と同じく並びを開く。サービスをタイムシフトで録っているかは確認しない。
func (s *TimeshiftSource) openRuns(ctx context.Context, serviceID int64, from time.Time) ([]*TimeshiftRun, error) {
	segments, err := (&timeshiftTimeline{source: s, serviceID: serviceID, since: from, until: time.Time{}}).load(ctx)
	if err != nil {
		return nil, err
	}
	runs := []*TimeshiftRun{}
	for start := 0; start < len(segments); {
		end := start + 1
		for end < len(segments) && segments[end].continues {
			end++
		}
		run, err := s.openRun(segments[start:end], from)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
		start = end
	}

	return runs, nil
}

// openRun は、続いたチャンクの並び segments を、from からコピーできるように開く。書いている途中のチャンクは、今の大きさをコピーする範囲の終わりにする。
func (s *TimeshiftSource) openRun(segments []*segment, from time.Time) (*TimeshiftRun, error) {
	last := segments[len(segments)-1]
	// 書いている途中のチャンクは、計測した大きさで切るので、末尾の PES が途中で切れることがある。
	// 録画の再生とセグメントをつなぐ処理は、ライブのセグメントとの重なりで切り詰めるので、そのままコピーする。
	limits := map[uuid.UUID]int64{}
	var lastWrite *time.Time
	for _, seg := range segments {
		if !seg.open {
			continue
		}
		info, err := s.streamer.store.Stat(seg.poolID, seg.path)
		if err != nil {
			return nil, fmt.Errorf("failed to inspect the timeshift chunk: %w", err)
		}
		limits[seg.id] = info.Size()
		if seg == last {
			lastWrite = new(info.ModTime())
		}
	}
	first := segments[0]
	start := first.startedAt
	if from.After(start) {
		start = from
	}
	run := &TimeshiftRun{
		From: start, To: last.endedAt,
		recording: &Recording{
			streamer: s.streamer, timeline: &snapshotTimeline{segments: segments}, InProgress: false,
			segments: segments, skip: max(from.Sub(first.startedAt), 0),
		},
		limits: limits, until: time.Time{}, lastWrite: lastWrite,
	}

	return run, nil
}

// Write は、並びを From の手前の I フレームから w にコピーする。書いている途中のチャンクは、開いた時点の大きさまでコピーして終える。
// コピーし終える時刻があれば、その位置か、その後の最初の I フレームの手前で終え、その後のチャンクはコピーしない (#2390)。
func (r *TimeshiftRun) Write(ctx context.Context, w io.Writer) error {
	pos := r.recording.Seek(0)
	for _, p := range pos.pieces {
		if limit, ok := r.limits[p.segment.id]; ok && (p.to < 0 || p.to > limit) {
			p.to = limit
		}
	}
	if !r.until.IsZero() {
		// 流し始める I フレームは From より Before だけ前にあるので、そこから until までの長さで切る。
		pos.pieces = cutAt(pos.pieces, r.until.Sub(r.From)+pos.Before)
	}

	// 開いた時点の範囲だけをコピーする。後に並ぶチャンクを探して流すと、切った位置より後と、開いた時点の大きさより後もコピーしてしまう。
	_, _, err := r.recording.streamer.serve(ctx, w, r.recording.timeline, pos.pieces, nil, 0)

	return err
}

// cutAt は、範囲の並び pieces を、最初の I フレームからの再生の時間 (walk) が length 以上になる最初の I フレームの手前で切る。
// そのような I フレームがなければ、切らずに返す。インデックスのないセグメントは、その始まりでしか切れない。
func cutAt(pieces []*piece, length time.Duration) []*piece {
	cut, offset := -1, int64(0)
	walk(pieces, func(i int, o int64, at time.Duration, _ int64) {
		if cut < 0 && at > 0 && at >= length {
			cut, offset = i, o
		}
	})
	if cut < 0 {
		return pieces
	}
	if offset <= pieces[cut].from {
		return pieces[:cut]
	}
	pieces[cut].to = offset

	return pieces[:cut+1]
}

// snapshotTimeline は、開いた時点のチャンクの並び。並びは増えず、書いている途中のチャンクも、書き終えたものとして扱い、伸びるのを待たない。
// TimeshiftRun.Write は、後に並ぶチャンクを探さないので、load と inProgress は使わない。
type snapshotTimeline struct {
	segments []*segment
}

var _ timeline = new(snapshotTimeline)

func (t *snapshotTimeline) load(context.Context) ([]*segment, error) {
	return t.segments, nil
}

func (t *snapshotTimeline) inProgress(context.Context) (bool, error) {
	return false, nil
}

func (t *snapshotTimeline) segmentClosed(context.Context, uuid.UUID) (bool, error) {
	return true, nil
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}
