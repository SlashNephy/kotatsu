package animerecord

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	// MaxReportedIntervals は、1 回の報告で受け付ける区間の数の上限。
	MaxReportedIntervals = 100
	// maxIntervalLength は、1 つの区間の長さの上限。それより長い区間は、壊れた報告として破棄する。
	maxIntervalLength = 24 * time.Hour
	// maxFutureSkew は、区間の終わりが、今より先にあってよい長さ。端末の時計のずれを見込む。これより先の分は数えない。
	maxFutureSkew = 5 * time.Minute
	// maxEpisodesPerRange は、話数の範囲 (#1～#2 など) から記録するエピソードの数の上限。誤った範囲で記録を作りすぎないため。
	// しょぼいカレンダーで見つけた最大は 53 話 (短いアニメの一挙放送) なので、その約 2 倍にする (設計書 3.8、#3392)。
	maxEpisodesPerRange = 100
	// maxStoredSpans は、番組ごとに持つ、見た区間の数の上限。細かくばらけた区間をたくさん送られても、行が大きくなりすぎないようにする。
	maxStoredSpans = 1000
	// spanUnitMs は、区間の端をそろえる単位 (ミリ秒)。これより短い区間は数えない。
	spanUnitMs = 1000
)

var (
	// ErrInvalidReport は、プレイヤーの報告が正しくないことを表す。
	ErrInvalidReport = errors.New("invalid playback report")
	// errNoInserter は、記録のジョブを入れる River のクライアントがないことを表す。
	errNoInserter = errors.New("no job inserter for anime records")
)

// Interval は、プレイヤーが実際に再生した、放送の時刻の区間 [From, To)。
type Interval struct {
	From time.Time
	To   time.Time
}

// span は、DB に置く区間。UNIX ミリ秒の [始まり, 終わり)。
type span [2]int64

// mergeSpans は、区間を重ねずにまとめ、始まりの順に並べる。重なる区間と、接する区間は 1 つにする。
// 同じ報告を何度受け取っても、順番が入れ替わっても、同じ結果になる。複数のタブで同じ番組を見ても、重なった分は 1 回だけ数える。
func mergeSpans(spans []span) []span {
	sorted := slices.Clone(spans)
	slices.SortFunc(sorted, func(a, b span) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	merged := []span{}
	for _, s := range sorted {
		if s[1] <= s[0] {
			continue
		}
		if last := len(merged) - 1; last >= 0 && s[0] <= merged[last][1] {
			merged[last][1] = max(merged[last][1], s[1])

			continue
		}
		merged = append(merged, s)
	}

	return merged
}

// normalizeSpans は、区間の始まりを秒に切り上げ、終わりを秒に切り捨てる。1 秒に満たなくなった区間は破棄する。
// 1 秒より細かい区間で、DB に置く区間の数を増やさせないためである。
func normalizeSpans(spans []span) []span {
	normalized := []span{}
	for _, s := range spans {
		from := (s[0] + spanUnitMs - 1) / spanUnitMs * spanUnitMs
		to := s[1] / spanUnitMs * spanUnitMs
		if to-from >= spanUnitMs {
			normalized = append(normalized, span{from, to})
		}
	}

	return normalized
}

// capSpans は、重ならずに並んだ区間 spans の数を limit までにする。多ければ、間の最も短い隣どうしを 1 つにまとめていく。
// まとめると間も見たことになるが、上限を超えるのは、細かくばらけた区間をわざと送られたときだけなので、行の大きさを抑えるほうを採る。
func capSpans(spans []span, limit int) []span {
	capped := slices.Clone(spans)
	for len(capped) > limit && len(capped) > 1 {
		nearest := 0
		for i := 1; i < len(capped)-1; i++ {
			if capped[i+1][0]-capped[i][1] < capped[nearest+1][0]-capped[nearest][1] {
				nearest = i
			}
		}
		capped[nearest][1] = capped[nearest+1][1]
		capped = slices.Delete(capped, nearest+1, nearest+2)
	}

	return capped
}

// clipSpans は、区間を [start, end) に切り詰める。外にある区間は破棄する。
func clipSpans(spans []span, start, end int64) []span {
	clipped := []span{}
	for _, s := range spans {
		from, to := max(s[0], start), min(s[1], end)
		if from < to {
			clipped = append(clipped, span{from, to})
		}
	}

	return clipped
}

// totalMillis は、重ならない区間の長さの合計 (ミリ秒) を返す。
func totalMillis(spans []span) int64 {
	var total int64
	for _, s := range spans {
		total += s[1] - s[0]
	}

	return total
}

// reachedThreshold は、長さ length の番組で、played ミリ秒を見たら、percent % に届いたかどうかを返す。
func reachedThreshold(played int64, length time.Duration, percent int) bool {
	if length <= 0 {
		return false
	}

	return played*100 >= length.Milliseconds()*int64(percent)
}

// Target は、プレイヤーが見ているもの。ライブ視聴ならサービスを、録画の再生なら録画を持つ。
type Target struct {
	ServiceID   *int64
	RecordingID *uuid.UUID
	// Library は、ライブラリのファイル (設計書 5.8) の放送 (#2930)。画面はファイルを指し、リゾルバがファイルの中から読んだ放送の情報にする。
	Library *anime.LibraryBroadcast
}

// program は、見た区間を足す番組。
type program struct {
	serviceID int64
	startAt   time.Time
	endAt     time.Time
	name      string
	episodes  []*anime.LinkedEpisode
}

// Inserter は、ジョブをトランザクションの中で投入する。*jobs.Client が満たす。
type Inserter interface {
	InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

// Report は、ユーザー userID のプレイヤーが、target を実際に再生した区間 intervals を、番組ごとに足す。
// 番組の長さのうち、ユーザーが決めた割合 (既定は 20%) を見たら、番組に結びついたエピソードを、連携した記録先ごとに 1 回だけ記録するジョブを入れる。
// 区間は重ねずにまとめるので、同じ報告を送り直しても、複数のタブで見ても、多く数えない。
// 連携を無効にしているか、どの記録先とも連携していなければ、何もせずに false を返す。
func (s *Service) Report(ctx context.Context, db Database, inserter Inserter, userID uuid.UUID, target *Target, intervals []*Interval) (bool, error) {
	spans, err := s.validSpans(intervals)
	if err != nil {
		return false, err
	}
	system, err := settings.Load(ctx, db)
	if err != nil {
		return false, err
	}
	connections, err := s.Connections(ctx, db, userID)
	if err != nil {
		return false, err
	}
	if !system.AnimeLinkingEnabled || len(connections) == 0 {
		return false, nil
	}
	if len(spans) == 0 {
		return true, nil
	}
	userSettings, err := LoadSettings(ctx, db, userID)
	if err != nil {
		return false, err
	}
	var programs []*program
	if target.Library != nil {
		// 照合したかと結びついたエピソードは 1 回だけ読む。2 回読むと、間に照合し終えたとき、どちらにも区間を足さずに落とす。
		var pending bool
		if programs, pending, err = s.libraryPrograms(ctx, db, inserter, userID, target.Library, spans, userSettings.ThresholdPercent); err != nil || pending {
			return err == nil, err
		}
	} else if programs, err = s.programs(ctx, db, target, spans); err != nil {
		return false, err
	}
	for _, p := range programs {
		if err := s.add(ctx, db, inserter, userID, p, spans, connections, userSettings.ThresholdPercent); err != nil {
			return false, err
		}
	}

	return true, nil
}

// validSpans は、報告された区間を確認し、DB に置く形にする。
func (s *Service) validSpans(intervals []*Interval) ([]span, error) {
	return validSpansAt(intervals, s.clock.Now())
}

// validSpansAt は、今が now のときに報告された区間を確認し、DB に置く形にする。
func validSpansAt(intervals []*Interval, now time.Time) ([]span, error) {
	if len(intervals) > MaxReportedIntervals {
		return nil, fmt.Errorf("%w: too many intervals", ErrInvalidReport)
	}
	// 端末の時計が進んでいると、ライブ視聴の区間が先の時刻になる。拒否すると端末が送り直し続けるので、今より先の分は切り捨てる。
	limit := now.Add(maxFutureSkew).UnixMilli()
	spans := make([]span, 0, len(intervals))
	for _, interval := range intervals {
		if !interval.From.Before(interval.To) || interval.To.Sub(interval.From) > maxIntervalLength {
			return nil, fmt.Errorf("%w: an interval is out of range", ErrInvalidReport)
		}
		spans = append(spans, span{interval.From.UnixMilli(), min(interval.To.UnixMilli(), limit)})
	}

	return mergeSpans(normalizeSpans(spans)), nil
}

// programs は、見た区間 spans に重なる、エピソードに結びついた番組を返す。
// ライブ視聴は、サービスの番組のうち区間に重なるものを、録画の再生は、録画した番組を返す。ライブラリのファイルは libraryPrograms が扱う。
func (s *Service) programs(ctx context.Context, db sqlc.DBTX, target *Target, spans []span) ([]*program, error) {
	q := sqlc.New(db)
	candidates := []*program{}
	switch {
	case target.ServiceID != nil:
		rows, err := q.ListLiveProgramsInRange(ctx, sqlc.ListLiveProgramsInRangeParams{
			ServiceID: *target.ServiceID, Since: time.UnixMilli(spans[0][0]), Until: time.UnixMilli(spans[len(spans)-1][1]),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to list the programs: %w", err)
		}
		for _, row := range rows {
			episodes, err := anime.ProgramEpisodes(ctx, db, row.ServiceID, row.StartAt)
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, &program{serviceID: row.ServiceID, startAt: row.StartAt, endAt: row.EndAt, name: row.Name, episodes: episodes})
		}
	case target.RecordingID != nil:
		row, err := q.GetRecordingProgram(ctx, *target.RecordingID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: recording not found", ErrInvalidReport)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to get the recording: %w", err)
		}
		episodes, err := anime.RecordingEpisodes(ctx, db, row.ID)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, &program{serviceID: row.ServiceID, startAt: row.StartAt, endAt: row.EndAt, name: row.Name, episodes: episodes})
	default:
		return nil, fmt.Errorf("%w: no target", ErrInvalidReport)
	}

	return linkedPrograms(candidates), nil
}

// linkedPrograms は、candidates のうち、作品 (TID) の決まったエピソードに結びついた番組を返す。
func linkedPrograms(candidates []*program) []*program {
	programs := []*program{}
	for _, candidate := range candidates {
		if slices.ContainsFunc(candidate.episodes, func(episode *anime.LinkedEpisode) bool { return episode.TID != nil }) {
			programs = append(programs, candidate)
		}
	}

	return programs
}

// libraryPrograms は、ライブラリのファイルの放送 b を照合していれば、エピソードに結びついた番組として返す (#2930)。
// 同じ放送の番組を照合しているだけなら、その結びつきを使い、ファイルの放送の結びつきにコピーするジョブを入れる。
// まだ照合していなければ、照合するジョブを入れ、見た区間 spans だけを足して、pending を true にする。照合し終えるまでに見た区間も、
// 照合し終えた後の報告で、割合に届いたかを判定するのに数える。
func (s *Service) libraryPrograms(
	ctx context.Context, db Database, inserter Inserter, userID uuid.UUID, b *anime.LibraryBroadcast, spans []span, percent int,
) ([]*program, bool, error) {
	episodes, match, err := anime.LibraryEpisodes(ctx, db, b.ServiceID, b.StartAt)
	if err != nil {
		return nil, false, err
	}
	if match == anime.LibraryMatched {
		return linkedPrograms([]*program{{serviceID: b.ServiceID, startAt: b.StartAt, endAt: b.EndAt, name: b.Name, episodes: episodes}}), false, nil
	}
	if inserter == nil {
		return nil, false, errNoInserter
	}
	pending := match == anime.LibraryUnmatched

	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if pending {
			if _, err := addPlayed(ctx, tx, userID, b.ServiceID, b.StartAt, b.EndAt, spans, percent, s.clock.Now()); err != nil {
				return err
			}
		}

		return anime.EnqueueLibraryMatchTx(ctx, tx, inserter, b)
	})
	if err != nil || pending {
		return nil, pending, err
	}

	return linkedPrograms([]*program{{serviceID: b.ServiceID, startAt: b.StartAt, endAt: b.EndAt, name: b.Name, episodes: episodes}}), false, nil
}

// add は、番組 p に、見た区間 spans を足す。割合に届いたら、記録先ごとに記録を作り、記録するジョブを入れる。
func (s *Service) add(
	ctx context.Context, db Database, inserter Inserter, userID uuid.UUID, p *program, spans []span, connections []*Connection, percent int,
) error {
	if len(clipSpans(spans, p.startAt.UnixMilli(), p.endAt.UnixMilli())) == 0 {
		return nil
	}

	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		reached, err := addPlayed(ctx, tx, userID, p.serviceID, p.startAt, p.endAt, spans, percent, s.clock.Now())
		if err != nil || !reached {
			return err
		}

		_, err = s.insertRecords(ctx, tx, inserter, userID, p, connections)

		return err
	})
}

// addPlayed は、ユーザー userID の番組 (serviceID, startAt) の見た区間に、番組の放送時間 [startAt, endAt) に切り詰めた spans を足し、
// 番組の長さの percent % に届いたかどうかを返す。同じ番組への報告が重ならないよう、トランザクション tx の中で行をロックする。
func addPlayed(
	ctx context.Context, tx pgx.Tx, userID uuid.UUID, serviceID int64, startAt, endAt time.Time, spans []span, percent int, now time.Time,
) (bool, error) {
	clipped := clipSpans(spans, startAt.UnixMilli(), endAt.UnixMilli())
	if len(clipped) == 0 {
		return false, nil
	}
	q := sqlc.New(tx)
	raw, err := q.LockAnimeWatchProgress(ctx, sqlc.LockAnimeWatchProgressParams{UserID: userID, ServiceID: serviceID, StartAt: startAt, Now: now})
	if err != nil {
		return false, fmt.Errorf("failed to lock the watch progress: %w", err)
	}
	var played []span
	if err := json.Unmarshal(raw, &played); err != nil {
		return false, fmt.Errorf("failed to decode the watch progress: %w", err)
	}
	played = capSpans(mergeSpans(append(played, clipped...)), maxStoredSpans)
	encoded, err := json.Marshal(played)
	if err != nil {
		return false, fmt.Errorf("failed to encode the watch progress: %w", err)
	}
	total := totalMillis(played)
	if err := q.UpdateAnimeWatchProgress(ctx, sqlc.UpdateAnimeWatchProgressParams{
		Played: encoded, PlayedMs: total, Now: now, UserID: userID, ServiceID: serviceID, StartAt: startAt,
	}); err != nil {
		return false, fmt.Errorf("failed to save the watch progress: %w", err)
	}

	return reachedThreshold(total, endAt.Sub(startAt), percent), nil
}

// PlayedSpans は、プレイヤーが報告した、確認してまとめた見た区間。ドラマの見たエピソード (#1652、設計書 3.9) を、アニメの記録と同じ判定で
// 決めるのに使う。
type PlayedSpans struct {
	spans []span
}

// NewPlayedSpans は、今が now のときにプレイヤーが報告した区間 intervals を、Report と同じく確認してまとめる。
// 正しくなければ ErrInvalidReport を返す。
func NewPlayedSpans(intervals []*Interval, now time.Time) (*PlayedSpans, error) {
	spans, err := validSpansAt(intervals, now)
	if err != nil {
		return nil, err
	}

	return &PlayedSpans{spans: spans}, nil
}

// Empty は、数える区間がないかどうかを返す。
func (p *PlayedSpans) Empty() bool {
	return len(p.spans) == 0
}

// Range は、区間の最初の始まりと、最後の終わりを返す。区間がなければ、ゼロの時刻を返す。
func (p *PlayedSpans) Range() (time.Time, time.Time) {
	if len(p.spans) == 0 {
		return time.Time{}, time.Time{}
	}

	return time.UnixMilli(p.spans[0][0]), time.UnixMilli(p.spans[len(p.spans)-1][1])
}

// AddPlayed は、ユーザー userID の番組 (serviceID, startAt) の見た区間に、番組の放送時間 [startAt, endAt) の中の spans を足し、
// 番組の長さの percent % に届いたかどうかを返す。見た区間は、アニメの記録と同じ行 (anime_watch_progress) に持つので、
// アニメとドラマの両方から同じ区間を足しても、多く数えない。tx の中で呼ぶ。
func AddPlayed(
	ctx context.Context, tx pgx.Tx, userID uuid.UUID, serviceID int64, startAt, endAt time.Time, spans *PlayedSpans, percent int, now time.Time,
) (bool, error) {
	return addPlayed(ctx, tx, userID, serviceID, startAt, endAt, spans.spans, percent, now)
}

// insertRecords は、番組 p のエピソードを、連携した記録先ごとに記録する行を作り、新しく作った記録先のジョブを入れる。
// 同じユーザー、番組、エピソード、記録先の組は 1 回だけ記録するので、見直しても、割合に届いた後の報告でも、行もジョブも増えない。
// 行を 1 つでも作れば true を返す。
func (s *Service) insertRecords(
	ctx context.Context, tx pgx.Tx, inserter Inserter, userID uuid.UUID, p *program, connections []*Connection,
) (bool, error) {
	batches, err := s.insertRecordBatches(ctx, tx, inserter, userID, p, connections, &recordInsertOptions{ScheduledAt: time.Time{}, RetryFailed: false})
	if err != nil {
		return false, err
	}

	return len(batches) > 0, nil
}

// recordInsertOptions は、記録の行とジョブの作り方。
type recordInsertOptions struct {
	// ScheduledAt は、ジョブを始める日時。ゼロなら、すぐに始める。
	ScheduledAt time.Time
	// RetryFailed は、記録できなかった (failed の) 行を、もう一度送る行 (pending) に戻すかどうか。手で記録し直すときに使う。
	RetryFailed bool
}

// recordBatch は、1 つの記録先に作った記録の行と、入れたジョブ。
type recordBatch struct {
	args RecordArgs
	// ids は、この呼び出しで作ったか、送り直す行に戻した記録の ID。
	ids []uuid.UUID
	// duplicate は、同じ番組と記録先のジョブが既にあり、新しいジョブを入れなかったかどうか。そのジョブが、作った行も送る。
	duplicate bool
	// jobID は、入れたジョブの ID。分からなければ 0。
	jobID int64
}

// insertRecordBatches は、insertRecords と同じく行を作ってジョブを入れ、記録先ごとに、作った行とジョブを返す。
func (s *Service) insertRecordBatches(
	ctx context.Context, tx pgx.Tx, inserter Inserter, userID uuid.UUID, p *program, connections []*Connection, opts *recordInsertOptions,
) ([]*recordBatch, error) {
	batches := []*recordBatch{}
	for _, connection := range connections {
		ids, err := s.insertRecordRows(ctx, tx, userID, p, connection.Destination, opts.RetryFailed)
		if err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			batches = append(batches, &recordBatch{
				args: RecordArgs{UserID: userID, ServiceID: p.serviceID, StartAt: p.startAt, Destination: connection.Destination},
				ids:  ids, duplicate: false, jobID: 0,
			})
		}
	}
	if len(batches) == 0 {
		return batches, nil
	}
	// ジョブを入れられないまま記録の行だけを残すと、送られないまま、次の報告でも作り直されない。行ごと取り消す。
	if inserter == nil {
		return nil, errNoInserter
	}
	jobs := make([]river.InsertManyParams, 0, len(batches))
	for _, batch := range batches {
		insertOpts := batch.args.InsertOpts()
		insertOpts.ScheduledAt = opts.ScheduledAt
		jobs = append(jobs, river.InsertManyParams{Args: batch.args, InsertOpts: &insertOpts})
	}
	results, err := inserter.InsertManyTx(ctx, tx, jobs)
	if err != nil {
		return nil, fmt.Errorf("failed to enqueue the anime record: %w", err)
	}
	for i, result := range results {
		if i >= len(batches) || result == nil {
			continue
		}
		batches[i].duplicate = result.UniqueSkippedAsDuplicate
		if !result.UniqueSkippedAsDuplicate && result.Job != nil {
			batches[i].jobID = result.Job.ID
		}
	}

	return batches, nil
}

// insertRecordRows は、番組 p のエピソードを、記録先 destination に記録する行を作り、作った行の ID を返す。
// retryFailed なら、記録できなかった行を、もう一度送る行に戻し、その ID も返す。
func (s *Service) insertRecordRows(
	ctx context.Context, tx pgx.Tx, userID uuid.UUID, p *program, destination string, retryFailed bool,
) ([]uuid.UUID, error) {
	q := sqlc.New(tx)
	now := s.clock.Now()
	ids := []uuid.UUID{}
	for _, episode := range p.episodes {
		if episode.TID == nil {
			continue
		}
		for _, number := range episodeNumbers(episode.Episode) {
			rowID := id.New()
			n, err := q.InsertAnimeRecord(ctx, sqlc.InsertAnimeRecordParams{
				ID: rowID, UserID: userID, ServiceID: p.serviceID, StartAt: p.startAt, Destination: destination,
				SyobocalTid: *episode.TID, EpisodeNumber: number, Subtitle: episode.Subtitle, IsFirst: episode.First, IsLast: episode.Last,
				ProgramName: p.name, Now: now,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to insert the anime record: %w", err)
			}
			if n > 0 {
				ids = append(ids, rowID)

				continue
			}
			if !retryFailed {
				continue
			}
			retried, err := q.RetryFailedAnimeRecord(ctx, sqlc.RetryFailedAnimeRecordParams{
				Now: now, UserID: userID, ServiceID: p.serviceID, StartAt: p.startAt, Destination: destination,
				SyobocalTid: *episode.TID, EpisodeNumber: number,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to retry the anime record: %w", err)
			}
			ids = append(ids, retried...)
		}
	}

	return ids, nil
}

// episodeNumbers は、結びついたエピソードの話数を、1 話ずつに分けて返す。話数のない放送は、話数のない 1 つにする。
// 2 話連続の放送 (#1～#2) は、すべてのエピソードを記録する。
func episodeNumbers(episode *anime.Episode) []*float64 {
	if episode.CountStart == nil {
		return []*float64{nil}
	}
	end := *episode.CountStart
	if episode.CountEnd != nil && *episode.CountEnd > end {
		end = *episode.CountEnd
	}
	numbers := []*float64{}
	for n := *episode.CountStart; n <= end && len(numbers) < maxEpisodesPerRange; n++ {
		numbers = append(numbers, new(n))
	}

	return numbers
}
