package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// undoTimeout は、付け直しに失敗した後、記録をファイルに合わせるのを待つ時間の上限。
const undoTimeout = 10 * time.Second

// planBatch は、付け直しの計画で、1 回の問い合わせでファイルを読む録画の数。
const planBatch = 500

// ErrBusy は、セグメントをつないでいる途中なので、ファイルを移せないことを表す。
var ErrBusy = errors.New("the recording files are being joined")

// RenameFile は、付け直すセグメントのファイルか、変換した MP4。
type RenameFile struct {
	FileID uuid.UUID `json:"fileId"`
	PoolID string    `json:"poolId"`
	From   string    `json:"from"`
	// To は、付け直した後のプール内の相対パス。Dir、Name、Sequence を合わせたもの。
	To string `json:"to"`
	// Dir と Name は、移す先のディレクトリと、連番を付ける前のファイル名。Sequence は、付ける連番 (1 なら連番なし)。
	// 移す先がふさがっていれば、Sequence の次から試す。
	Dir      string `json:"dir"`
	Name     string `json:"name"`
	Sequence int    `json:"sequence"`
	// Preset は、変換した MP4 (#1253) のときの画質。セグメントでは空。
	// 変換した MP4 は、最初のセグメントの名前から作った名前で探すので、最初のセグメント (Segment) を移した先に合わせて移す (#1720)。
	// 連番は付けず、移す先がふさがっていれば移さない。
	Preset  string    `json:"preset"`
	Segment uuid.UUID `json:"segment"`
}

// RenamePlan は、録画ファイルの名前の付け直し。名前が変わるセグメントと、それに合わせて移す変換した MP4 だけを持つ。
type RenamePlan struct {
	RecordingID uuid.UUID
	Files       []*RenameFile
}

// PlanRenames は、録画 ids (nil なら、録画中でないすべての録画。空なら、どの録画も選ばない) のセグメントのファイルを、今の録画設定のファイル名のテンプレートで
// 付け直したときの名前を求め、名前が変わる録画だけを返す (設計書 4.7)。録画設定は、録画のときと同じく、全体の既定値に、
// ルール予約ならルールの上書き、さらに予約自体の上書きを重ねて求める。予約が消えていれば、全体の既定値を使う。
// 分かれた録画では、2 つ目以降のセグメントに " (2)" のような連番を付ける。location は、ファイル名に使う表示のタイムゾーン。
func (l *Library) PlanRenames(ctx context.Context, db sqlc.DBTX, ids []uuid.UUID, location *time.Location) ([]*RenamePlan, error) {
	q := sqlc.New(db)
	system, err := settings.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListRecordingsForRename(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recordings: %w", err)
	}
	ruleSettings, err := firstRuleSettings(ctx, q, rows)
	if err != nil {
		return nil, err
	}
	checker := l.store.NewChecker()
	defer checker.Close()
	plans := []*RenamePlan{}
	for chunk := range slices.Chunk(rows, planBatch) {
		files, err := filesByRecording(ctx, q, chunk)
		if err != nil {
			return nil, err
		}
		for i := range chunk {
			plan, err := l.plan(files[chunk[i].ID], checker, &chunk[i], system.Recording, ruleSettings, location)
			if err != nil {
				return nil, err
			}
			if len(plan.Files) > 0 {
				plans = append(plans, plan)
			}
		}
	}

	return plans, nil
}

// filesByRecording は、録画 rows のファイルを 1 回の問い合わせで読み、録画ごとに、始まりの順に並べて返す。
func filesByRecording(ctx context.Context, q *sqlc.Queries, rows []sqlc.ListRecordingsForRenameRow) (map[uuid.UUID][]sqlc.RecordingFile, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
	}
	files, err := q.ListRecordingFilesByRecordings(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	result := make(map[uuid.UUID][]sqlc.RecordingFile, len(rows))
	for i := range files {
		result[files[i].RecordingID] = append(result[files[i].RecordingID], files[i])
	}

	return result, nil
}

func firstRuleSettings(ctx context.Context, q *sqlc.Queries, rows []sqlc.ListRecordingsForRenameRow) (map[uuid.UUID][]byte, error) {
	ruleReservations := []uuid.UUID{}
	for i := range rows {
		// 予約が消えていれば、外部結合の ReservationKind は空になる。
		if rows[i].ReservationKind == domain.ReservationKindRule {
			ruleReservations = append(ruleReservations, *rows[i].ReservationID)
		}
	}
	result := map[uuid.UUID][]byte{}
	if len(ruleReservations) == 0 {
		return result, nil
	}
	settingsRows, err := q.ListFirstRuleSettings(ctx, ruleReservations)
	if err != nil {
		return nil, fmt.Errorf("failed to list rule settings: %w", err)
	}
	for _, row := range settingsRows {
		result[row.ReservationID] = row.Settings
	}

	return result, nil
}

// plan は、録画 row のファイル files (始まりの順) の付け直しを求める。
func (l *Library) plan(
	files []sqlc.RecordingFile, checker *kago.Checker, row *sqlc.ListRecordingsForRenameRow, defaults *domain.RecordingSettings,
	ruleSettings map[uuid.UUID][]byte, location *time.Location,
) (*RenamePlan, error) {
	resolved := defaults
	if row.ReservationID != nil {
		for _, raw := range [][]byte{ruleSettings[*row.ReservationID], row.ReservationSettings} {
			if raw == nil {
				continue
			}
			overrides, err := domain.DecodeOverrides(raw)
			if err != nil {
				return nil, err
			}
			resolved = resolved.Resolve(overrides)
		}
	}
	tmpl, err := reserve.ParseFileNameTemplate(resolved.FileNameTemplate)
	if err != nil {
		return nil, err
	}
	eventID := int64(0)
	if row.EventID != nil {
		eventID = *row.EventID
	}
	data := &reserve.FileNameData{
		StartAt: row.StartAt.In(location), EndAt: row.EndAt.In(location), ServiceName: row.ServiceName,
		ChannelType: row.ChannelType, Channel: row.Channel, Name: row.Name, EventID: eventID,
	}
	plan := &RenamePlan{RecordingID: row.ID, Files: []*RenameFile{}}
	// taken は、この録画のほかのセグメントが移る先。同じ録画のセグメントはまとめて移すので、ふさがっているとみなす。
	taken := map[string]bool{}
	n := 0
	for i := range files {
		// プールにあった TS をインポートしたファイルは、Kotatsu が名前を付けたものではないので、付け直さない (#1734)。
		// 名前が確定していないファイル (#2449) も、確定させる処理が名前を決めるので、付け直さない。
		if files[i].Kind != segmentKind || files[i].External || kago.IsPart(files[i].Path) {
			continue
		}
		n++
		// インポートした録画の .ts のような拡張子は、そのまま残す。
		ext := filepath.Ext(files[i].Path)
		if ext == "" || len(ext) > 16 {
			ext = ".m2ts"
		}
		rendered, err := reserve.RenderFileName(tmpl, data, ext)
		if err != nil {
			return nil, err
		}
		dir, name := path.Split(rendered)
		dir = strings.TrimSuffix(dir, "/")
		to, moves := destination(checker, taken, files[i].PoolID, files[i].Path, dir, name, n)
		taken[to] = true
		if moves {
			plan.Files = append(plan.Files, &RenameFile{
				FileID: files[i].ID, PoolID: files[i].PoolID, From: files[i].Path, To: to,
				Dir: dir, Name: name, Sequence: n, Preset: "", Segment: uuid.Nil(),
			})
		}
	}
	plan.Files = append(plan.Files, transcodedRenames(files, plan.Files)...)

	return plan, nil
}

// transcodedRenames は、最初のセグメントを移すとき、その名前から作った名前の変換した MP4 を、移した先の名前に合わせて移す計画を返す (#1720)。
// 変換した MP4 の記録は最初のセグメントの名前で探すので (transcode.ChaptersWorker)、移さないと、CM のチャプターを書けなくなる。
// インポートした MP4 のような、ほかの名前のファイルは移さない。
func transcodedRenames(files []sqlc.RecordingFile, segments []*RenameFile) []*RenameFile {
	first := slices.IndexFunc(files, func(f sqlc.RecordingFile) bool { return f.Kind == segmentKind })
	if first < 0 {
		return []*RenameFile{}
	}
	i := slices.IndexFunc(segments, func(f *RenameFile) bool { return f.FileID == files[first].ID })
	if i < 0 {
		return []*RenameFile{}
	}
	moved := segments[i]
	renames := []*RenameFile{}
	for _, preset := range domain.TranscodePresets() {
		from := domain.TranscodedPath(moved.From, preset)
		j := slices.IndexFunc(files, func(f sqlc.RecordingFile) bool {
			return f.Kind == otherKind && f.PoolID == moved.PoolID && f.Path == from
		})
		if j < 0 {
			continue
		}
		to := domain.TranscodedPath(moved.To, preset)
		dir, name := path.Split(to)
		renames = append(renames, &RenameFile{
			FileID: files[j].ID, PoolID: moved.PoolID, From: from, To: to,
			Dir: strings.TrimSuffix(dir, "/"), Name: name, Sequence: 1, Preset: preset, Segment: moved.FileID,
		})
	}

	return renames
}

// destination は、セグメントのファイル from を dir/name の start 番目の連番から付け直したときに移る先と、名前が変わるかを返す。
// kago.Store.BeginRename と同じく、ふさがっている名前を飛ばして次の連番を試す。ほかの録画が名前をふさいでいて連番が付いた
// ファイルは、付け直しても名前が変わらないので、計画に出さない。taken の名前も、ふさがっているとみなす。
// プールを確認できなければ、start 番目の連番に移るとみなす。
func destination(checker *kago.Checker, taken map[string]bool, poolID, from, dir, name string, start int) (string, bool) {
	for n := start; ; n++ {
		to := path.Join(dir, kago.SequencedName(name, n))
		if to == from {
			return to, false
		}
		if taken[to] {
			continue
		}
		exists, err := checker.Exists(poolID, to)
		if err != nil {
			return path.Join(dir, kago.SequencedName(name, start)), true
		}
		// ほかの録画が書いている途中の名前は、kago.Store.BeginRename と同じく、ふさがっているとみなす (#2449)。
		if !exists {
			exists, err = checker.Exists(poolID, to+kago.PartSuffix)
			if err != nil {
				return path.Join(dir, kago.SequencedName(name, start)), true
			}
		}
		if !exists {
			return to, true
		}
		// 大文字と小文字や正規化だけを変えるときは、移す先が自分自身として見つかる。ふさがっているとはみなさない。
		if same, err := checker.SameFile(poolID, from, to); err == nil && same {
			return to, true
		}
	}
}

// recordUnrestoredPath は、元に戻せなかったセグメントのファイル file の記録を、移した先のパスに合わせる。
func (l *Library) recordUnrestoredPath(ctx context.Context, db Database, file *movedFile) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	if err := sqlc.New(db).SetRecordingFilePath(ctx, sqlc.SetRecordingFilePathParams{Path: file.move.To(), ID: file.fileID}); err != nil {
		l.logger.ErrorContext(ctx, "failed to record the path of a recording file that could not be restored",
			slog.String("path", file.move.To()), slog.Any("error", err))
	}
}

// checkNotJoining は、録画 recordingID のセグメントを、つないでいる途中でないことを確認する。途中なら ErrBusy を返す (#1721)。
// つなぐジョブと同じ録画ごとのロックを、トランザクションの終わりまで取る。つないで DB の記録を 1 本にしてから、
// つないだファイルに置き換えるまでも、つないだ元のファイルを消すのを待っているので、途中とみなす。
// 最初のセグメントの名前が変わらず、2 つ目以降だけを移すときも、置き換えのジョブが消すはずの元のファイルを動かさないようにする。
func checkNotJoining(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID) error {
	locked, err := sqlc.New(tx).TryLockRecordingJoinXact(ctx, recordingID.String())
	if err != nil {
		return fmt.Errorf("failed to lock the recording: %w", err)
	}
	if !locked {
		return ErrBusy
	}
	pending, err := segjoin.FinalizePending(ctx, tx, recordingID)
	if err != nil {
		return err
	}
	if pending {
		return ErrBusy
	}

	return nil
}

// move は、計画のファイル file の移動を始める。セグメントは連番を付けて移し、移した先を movedTo に残す。
// 変換した MP4 は、最初のセグメントを実際に移した先 (movedTo) から作った名前に移す。最初のセグメントを移していないときと、
// 移す先がふさがっているときは、移さずに false を返す。連番を付けると、最初のセグメントの名前から作った名前と合わなくなる (#1720)。
func (l *Library) move(ctx context.Context, file *RenameFile, movedTo map[uuid.UUID]string) (*kago.Move, bool, error) {
	if file.Preset == "" {
		move, err := l.store.BeginRename(file.PoolID, file.From, file.Dir, file.Name, file.Sequence)
		if err != nil {
			return nil, false, err
		}
		movedTo[file.FileID] = move.To()

		return move, true, nil
	}
	segment, ok := movedTo[file.Segment]
	if !ok {
		return nil, false, nil
	}
	to := domain.TranscodedPath(segment, file.Preset)
	if to == file.From {
		return nil, false, nil
	}
	if taken, err := l.taken(file.PoolID, file.From, to); err != nil || taken {
		l.logger.WarnContext(ctx, "kept the transcoded file; its new name is taken",
			slog.String("from", file.From), slog.String("to", to), slog.Any("error", err))

		return nil, false, nil
	}

	move, err := l.store.BeginMove(file.PoolID, file.From, to)
	if err != nil {
		return nil, false, err
	}

	return move, true, nil
}

// taken は、プール poolID の to を、from とは別のファイルがふさいでいるかを返す。
// 大文字と小文字や正規化だけを変えるときは、to が from 自身として見つかるが、ふさがっているとはみなさない (#1095)。
func (l *Library) taken(poolID, from, to string) (bool, error) {
	exists, err := l.store.Exists(poolID, to)
	if err != nil || !exists {
		return exists, err
	}
	checker := l.store.NewChecker()
	defer checker.Close()
	same, err := checker.SameFile(poolID, from, to)
	if err != nil {
		return true, err
	}

	return !same, nil
}

// Rename は、計画 plan のとおりに、録画のセグメントのファイルを移し、記録のパスを書き換える。
// 生成ファイルは、セグメントのファイルの ID で置くので移さない。
// 移す先に同じ名前があれば連番を付ける。録画中と、セグメントをつないでいる途中の録画は移さない。監査ログに残す。
// 記録を書き換えられなければ、移したファイルを元に戻す。同じプールの中だけで移す。
// 途中でプロセスが落ちても、記録のパスにファイルがあるように、元の名前は記録を書き換えてから消す (kago.Move)。
// RenamedHook は、名前を付け直した記録を書いたトランザクションの中で、付け直したことを受け取る。
// セグメントの名前で探されるもの (TvtPlay のチャプターのファイル、#1737) を、付け直した名前で作り直させるのに使う。
type RenamedHook interface {
	OnRenamed(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID) error
}

// notifyRenamed は、録画 recordingID の名前を付け直したことを、hooks に並べた順に渡す。moved が false (移したファイルがない) なら渡さない。
func notifyRenamed(ctx context.Context, tx pgx.Tx, recordingID uuid.UUID, moved bool, hooks []RenamedHook) error {
	if !moved {
		return nil
	}
	for _, hook := range hooks {
		if err := hook.OnRenamed(ctx, tx, recordingID); err != nil {
			return err
		}
	}

	return nil
}

func (l *Library) Rename(ctx context.Context, db Database, actor *audit.Actor, plan *RenamePlan, hooks ...RenamedHook) error {
	moved := []*movedFile{}
	err := database.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		recording, err := lock(ctx, q, plan.RecordingID)
		if err != nil {
			return err
		}
		if recording.State == stateRecording {
			return ErrRecording
		}
		if err := checkNotJoining(ctx, tx, plan.RecordingID); err != nil {
			return err
		}
		for _, file := range plan.Files {
			if joining, _ := l.store.Exists(file.PoolID, segjoin.JoiningPath(file.From)); joining {
				return ErrBusy
			}
		}
		renamed := []map[string]string{}
		// movedTo は、移したセグメントの、実際に移した先。変換した MP4 は、これに合わせて移す。
		movedTo := map[uuid.UUID]string{}
		for _, file := range plan.Files {
			move, ok, err := l.move(ctx, file, movedTo)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			to := move.To()
			moved = append(moved, &movedFile{fileID: file.FileID, poolID: file.PoolID, from: file.From, move: move})
			if err := q.SetRecordingFilePath(ctx, sqlc.SetRecordingFilePathParams{Path: to, ID: file.FileID}); err != nil {
				return fmt.Errorf("failed to update the recording file path: %w", err)
			}
			renamed = append(renamed, map[string]string{"from": file.From, "to": to})
		}

		if err := notifyRenamed(ctx, tx, plan.RecordingID, len(moved) > 0, hooks); err != nil {
			return err
		}

		return l.record(ctx, tx, actor, "recording.renamed", &recording, map[string]any{"files": renamed})
	})

	if err := l.resolveRename(ctx, db, moved, err); err != nil {
		return err
	}
	// 記録を書き換えたので、残しておいた元の名前を消す。消せなくても、同じファイルの別の名前が残るだけなので、付け直しは成功とする。
	for _, file := range moved {
		if err := file.move.Finish(); err != nil {
			l.logger.ErrorContext(ctx, "failed to remove the old name of a renamed recording file",
				slog.String("from", file.from), slog.String("to", file.move.To()), slog.Any("error", err))
		}
	}

	return nil
}

// movedFile は、移した録画ファイル。
type movedFile struct {
	fileID uuid.UUID
	poolID string
	from   string
	move   *kago.Move
}

// resolveRename は、名前を付け直したトランザクションが返したエラー cause (database.BeginFunc のもの) を受け取り、
// 確定していなければ、移したファイル moved を元の名前に戻す。返すのは、確定していれば nil、していなければその原因。
//
// コミットを送った後に接続が切れたときは、記録が書き換わっていることがある。確認せずに戻すと、記録と食い違って、
// ファイルが見つからなくなる (#2968)。確認もできなければ、戻さずに残す。
func (l *Library) resolveRename(ctx context.Context, db Database, moved []*movedFile, cause error) error {
	if cause == nil || len(moved) == 0 {
		return cause
	}
	err := database.ResolveCommit(ctx, database.ResolveCommitTimeout, cause, func(ctx context.Context) (bool, error) {
		return segjoin.PathCommitted(ctx, db, moved[0].fileID, moved[0].move.To())
	})
	switch _, unknown := errors.AsType[*database.CommitUnknownError](err); {
	case err == nil:
		l.logger.WarnContext(ctx, "the recording files were renamed although the commit returned an error", slog.Any("error", cause))

		return nil
	case unknown:
		l.logger.ErrorContext(ctx, "failed to check whether the recording files were renamed; keeping the new names", slog.Any("error", cause))

		return err
	}
	// 記録を書き換えられなかったので、移したファイルを元に戻す。
	// 元の名前は、今の整え方で使えない文字を含むことがあるので (#917)、整え直さずに戻す。
	checker := l.store.NewChecker()
	defer checker.Close()
	for _, file := range slices.Backward(moved) {
		undoErr := file.move.Undo()
		if undoErr == nil {
			continue
		}
		l.logger.ErrorContext(ctx, "failed to undo a renamed recording file",
			slog.String("from", file.move.To()), slog.String("to", file.from), slog.Any("error", undoErr))
		// 元の名前にも同じファイルが残っていれば、記録のパスは合っている。
		if same, err := checker.SameFile(file.poolID, file.from, file.move.To()); err == nil && same {
			continue
		}
		// 戻せなければ、ファイルは移した先にあるので、記録をそこに合わせる。
		// 合わせないと、記録が元のパスを指したまま、ファイルが見つからなくなる。
		// 要求が取り消されて失敗したときも合わせるよう、取り消しを引き継がない ctx で書く。
		l.recordUnrestoredPath(ctx, db, file)
	}

	return err
}
