package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
)

// MissingRecording は、セグメントのファイルが見つからない録画 (設計書 5.6)。
type MissingRecording struct {
	RecordingID uuid.UUID
	// Segments は、録画のセグメントの数。MissingSegments は、そのうち見つからないものの数。
	Segments        int
	MissingSegments int
	// DeletesRecording は、片付けると録画ごと消すかどうか。セグメントが 1 つも見つからず、ほかに動画も残っていないときに true になる。
	DeletesRecording bool
}

// FindMissing は、録画中でない録画のうち、セグメントのファイルが見つからないものを、録画を始めた日時の新しい順に返す。
// 中を確認できないプールのセグメントは、見つからないとはみなさない (missingSegment)。そのプールは UnavailablePools が返す。
func (l *Library) FindMissing(ctx context.Context, db sqlc.DBTX) ([]*MissingRecording, error) {
	rows, err := sqlc.New(db).ListFinishedRecordingSegments(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording segments: %w", err)
	}
	checker := l.store.NewChecker()
	defer checker.Close()
	result := []*MissingRecording{}
	var current *MissingRecording
	for _, row := range rows {
		if current == nil || current.RecordingID != row.RecordingID {
			if current != nil && current.MissingSegments > 0 {
				result = append(result, current)
			}
			current = &MissingRecording{RecordingID: row.RecordingID, Segments: 0, MissingSegments: 0, DeletesRecording: false}
		}
		current.Segments++
		missing, err := missingSegment(checker, row.PoolID, row.Path)
		if errors.Is(err, errPoolUnavailable) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if missing {
			current.MissingSegments++
		}
	}
	if current != nil && current.MissingSegments > 0 {
		result = append(result, current)
	}
	if err := markDeletes(ctx, sqlc.New(db), checker, result); err != nil {
		return nil, err
	}

	return result, nil
}

// markDeletes は、missing のうち、片付けると録画ごと消すものの DeletesRecording を true にする。CleanUpMissing と同じく videoRemains で判断する。
func markDeletes(ctx context.Context, q *sqlc.Queries, checker *kago.Checker, missing []*MissingRecording) error {
	ids := []uuid.UUID{}
	for _, m := range missing {
		if m.MissingSegments == m.Segments {
			ids = append(ids, m.RecordingID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := q.ListRecordingFilesByRecordings(ctx, ids)
	if err != nil {
		return fmt.Errorf("failed to list the files of the missing recordings: %w", err)
	}
	files := map[uuid.UUID][]sqlc.RecordingFile{}
	for i := range rows {
		files[rows[i].RecordingID] = append(files[rows[i].RecordingID], rows[i])
	}
	for _, m := range missing {
		if m.MissingSegments != m.Segments {
			continue
		}
		remains, err := videoRemains(checker, files[m.RecordingID])
		if err != nil {
			return err
		}
		m.DeletesRecording = !remains
	}

	return nil
}

// videoRemains は、録画ファイル files のうち、その他のファイルに動画 (変換した MP4 など) が残っているかを返す (#3301)。
// 字幕やチャプターのファイルだけでは録画を見られないので、数えない。
// 中を確認できないプールの動画は、見つからないとは言い切れないので、残っているとみなす (missingSegment)。
func videoRemains(checker *kago.Checker, files []sqlc.RecordingFile) (bool, error) {
	for i := range files {
		if files[i].Kind != otherKind {
			continue
		}
		if _, ok := domain.VideoContentType(files[i].Path); !ok {
			continue
		}
		missing, err := missingSegment(checker, files[i].PoolID, files[i].Path)
		if errors.Is(err, errPoolUnavailable) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if !missing {
			return true, nil
		}
	}

	return false, nil
}

// UnavailablePools は、録画中でない録画のセグメントを記録したプールのうち、ディレクトリが空か開けないので中を確認できないものを、ID の順に返す (#3225)。
// ディスクが外れているかもしれないので、管理者に伝える。このインスタンスの設定にないプールは、外れているのではないので返さない。
func (l *Library) UnavailablePools(ctx context.Context, db sqlc.DBTX) ([]string, error) {
	poolIDs, err := sqlc.New(db).ListFinishedRecordingPools(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the pools of the recordings: %w", err)
	}
	checker := l.store.NewChecker()
	defer checker.Close()
	unavailable := []string{}
	for _, poolID := range poolIDs {
		err := checker.Available(poolID)
		if err == nil || errors.Is(err, kago.ErrPoolNotMounted) {
			continue
		}
		l.logger.WarnContext(ctx, "cannot look for missing recording files in the storage pool; the pool may not be mounted",
			domain.InvariantUnavailablePoolKept.Attr(), slog.String("pool_id", poolID), slog.Any("error", err))
		unavailable = append(unavailable, poolID)
	}

	return unavailable, nil
}

// errPoolUnavailable は、プールの中を確認できず、ファイルが見つからないとは言い切れないことを表す。
var errPoolUnavailable = errors.New("the storage pool cannot be checked")

// missingSegment は、セグメントのファイルが見つからないかを返す。プールの中を確認できなければ errPoolUnavailable を返す。
// 設定にないプールのほか、ディスクが外れて空のマウントポイントだけが残ったプールでも、録画を消さないためである (#3225)。
func missingSegment(checker *kago.Checker, poolID, path string) (bool, error) {
	if err := checker.Available(poolID); err != nil {
		return false, fmt.Errorf("%w: %w", errPoolUnavailable, err)
	}
	exists, err := checker.Exists(poolID, path)
	if err != nil {
		return false, err
	}

	return !exists, nil
}

// CleanUpResult は、CleanUpMissing の結果。
type CleanUpResult struct {
	// Deleted は、セグメントのファイルが 1 つも見つからず、ほかに動画も残っていないので、DB から消したかどうか。
	Deleted bool
	// PrunedSegments は、残した録画で、記録を消したセグメントの数。
	PrunedSegments int
}

// CleanUpMissing は、録画のセグメントのファイルを確認し直し、見つからないものの記録を DB から消す。プールのファイルは触らない。
// セグメントが 1 つも見つからなければ録画を消し、一部だけなら、録画は残して、見つからないセグメントの記録だけを消す。
// セグメントが 1 つも見つからなくても、変換した MP4 などの動画が残っていれば、録画を残す (videoRemains)。
// 中を確認できないプールのセグメントは、見つからないとはみなさず、記録を残す。
// 記録を消したセグメントの、データディレクトリの生成ファイル (インデックスや画像) は、記録を消した後に消す。
// 一部だけを消したら、残ったセグメントから画像を作り直すジョブを、inserter で投入する。
// 録画ごと消すときは、プールにある TS からインポートした記録も消し、ファイルが戻ったらインポートし直せるようにする (#3302)。
// 録画中と保護した録画は消さない。監査ログに残す。
func (l *Library) CleanUpMissing(ctx context.Context, db Database, inserter thumbnail.Inserter, actor *audit.Actor, recordingID uuid.UUID) (*CleanUpResult, error) {
	result := &CleanUpResult{Deleted: false, PrunedSegments: 0}
	removed := []uuid.UUID{}
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		recording, err := lock(ctx, q, recordingID)
		if err != nil {
			return err
		}
		switch {
		case recording.Protected:
			return ErrProtected
		case recording.State == stateRecording:
			return ErrRecording
		}
		files, err := q.ListRecordingFiles(ctx, recordingID)
		if err != nil {
			return fmt.Errorf("failed to list the recording files: %w", err)
		}
		checked, err := l.checkSegments(files)
		if err != nil {
			return err
		}
		if checked.unavailable != nil {
			l.logger.WarnContext(ctx, "kept the records of the recording files in a storage pool that cannot be checked; the pool may not be mounted",
				domain.InvariantUnavailablePoolKept.Attr(), slog.String("recording_id", recordingID.String()), slog.Any("error", checked.unavailable))
		}
		missing := checked.missing
		switch len(missing) {
		case 0:
			return nil
		case checked.segments:
			removed = missing

			return l.cleanUpAllMissing(ctx, tx, actor, &recording, files, missing, result)
		default:
			if err := q.DeleteRecordingFiles(ctx, sqlc.DeleteRecordingFilesParams{RecordingID: recordingID, Ids: missing}); err != nil {
				return fmt.Errorf("failed to delete the missing recording files: %w", err)
			}
			// 画像は最初のセグメントに置き、録画の全体から選ぶので、残ったセグメントから作り直す。
			images := []river.InsertManyParams{{
				Args: thumbnail.GenerateArgs{RecordingID: recordingID, Live: false, ThumbnailOnly: false, At: nil}, InsertOpts: nil,
			}}
			if _, err := inserter.InsertManyTx(ctx, tx, images); err != nil {
				return fmt.Errorf("failed to enqueue the thumbnail job: %w", err)
			}
			if err := recordLostSegments(ctx, q, &recording, files, missing, l.clock.Now()); err != nil {
				return err
			}
			result.PrunedSegments = len(missing)
			removed = missing

			return l.record(ctx, tx, actor, "recording.missing_segments_removed", &recording, map[string]any{"segments": result.PrunedSegments})
		}
	})
	if err != nil {
		return nil, err
	}
	for _, fileID := range removed {
		if err := l.store.RemoveSegmentDir(fileID); err != nil {
			l.logger.WarnContext(ctx, "failed to remove the generated files of a missing segment", slog.String("file_id", fileID.String()), slog.Any("error", err))
		}
	}

	return result, nil
}

// cleanUpAllMissing は、セグメントが 1 つも見つからない録画 recording を片付け、結果を result に書く。
// ほかに動画が残っていなければ、録画ごと消す。残っていれば、録画は残して、見つからないセグメント missing の記録だけを消す。
// 残った動画には録画の全体が入っているので、途切れた区間と状態は変えない。画像は、作り直す元のセグメントがないので作り直さない。
func (l *Library) cleanUpAllMissing(ctx context.Context, tx pgx.Tx, actor *audit.Actor, recording *sqlc.Recording, files []sqlc.RecordingFile, missing []uuid.UUID, result *CleanUpResult) error {
	checker := l.store.NewChecker()
	defer checker.Close()
	remains, err := videoRemains(checker, files)
	if err != nil {
		return err
	}
	q := sqlc.New(tx)
	if !remains {
		if _, err := q.DeleteRecording(ctx, recording.ID); err != nil {
			return fmt.Errorf("failed to delete the recording: %w", err)
		}
		// 利用者が消したのではなく、ファイルがなくなったので消した。ファイルが戻ったらインポートし直せるよう、インポートの記録も消す (#3302)。
		if _, err := q.DeleteFileImportSources(ctx, recording.ID); err != nil {
			return fmt.Errorf("failed to delete the import source of the recording: %w", err)
		}
		result.Deleted = true

		return l.record(ctx, tx, actor, "recording.deleted", recording, map[string]any{"reason": "missing_files"})
	}
	if err := q.DeleteRecordingFiles(ctx, sqlc.DeleteRecordingFilesParams{RecordingID: recording.ID, Ids: missing}); err != nil {
		return fmt.Errorf("failed to delete the missing recording files: %w", err)
	}
	result.PrunedSegments = len(missing)
	l.logger.InfoContext(ctx, "keeping the recording without segments because another video file remains",
		domain.InvariantRemainingVideoKept.Attr(), slog.String("recording_id", recording.ID.String()))

	return l.record(ctx, tx, actor, "recording.missing_segments_removed", recording, map[string]any{"segments": result.PrunedSegments})
}

// gap は、録画の途切れた区間 (recordings.gaps)。
type gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// recordLostSegments は、記録を消したセグメント lost の時間を、録画の途切れた区間に足し、状態を決め直す (設計書 5.5)。
// 再生の位置は、途切れた区間の長さを差し引いて求めるので、足さないと、その後の CM の区間、字幕、実況の位置がずれる。
func recordLostSegments(ctx context.Context, q *sqlc.Queries, recording *sqlc.Recording, files []sqlc.RecordingFile, lost []uuid.UUID, now time.Time) error {
	gaps := []gap{}
	if err := json.Unmarshal(recording.Gaps, &gaps); err != nil {
		return fmt.Errorf("failed to decode the gaps: %w", err)
	}
	added := lostGaps(files, lost)
	if len(added) == 0 {
		return nil
	}
	encoded, err := json.Marshal(mergeGaps(append(gaps, added...)))
	if err != nil {
		return fmt.Errorf("failed to encode the gaps: %w", err)
	}
	state := domain.RejudgeRecordingState(recording.State, new(true), recording.JudgedDrops)
	if err := q.SetRecordingGapsAndState(ctx, sqlc.SetRecordingGapsAndStateParams{Gaps: encoded, State: state, Now: now, ID: recording.ID}); err != nil {
		return fmt.Errorf("failed to record the gaps: %w", err)
	}

	return nil
}

// lostGaps は、セグメント lost の時間のうち、残るセグメントで録れていない区間を返す。引き継ぎで重なった分は、残るセグメントで再生できる。
func lostGaps(files []sqlc.RecordingFile, lost []uuid.UUID) []gap {
	gaps, kept := []gap{}, []gap{}
	for i := range files {
		file := &files[i]
		if file.Kind != segmentKind || file.EndedAt == nil {
			continue
		}
		span := gap{From: file.StartedAt, To: *file.EndedAt}
		if slices.Contains(lost, file.ID) {
			gaps = append(gaps, span)
		} else {
			kept = append(kept, span)
		}
	}
	for _, span := range kept {
		rest := make([]gap, 0, 2*len(gaps))
		for _, g := range gaps {
			rest = append(rest, gap{From: g.From, To: earlier(g.To, span.From)}, gap{From: later(g.From, span.To), To: g.To})
		}
		gaps = slices.DeleteFunc(rest, func(g gap) bool { return !g.From.Before(g.To) })
	}

	return gaps
}

// mergeGaps は、途切れた区間を始まりの順に並べ、つながる区間と重なる区間を 1 つにする。
func mergeGaps(gaps []gap) []gap {
	slices.SortFunc(gaps, func(a, b gap) int { return a.From.Compare(b.From) })
	merged := []gap{}
	for _, g := range gaps {
		if last := len(merged) - 1; last >= 0 && !g.From.After(merged[last].To) {
			merged[last].To = later(merged[last].To, g.To)

			continue
		}
		merged = append(merged, g)
	}

	return merged
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

// checkedSegments は、録画のセグメントのファイルを確認した結果。
type checkedSegments struct {
	// segments は、セグメントの数。
	segments int
	// missing は、見つからないセグメントの記録の ID。
	missing []uuid.UUID
	// unavailable は、設定にあるのに中を確認できないプールにセグメントがあるときの、その理由。
	unavailable error
}

// checkSegments は、録画ファイル files のうち、セグメントのファイルを確認する。
func (l *Library) checkSegments(files []sqlc.RecordingFile) (*checkedSegments, error) {
	checker := l.store.NewChecker()
	defer checker.Close()
	result := &checkedSegments{segments: 0, missing: []uuid.UUID{}, unavailable: nil}
	for i := range files {
		if files[i].Kind != segmentKind {
			continue
		}
		result.segments++
		gone, err := missingSegment(checker, files[i].PoolID, files[i].Path)
		if errors.Is(err, errPoolUnavailable) {
			if !errors.Is(err, kago.ErrPoolNotMounted) {
				result.unavailable = err
			}

			continue
		}
		if err != nil {
			return nil, err
		}
		if gone {
			result.missing = append(result.missing, files[i].ID)
		}
	}

	return result, nil
}
