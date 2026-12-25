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
}

// AllMissing は、セグメントのファイルが 1 つも見つからないかどうか。
func (m *MissingRecording) AllMissing() bool {
	return m.MissingSegments == m.Segments
}

// FindMissing は、録画中でない録画のうち、セグメントのファイルが見つからないものを、録画を始めた日時の新しい順に返す。
// このインスタンスにマウントしていないプールのセグメントは、見つからないとはみなさない。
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
			current = &MissingRecording{RecordingID: row.RecordingID, Segments: 0, MissingSegments: 0}
		}
		current.Segments++
		missing, err := missingSegment(checker, row.PoolID, row.Path)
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

	return result, nil
}

// missingSegment は、セグメントのファイルが見つからないかを返す。マウントしていないプールのものは、見つからないとはみなさない。
func missingSegment(checker *kago.Checker, poolID, path string) (bool, error) {
	exists, err := checker.Exists(poolID, path)
	if errors.Is(err, kago.ErrPoolNotMounted) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return !exists, nil
}

// CleanUpResult は、CleanUpMissing の結果。
type CleanUpResult struct {
	// Deleted は、セグメントのファイルが 1 つも見つからず、DB から消したかどうか。
	Deleted bool
	// PrunedSegments は、一部のセグメントだけが見つからない録画で、記録を消したセグメントの数。
	PrunedSegments int
}

// CleanUpMissing は、録画のセグメントのファイルを確認し直し、見つからないものの記録を DB から消す。プールのファイルは触らない。
// セグメントが 1 つも見つからなければ録画を消し、一部だけなら、録画は残して、見つからないセグメントの記録だけを消す。
// 記録を消したセグメントの、データディレクトリの生成ファイル (インデックスや画像) は、記録を消した後に消す。
// 一部だけを消したら、残ったセグメントから画像を作り直すジョブを、inserter で投入する。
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
		segments, missingSegments, missing, err := l.missingFiles(files)
		if err != nil {
			return err
		}
		switch missingSegments {
		case 0:
			return nil
		case segments:
			if _, err := q.DeleteRecording(ctx, recordingID); err != nil {
				return fmt.Errorf("failed to delete the recording: %w", err)
			}
			result.Deleted = true
			removed = missing

			return l.record(ctx, tx, actor, "recording.deleted", &recording, map[string]any{"reason": "missing_files"})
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
			result.PrunedSegments = missingSegments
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

// missingFiles は、セグメントの数と、見つからないセグメントの数と、見つからないセグメントの記録の ID を返す。
func (l *Library) missingFiles(files []sqlc.RecordingFile) (int, int, []uuid.UUID, error) {
	checker := l.store.NewChecker()
	defer checker.Close()
	segments, missingSegments := 0, 0
	missing := []uuid.UUID{}
	for i := range files {
		if files[i].Kind != segmentKind {
			continue
		}
		segments++
		gone, err := missingSegment(checker, files[i].PoolID, files[i].Path)
		if err != nil {
			return 0, 0, nil, err
		}
		if !gone {
			continue
		}
		missingSegments++
		missing = append(missing, files[i].ID)
	}

	return segments, missingSegments, missing, nil
}
