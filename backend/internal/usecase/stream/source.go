package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// kindSegment は、recording_files の、TS のセグメントの種類。
	kindSegment = "segment"
	// stateRecording は、録画中の録画の状態。
	stateRecording = "recording"
	// defaultPollInterval は、追っかけ再生で、録画中のファイルが伸びるのを確認する間隔。
	defaultPollInterval = 500 * time.Millisecond
)

var (
	// ErrRecordingNotFound は、録画がないことを表す。
	ErrRecordingNotFound = errors.New("recording not found")
	// ErrNotMounted は、録画が、このインスタンスにマウントしていないプールにあることを表す。
	ErrNotMounted = errors.New("the recording is on a storage pool that this server does not mount")
	// ErrNoSegment は、録画に流せるセグメントがないことを表す。
	ErrNoSegment = errors.New("the recording has no segment to play")
)

// File は、流すセグメントのファイル。*os.File と、ライブラリのファイル (medialib.File) が満たす。
type File interface {
	io.Reader
	io.ReaderAt
	io.Seeker
	io.Closer
	Stat() (fs.FileInfo, error)
}

var _ File = new(os.File)

// timeline は、連結して流すセグメントの並び。録画のセグメントか、タイムシフトのチャンクを、DB から引く。
type timeline interface {
	// load は、セグメントを、始まりの順に、インデックスと一緒に読む。
	load(ctx context.Context) ([]*segment, error)
	// inProgress は、セグメントがまだ増えるかどうかを返す。録画なら録画中かどうか。
	inProgress(ctx context.Context) (bool, error)
	// segmentClosed は、セグメントを書き終えたかどうかを返す。行が消えたら、書き終えたものとみなす。
	segmentClosed(ctx context.Context, segmentID uuid.UUID) (bool, error)
}

// streamer は、セグメントの並びを、指定した範囲から連結して流す。書いている途中のセグメントは、伸びるのを待ちながら流す。
type streamer struct {
	store *kago.Store
	// pollInterval は、追っかけ再生で、書いている途中のファイルが伸びるのを確認する間隔。
	pollInterval time.Duration
}

// newStreamer は streamer を返す。pollInterval が 0 なら 500 ミリ秒にする。
func newStreamer(store *kago.Store, pollInterval time.Duration) *streamer {
	if pollInterval == 0 {
		pollInterval = defaultPollInterval
	}

	return &streamer{store: store, pollInterval: pollInterval}
}

// RecordingSource は、録画のセグメントを、インデックスを使って、指定した位置から連結して流す。
// 引き継ぎで重なった区間は切り詰める。録画中の録画は、ファイルの末尾まで読んだら、ファイルが伸びるのを待ちながら流し続ける。
// tenban の録画の配信と、kyusu の録画のトランスコードが使う。
type RecordingSource struct {
	db       sqlc.DBTX
	streamer *streamer
}

// NewRecordingSource は RecordingSource を返す。store は、このインスタンスにマウントされたプール。
// pollInterval が 0 なら 500 ミリ秒にする。
func NewRecordingSource(db sqlc.DBTX, store *kago.Store, pollInterval time.Duration) *RecordingSource {
	return &RecordingSource{db: db, streamer: newStreamer(store, pollInterval)}
}

// Recording は、開いた録画か、タイムシフトのバッファ。開いた時点のセグメントとインデックスを持つ。
type Recording struct {
	streamer *streamer
	timeline timeline
	// InProgress は、開いた時点で録画中だったかどうか。タイムシフトのバッファは、常に録画中として扱う。
	InProgress bool
	segments   []*segment
	// skip は、最初のセグメントの始まりから、再生の時間の起点までの時間。タイムシフトのバッファを、番組の先頭から流すのに使う。
	// Seek と Position.At の時間は、ここからの時間で表す。起点が最初のセグメントの始まりより前なら負になる。録画では 0。
	skip time.Duration
}

// FileName は、保存させるときのファイル名。最初のセグメントのファイルの名前にする。名前が確定する前の録画でも、
// 確定した後の名前にする (#2449)。
func (r *Recording) FileName() string {
	return kago.TrimPart(path.Base(r.segments[0].path))
}

// Position は、録画を流し始める位置。
type Position struct {
	// At は、録画の始まりから、流し始める I フレームまでの時間。
	At time.Duration
	// Before は、流し始める I フレームが、起点よりどれだけ前にあるか。タイムシフトのバッファの起点が I フレームの間にあると、
	// その手前の I フレームから流すので、起点より前の映像が入る。At は 0 にし、ここに前にはみ出た分を持つ。録画では 0。
	Before time.Duration
	pieces []*piece
}

// Open は、録画を開く。録画がなければ ErrRecordingNotFound、このインスタンスにマウントしていないプールにあれば ErrNotMounted、
// 流せるセグメントがなければ ErrNoSegment を返す。
func (s *RecordingSource) Open(ctx context.Context, recordingID uuid.UUID) (*Recording, error) {
	recording, err := sqlc.New(s.db).GetRecording(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRecordingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the recording: %w", err)
	}
	tl := &recordingTimeline{source: s, id: recordingID}
	segments, err := tl.load(ctx)
	if err != nil {
		return nil, err
	}
	if len(segments) == 0 {
		return nil, ErrNoSegment
	}

	return &Recording{streamer: s.streamer, timeline: tl, InProgress: recording.State == stateRecording, segments: segments, skip: 0}, nil
}

// Seek は、録画の始まりから start の位置の手前の I フレームを、流し始める位置として返す。
// 起点より手前の I フレームから流すときは、At を 0 にする。
func (r *Recording) Seek(start time.Duration) *Position {
	pieces, at := plan(r.segments, start+r.skip)

	return &Position{At: max(at-r.skip, 0), Before: max(r.skip-at, 0), pieces: pieces}
}

// Keyframes は、流す I フレームの、録画の始まり (タイムシフトのバッファでは起点) からの時間を、順に返す。
// 引き継ぎで切り詰める区間の I フレームと、起点より前の I フレームは含めない。インデックスのないセグメントは、その始まりだけを含める。
func (r *Recording) Keyframes() []time.Duration {
	points := r.KeyframePoints()
	times := make([]time.Duration, 0, len(points))
	for _, point := range points {
		times = append(times, point.At)
	}

	return times
}

// KeyframePoints は、Keyframes と同じ I フレームの、起点からの時間と PTS を、順に返す。
// kyusu が、録画の映像を変換せずに配信するとき、I フレームの位置でセグメントを切るのに使う (#806)。
func (r *Recording) KeyframePoints() []Keyframe {
	points := keyframePoints(r.segments)
	if r.skip == 0 {
		return points
	}
	shifted := make([]Keyframe, 0, len(points))
	for _, point := range points {
		if at := point.At - r.skip; at >= 0 {
			shifted = append(shifted, Keyframe{At: at, PTS: point.PTS})
		}
	}

	return shifted
}

// Indexed は、インデックスのあるセグメントがあるかどうかを返す。インポートした直後の録画は、解析するまでインデックスがない。
func (r *Recording) Indexed() bool {
	return slices.ContainsFunc(r.segments, func(seg *segment) bool { return len(seg.index) > 0 })
}

// Duration は、最初の I フレームから流したときの、録画の再生の時間 (途切れた区間を含めない) を返す。
// 最後の I フレームの後には、その前の I フレームの間隔だけフレームが続くものとする。
// インデックスのないセグメントがあれば、そのセグメントの長さが分からないので、false を返す。録画の変換の進み具合の見込みに使う (#1511)。
func (r *Recording) Duration() (time.Duration, bool) {
	if slices.ContainsFunc(r.segments, func(seg *segment) bool { return len(seg.index) == 0 }) {
		return 0, false
	}
	points := r.Keyframes()
	if len(points) < 2 {
		return 0, false
	}
	last := points[len(points)-1]

	return last + (last - points[len(points)-2]), true
}

// Write は、pos から録画を w に流す。録画中なら、録画が終わるまで流し続ける。
func (r *Recording) Write(ctx context.Context, w io.Writer, pos *Position) error {
	return r.streamer.write(ctx, w, r.timeline, pos.pieces)
}

// recordingTimeline は、録画のセグメントの並び。
type recordingTimeline struct {
	source *RecordingSource
	id     uuid.UUID
}

var _ timeline = new(recordingTimeline)

func (t *recordingTimeline) load(ctx context.Context) ([]*segment, error) {
	files, err := sqlc.New(t.source.db).ListRecordingFiles(ctx, t.id)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	store := t.source.streamer.store
	segments := []*segment{}
	for i := range files {
		file := &files[i]
		if file.Kind != kindSegment {
			continue
		}
		if _, err := store.Path(file.PoolID, file.Path); errors.Is(err, kago.ErrPoolNotMounted) {
			return nil, ErrNotMounted
		} else if err != nil {
			return nil, err
		}
		seg := &segment{
			id: file.ID, poolID: file.PoolID, path: file.Path, startedAt: file.StartedAt, endedAt: file.EndedAt, open: file.EndedAt == nil,
			continues: false, continued: false, index: []ts.IndexEntry{}, opener: nil, size: -1,
		}
		if !seg.open {
			seg.size = file.Size
		}
		if seg.index, err = t.source.streamer.readIndex(kago.IndexLocation(file.ID)); err != nil {
			return nil, err
		}
		segments = append(segments, seg)
	}

	return segments, nil
}

// joined は、セグメント segmentID をつないだファイルのセグメントと、元のセグメントの位置に足すと、つないだファイルの位置になる
// バイト数を返す (#2398)。つないでいなければ false を返す。
func (t *recordingTimeline) joined(ctx context.Context, segmentID uuid.UUID) (*segment, int64, bool, error) {
	row, err := sqlc.New(t.source.db).GetRecordingJoinShift(ctx, segmentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, fmt.Errorf("failed to get the joined segment: %w", err)
	}
	seg := &segment{
		id: row.ID, poolID: row.PoolID, path: row.Path, startedAt: row.StartedAt, endedAt: row.EndedAt, open: false,
		continues: false, continued: false, index: []ts.IndexEntry{}, opener: nil, size: row.Size,
	}

	return seg, row.Shift, true, nil
}

// inProgress は、録画がまだ録画中かどうかを返す。
// 流している間に DB から取得するときは、DB への接続が詰まっても流すのを止めないよう、database.FallbackQueryTimeout で打ち切る。
func (t *recordingTimeline) inProgress(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, database.FallbackQueryTimeout)
	defer cancel()
	recording, err := sqlc.New(t.source.db).GetRecording(ctx, t.id)
	if err != nil {
		return false, fmt.Errorf("failed to get the recording: %w", err)
	}

	return recording.State == stateRecording, nil
}

// segmentClosed は、セグメントを書き終えたかどうかを返す。録画が終わっていれば、書き終えたものとみなす。
func (t *recordingTimeline) segmentClosed(ctx context.Context, segmentID uuid.UUID) (bool, error) {
	recording, err := t.inProgress(ctx)
	if err != nil || !recording {
		return true, err
	}
	listCtx, cancel := context.WithTimeout(ctx, database.FallbackQueryTimeout)
	defer cancel()
	files, err := sqlc.New(t.source.db).ListRecordingFiles(listCtx, t.id)
	if err != nil {
		return false, fmt.Errorf("failed to list the recording files: %w", err)
	}
	for _, file := range files {
		if file.ID == segmentID {
			return file.EndedAt != nil, nil
		}
	}

	// セグメントの行が消えたら、録画を消したので、流すのをやめる。
	return true, nil
}

// readIndex は、インデックスを読む。書いている途中のインデックスの、書きかけの最後の記録は読まない。インデックスがなければ、空を返す。
func (s *streamer) readIndex(index *kago.Location) ([]ts.IndexEntry, error) {
	file, err := s.store.Open(index.PoolID, index.Path)
	if errors.Is(err, os.ErrNotExist) {
		return []ts.IndexEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open the index: %w", err)
	}
	defer file.Close()
	entries, err := ts.ReadIndex(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read the index %s/%s: %w", index.PoolID, index.Path, err)
	}

	return entries, nil
}

// write は、pieces を順に流す。流し終えたら、後に並ぶセグメントを探して流し続ける。
// 録画中の録画は、引き継ぎや再接続で新しいセグメントができるので、録画が終わるまで、それを待って流す。
// 追っかけ再生が録画に遅れていても、録画が終わる前にできたセグメントは、すべて流す。
func (s *streamer) write(ctx context.Context, w io.Writer, tl timeline, pieces []*piece) error {
	var last *segment
	var end int64
	for {
		pieces = withoutUnstarted(pieces)
		served, servedEnd, err := s.serve(ctx, w, tl, pieces, last, end)
		switch {
		case errors.Is(err, os.ErrNotExist) && served == last && unstarted(pieces[0].segment):
			// 開く前に、何も書かれないまま消えた。何も流さずに、その後に始まったセグメントを探す。
			last, end = pieces[0].segment, 0
		case err != nil:
			return err
		default:
			last, end = served, servedEnd
		}
		pieces = []*piece{}
		inProgress, err := tl.inProgress(ctx)
		var next []*piece
		var wait bool
		if err == nil {
			next, wait, err = s.following(ctx, tl, last, end, inProgress)
		}
		if err != nil {
			// DB に届かない間は、流し終えたところで、届くようになるのを待つ (#1084)。録画が終わったかも、次のセグメントも分からないためである。
			if err := s.waitForDatabase(ctx, err); err != nil {
				return err
			}

			continue
		}
		if len(next) == 0 {
			if !inProgress && !wait {
				return nil
			}
			if err := sleep(ctx, s.pollInterval); err != nil {
				return err
			}
		}
		pieces = next
	}
}

// unstarted は、並びを読んだ時点で、seg が書き始めたばかり (インデックスがない) だったかどうか。
// 前のセグメントの続き (continues) は、区切りだけ替えて書き続けたものなので、何も書かれないまま消えることはない。
func unstarted(seg *segment) bool {
	return seg.open && !seg.continues && len(seg.index) == 0
}

// withoutUnstarted は、2 つ目から後の、書き始めたばかりのセグメントを、その後ろごと pieces から外す。
// mikan は、何も書かずに閉じたセグメントを消し、次のセグメントに同じ名前を使うので、前のセグメントを流し終えたときには、
// 別のセグメントのファイルになっていることがある。外したセグメントは、前のセグメントを流し終えたときに following が探し直す。
func withoutUnstarted(pieces []*piece) []*piece {
	for i := 1; i < len(pieces); i++ {
		if unstarted(pieces[i].segment) {
			return pieces[:i]
		}
	}

	return pieces
}

// serve は、pieces を順に流し、最後に流したセグメントと、そのセグメントの流し終えた位置を返す。
// last と end は、その前に流したセグメントと流し終えた位置で、なければ nil と 0。後に並ぶセグメントは探さない。
//
// セグメントのファイルがなく、そのセグメントをつないだファイルがあれば、つないだファイルの同じ位置から終わりまで流し、残りの範囲は流さない (#2398)。
// つないだファイルは、残りのセグメントの続きも入っているからである。
func (s *streamer) serve(ctx context.Context, w io.Writer, tl timeline, pieces []*piece, last *segment, end int64) (*segment, int64, error) {
	for _, p := range pieces {
		// joined は、前のセグメントに続けて流すかどうか。最初の範囲は、プレイヤーが読み始めるところなので、つなぎ目にならない。
		served, err := s.servePiece(ctx, w, tl, p, last != nil)
		if errors.Is(err, os.ErrNotExist) {
			// ファイルを開けないときは、まだ何も書いていない。
			joined, shift, ok, joinedErr := joinedOf(ctx, tl, p.segment.id)
			if joinedErr != nil {
				return last, end, errors.Join(err, joinedErr)
			}
			if ok {
				served, err = s.servePiece(ctx, w, tl, &piece{segment: joined, from: p.from + shift, to: -1}, last != nil)
				if err != nil {
					return last, end, err
				}

				return joined, served, nil
			}
		}
		if err != nil {
			return last, end, err
		}
		last, end = p.segment, served
	}

	return last, end, nil
}

// joinedTimeline は、セグメントをつないだファイルを引ける timeline。録画のセグメントだけがつながる (#2398)。
type joinedTimeline interface {
	joined(ctx context.Context, segmentID uuid.UUID) (*segment, int64, bool, error)
}

var _ joinedTimeline = new(recordingTimeline)

// joinedOf は、tl がセグメントをつなぐなら、セグメント segmentID をつないだファイルのセグメントと、位置の差を返す。
func joinedOf(ctx context.Context, tl timeline, segmentID uuid.UUID) (*segment, int64, bool, error) {
	jt, ok := tl.(joinedTimeline)
	if !ok {
		return nil, 0, false, nil
	}

	return jt.joined(ctx, segmentID)
}

// following は、流し終えた last より後に並ぶセグメントを、互いの重なりを切り詰めて返す。セグメントは始まりの順に並ぶ。
// last は最後まで流したので、last と次のセグメントの重なりは、次のセグメントの側で、last の最後の I フレームより後から流して切り詰める。
// 次のセグメントが last の続き (continues) なら、バイトをそのままつなぐので、始まりから流す。
// 次のセグメントのインデックスがまだ追いついていなければ、wait を true にして、何も返さない。
// 書き終えたのにインデックスのない次のセグメントは、始まりから流す。
//
// 流している間にセグメントをつないだら、つないだファイルの、流し終えた位置 end に当たるところから続けて流す (#2398)。
// 流し終えたセグメントの行が消えたときと、最初のセグメントの、つなぐ前の小さいファイルを流し終えたときである。
//
// last が何も書かれないまま消えていれば、mikan がつなぎ直しているので、その後に始まったセグメントへ進む。
func (s *streamer) following(ctx context.Context, tl timeline, last *segment, end int64, inProgress bool) ([]*piece, bool, error) {
	loadCtx, cancel := context.WithTimeout(ctx, database.FallbackQueryTimeout)
	defer cancel()
	segments, err := tl.load(loadCtx)
	if err != nil {
		return nil, false, err
	}
	position := slices.IndexFunc(segments, func(seg *segment) bool { return seg.id == last.id })
	if replacedByJoin(segments, position, last) {
		pieces, wait, ok, err := s.continueJoined(loadCtx, tl, last, end)
		if err != nil || ok {
			return pieces, wait, err
		}
	}
	if position < 0 {
		// 流していたセグメントの行が消えたら、録画を消したので、流すのをやめる。
		if end > 0 {
			return nil, false, ErrNoSegment
		}
		position = lastBefore(segments, last.startedAt)
	}
	pieces := trim(segments[position+1:])
	lastIndex := []ts.IndexEntry{}
	if position >= 0 {
		lastIndex = segments[position].index
	}
	if len(pieces) == 0 || len(lastIndex) == 0 || pieces[0].segment.continues {
		return pieces, false, nil
	}
	next := pieces[0]
	// 録画が終わっていれば、書いている途中のセグメントも、もう伸びない。
	growing := next.segment.open && inProgress
	if len(next.segment.index) == 0 {
		if growing {
			// 書き始めたばかりのセグメントには、まだインデックスがない。インデックスができるまで待たないと、重なりを切り詰められない。
			return []*piece{}, true, nil
		}

		// インデックスを作れなかったセグメントは、書き終えたら、重なりを切り詰めずに始まりから流す (設計書 7.2)。
		return pieces, false, nil
	}
	if from, ok := skipOverlap(segments[position], next); ok {
		next.from = from

		return pieces, false, nil
	}
	if growing {
		// 新しいセグメントに、まだ重なりより後の I フレームがない。インデックスが伸びるのを待つ。
		return []*piece{}, true, nil
	}

	// セグメント全体が、流し終えた区間と重なっている。
	return pieces[1:], false, nil
}

// skipOverlap は、終わりまで流した last と重なる区間を除いて next を流し始める、I フレームのバイトの位置を返す。重なっていなければ、
// 最初の I フレームの位置を返す。next の配信する範囲に、該当する I フレームがなければ false を返す。どちらにもインデックスがあるものとする。
func skipOverlap(last *segment, next *piece) (int64, bool) {
	overlapping := mayOverlap(last, next.segment)
	tail := last.index[len(last.index)-1].PTS
	for _, entry := range next.segment.index {
		if entry.Offset >= next.from && (next.to < 0 || entry.Offset < next.to) && (!overlapping || ts.PTSDiff(tail, entry.PTS) > 0) {
			return entry.Offset, true
		}
	}

	return 0, false
}

// lastBefore は、始まりの順に並べた segments のうち、at より前に始まった最後のセグメントの添え字を返す。なければ -1 を返す。
func lastBefore(segments []*segment, at time.Time) int {
	position := -1
	for i, seg := range segments {
		if seg.startedAt.Before(at) {
			position = i
		}
	}

	return position
}

// replacedByJoin は、流し終えたセグメント last が、セグメントをつないで置き換わったかもしれないかを返す (#2398)。
// position は、今の並び segments での last の添え字で、なければ -1。行が消えたか、同じ行が大きくなったか、
// 開いた時点では書いている途中だった (大きさが分からない) なら、置き換わったかもしれない。
func replacedByJoin(segments []*segment, position int, last *segment) bool {
	if position < 0 || last.open {
		return true
	}

	return last.size > 0 && last.size < segments[position].size
}

// continueJoined は、流し終えたセグメント last をつないだファイルがあれば、流し終えた位置 end の続きを、つないだファイルから流す
// 範囲を返す (#2398)。つないでいなければ、ok を false にする。
// つなぐジョブが DB の記録を書き換えてから、後片付けのジョブがファイルを置き換えるまでは、ファイルがまだ小さいので、
// 何も返さずに wait を true にし、置き換わるのを待つ。
func (s *streamer) continueJoined(ctx context.Context, tl timeline, last *segment, end int64) ([]*piece, bool, bool, error) {
	joined, shift, ok, err := joinedOf(ctx, tl, last.id)
	if err != nil || !ok {
		return nil, false, false, err
	}
	replaced, err := s.replacedOnDisk(ctx, joined)
	if err != nil {
		return nil, false, true, err
	}
	if !replaced {
		return []*piece{}, true, true, nil
	}
	// つないだファイルは、流し終えた位置の続きを、バイトをそのままつないだものなので、続き (continues) として流す。
	joined.continues = true
	from := end + shift
	if joined.size > 0 && from >= joined.size {
		return []*piece{}, false, true, nil
	}

	return []*piece{{segment: joined, from: from, to: -1}}, false, true, nil
}

// replacedOnDisk は、つないだファイル joined が、DB に記録した大きさまで置き換わったかを返す。開けなければ、まだ置き換わっていない。
func (s *streamer) replacedOnDisk(ctx context.Context, joined *segment) (bool, error) {
	file, err := s.open(ctx, joined)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to open the joined segment: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, fmt.Errorf("failed to inspect the joined segment: %w", err)
	}

	return joined.size <= 0 || info.Size() >= joined.size, nil
}

// waitForDatabase は、err が DB に届かないことによるものなら、pollInterval だけ待って nil を返す。そうでなければ err を返す。
func (s *streamer) waitForDatabase(ctx context.Context, err error) error {
	if ctx.Err() != nil || !database.IsUnavailable(err) {
		return err
	}

	return sleep(ctx, s.pollInterval)
}

// segmentClosedOrUnknown は、segmentClosed と同じく、セグメントを書き終えたかどうかを返す。
// DB に届かなければ、書き終えたか分からないので、まだ書いているものとして扱い、ファイルが伸びるのを待ちながら流し続ける (#1084)。
func segmentClosedOrUnknown(ctx context.Context, tl timeline, segmentID uuid.UUID) (bool, error) {
	closed, err := tl.segmentClosed(ctx, segmentID)
	if err != nil && ctx.Err() == nil && database.IsUnavailable(err) {
		return false, nil
	}

	return closed, err
}

// open は、セグメントのファイルを開く。ライブラリのファイルは、その opener で開く。
func (s *streamer) open(ctx context.Context, seg *segment) (File, error) {
	if seg.opener != nil {
		return seg.opener(ctx)
	}

	file, err := s.store.Open(seg.poolID, seg.path)
	// 流している間に録画を終えると、セグメントの名前が確定して変わる (#2449)。確定した後の名前で開き直す。
	if errors.Is(err, os.ErrNotExist) && kago.IsPart(seg.path) {
		return s.store.Open(seg.poolID, kago.TrimPart(seg.path))
	}

	return file, err
}

// servePiece は、セグメントの範囲を流し、流し終えた位置を返す。書いている途中のセグメントは、書き終えるまで、伸びるのを待ちながら流す。
func (s *streamer) servePiece(ctx context.Context, w io.Writer, tl timeline, p *piece, joined bool) (int64, error) {
	file, err := s.open(ctx, p.segment)
	if err != nil {
		return 0, fmt.Errorf("failed to open the segment: %w", err)
	}
	defer file.Close()
	if !p.segment.open {
		to, err := servedEnd(file, p)
		if err != nil {
			return 0, err
		}
		if err := writePrelude(w, file, p.from); err != nil {
			return 0, err
		}
		from, err := writeHead(w, file, p, joined, p.from, to)
		if err != nil {
			return 0, err
		}
		if _, err := file.Seek(from, io.SeekStart); err != nil {
			return 0, fmt.Errorf("failed to seek the segment: %w", err)
		}

		return max(to, from), CopyFlushing(w, io.LimitReader(file, max(to-from, 0)))
	}

	return s.serveGrowing(ctx, w, tl, p, joined, file)
}

// serveGrowing は、書いている途中のセグメントを、書き終えるまで、伸びるのを待ちながら流す。
func (s *streamer) serveGrowing(ctx context.Context, w io.Writer, tl timeline, p *piece, joined bool, file File) (int64, error) {
	// 録画は TS をまとめて書くので、インデックスが指す位置を、まだファイルに書いていないことがある。書くまで待つ。
	// 書き込みのエラーなどで、その位置まで書かないままセグメントを閉じたら、流すものがないので終える。
	offset := p.from
	if size, err := s.waitSize(ctx, tl, p, file, offset); err != nil || size < offset {
		return offset, err
	}
	if err := writePrelude(w, file, offset); err != nil {
		return 0, err
	}
	if joined && !p.segment.continues {
		// 頭の前から続く PES の残りを落とすには、頭の範囲が書かれるのを待つ。書き終えたら、そこまでで落とす。
		want := offset + headWindow
		if p.to >= 0 {
			want = min(want, p.to)
		}
		size, err := s.waitSize(ctx, tl, p, file, want)
		if err != nil {
			return 0, err
		}
		if offset, err = writeHead(w, file, p, joined, offset, min(size, want)); err != nil {
			return 0, err
		}
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return 0, fmt.Errorf("failed to seek the segment: %w", err)
	}
	for {
		closed, err := segmentClosedOrUnknown(ctx, tl, p.segment.id)
		if err != nil {
			return 0, err
		}
		// 書き終えたかを確認してから末尾まで読むので、確認した後に書かれた分も読み残さない。
		// 引き継ぎで切り詰める位置 (to) があれば、そこで止める。
		var src io.Reader = file
		if p.to >= 0 {
			src = io.LimitReader(file, p.to-offset)
		}
		if err := CopyFlushing(w, src); err != nil {
			return 0, err
		}
		if offset, err = file.Seek(0, io.SeekCurrent); err != nil {
			return 0, fmt.Errorf("failed to seek the segment: %w", err)
		}
		if closed || (p.to >= 0 && offset >= p.to) {
			return offset, nil
		}
		if err := sleep(ctx, s.pollInterval); err != nil {
			return 0, err
		}
	}
}

// servedEnd は、書き終えたセグメントの範囲 p を、どこまで流すかを返す。続きのないセグメントは、終わりで途中で切れた PES を流さない
// (completeTail)。mikan が区切っただけで、次のセグメントが続き (continues) のものは、次のセグメントが PES の残りを運ぶので切らない。
func servedEnd(file File, p *piece) (int64, error) {
	info, err := file.Stat()
	if err != nil {
		return 0, fmt.Errorf("failed to inspect the segment: %w", err)
	}
	to := info.Size()
	if p.segment.size > 0 && to > p.segment.size {
		// 書き終えたセグメントは伸びない。開いた後に、つないだ大きなファイルに置き換わったら、元のセグメントの範囲だけを流す (#2398)。
		to = p.segment.size
	}
	if p.to >= 0 {
		to = min(p.to, to)
	}
	if p.segment.continued {
		return to, nil
	}

	return completeTail(file, p.from, to)
}

// waitSize は、書いている途中のセグメントが want まで書かれるか、書き終えるまで待ち、そのときのファイルの大きさを返す。
func (s *streamer) waitSize(ctx context.Context, tl timeline, p *piece, file File, want int64) (int64, error) {
	for {
		// 閉じたかを確認してからファイルの大きさを見るので、確認した後に書かれた分も見落とさない。
		closed, err := segmentClosedOrUnknown(ctx, tl, p.segment.id)
		if err != nil {
			return 0, err
		}
		info, err := file.Stat()
		if err != nil {
			return 0, fmt.Errorf("failed to inspect the segment: %w", err)
		}
		if info.Size() >= want || closed {
			return info.Size(), nil
		}
		if err := sleep(ctx, s.pollInterval); err != nil {
			return 0, err
		}
	}
}

// writeHead は、セグメントの範囲 p を from から流すとき、前のセグメントにつなぐ (joined) なら、頭の前から続く PES の残りを落として書き
// (completeHead)、続きを流す位置を返す。前のセグメントの続き (continues) は、残りが前の PES の続きなので、落とさずに from を返す。
// 最初の範囲は、プレイヤーが前から続く残りを破棄するので、そのまま流す。
func writeHead(w io.Writer, file io.ReaderAt, p *piece, joined bool, from, end int64) (int64, error) {
	if !joined || p.segment.continues {
		return from, nil
	}
	head, consumed, err := completeHead(file, from, end)
	if err != nil {
		return 0, err
	}
	if _, err := w.Write(head); err != nil {
		return 0, err
	}

	return from + consumed, nil
}

// writePrelude は、セグメントを途中の offset から流すとき、その手前の PAT と PMT を先に書く。
func writePrelude(w io.Writer, file io.ReaderAt, offset int64) error {
	if offset == 0 {
		return nil
	}
	prelude, err := psiPrelude(file, offset)
	if err != nil {
		return err
	}
	if _, err := w.Write(prelude); err != nil {
		return err
	}

	return nil
}

// sleep は、d だけ待つ。ctx が終わったら、すぐに ctx のエラーを返す。
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// CopyFlushing は、src を読み終えるまで、読んだ分を w に書いて送り出す。w が HTTP の応答なら、書くたびに送り出す。
func CopyFlushing(w io.Writer, src io.Reader) error {
	flush := func() error { return nil }
	if rw, ok := w.(http.ResponseWriter); ok {
		controller := http.NewResponseController(rw)
		flush = func() error {
			if err := controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return err
			}

			return nil
		}
	}
	buf := make([]byte, CopyBufferSize)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			if ferr := flush(); ferr != nil {
				return ferr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

const (
	// CopyBufferSize は、上流から読んでクライアントに書く単位。TS のパケット 1024 個分。
	CopyBufferSize = 188 * 1024
)
