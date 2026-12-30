package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/power"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/autocaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

const (
	// orphanGrace は、DB にないファイルとみなすまでに、最後に書くか名前を変えてから空ける時間。
	// 録画はファイルを作ってから DB に記録し、サムネイルは一時ファイルに書いてから名前を変えるので、書いたばかりのファイルは DB にないことがある。
	orphanGrace = time.Hour
	// orphanAuditTarget は、DB にないファイルを消したときの監査ログの対象の種類。
	orphanAuditTarget = "storage_file"
	// maxLoggedDirs は、読めずに飛ばしたディレクトリのうち、ログに場所を残す数の上限。
	maxLoggedDirs = 10
)

// errUnchecked は、DB にあるかを確認できないことを表す。消さずに、理由をログに残す。
var errUnchecked = errors.New("failed to check whether the file is recorded")

// ErrNotOrphan は、消そうとしたファイルが、DB にあるか、録画やつなぐ処理で使っているか、書いたばかりか、
// Kotatsu が作っていないファイルを含む生成ファイルのディレクトリであることを表す。
var ErrNotOrphan = errors.New("the file is in use, recently written, or not created by Kotatsu")

// OrphanFile は、プールにあるのに DB に記録のないファイルか、持ち主の録画ファイルが DB にない生成ファイルのディレクトリ (設計書 5.6)。
type OrphanFile struct {
	PoolID string
	Entry  *kago.Entry
}

// FindOrphans は、このインスタンスにマウントしたプールと、データディレクトリを走査し、DB にないファイルを、プールとパスの順に返す。
// 録画中のファイル、つないでいる途中のファイルとつなぐ元のファイル、書いたばかりのファイルと、DB にあるかを確認できないファイルは返さない。
// 読む権限のないディレクトリは、飛ばしてログに残す。
// Kotatsu が作っていないファイルを含む生成ファイルのディレクトリは、理由を画面に出せるように返すが、DeleteOrphans は消さない (#3285)。
func (l *Library) FindOrphans(ctx context.Context, db sqlc.DBTX) ([]*OrphanFile, error) {
	used, err := l.usedFiles(ctx, db)
	if err != nil {
		return nil, err
	}
	checker := l.store.NewChecker()
	defer checker.Close()
	now := l.clock.Now()
	result := []*OrphanFile{}
	unchecked := &uncheckedFiles{count: 0, err: nil}
	unreadable := &unreadableDirs{count: 0, examples: []string{}, err: nil}
	for _, poolID := range l.store.ScanPoolIDs() {
		scanned, err := l.store.ScanOwn(poolID)
		if err != nil {
			return nil, err
		}
		unreadable.add(poolID, scanned.Unreadable)
		for _, entry := range scanned.Entries {
			orphan, err := used.orphan(checker, poolID, entry, now)
			if err != nil {
				unchecked.add(err)
			}
			if orphan {
				result = append(result, &OrphanFile{PoolID: poolID, Entry: entry})
			}
		}
	}
	unchecked.log(ctx, l.logger)
	unreadable.log(ctx, l.logger)

	return result, nil
}

// unreadableDirs は、読む権限がなく、走査せずに飛ばしたディレクトリの数と、初めのいくつかの場所と理由。
type unreadableDirs struct {
	count    int
	examples []string
	err      error
}

func (u *unreadableDirs) add(poolID string, dirs []*kago.UnreadableDir) {
	u.count += len(dirs)
	for _, dir := range dirs {
		if len(u.examples) == maxLoggedDirs {
			return
		}
		u.examples = append(u.examples, poolID+":"+dir.Path)
		if u.err == nil {
			u.err = dir.Err
		}
	}
}

func (u *unreadableDirs) log(ctx context.Context, logger *slog.Logger) {
	if u.count > 0 {
		logger.WarnContext(ctx, "skipped directories that cannot be read; the files in them are not checked",
			slog.Int("directories", u.count), slog.Any("examples", u.examples), slog.Any("error", u.err))
	}
}

// uncheckedFiles は、DB にあるかを確認できず、出さなかったか消さなかったファイルの数と、最後の理由。
type uncheckedFiles struct {
	count int
	err   error
}

func (u *uncheckedFiles) add(err error) {
	u.count++
	u.err = err
}

func (u *uncheckedFiles) log(ctx context.Context, logger *slog.Logger) {
	if u.count > 0 {
		logger.WarnContext(ctx, "left out files that cannot be compared with the recorded files", slog.Int("files", u.count), slog.Any("error", u.err))
	}
}

// OrphanTarget は、消す、DB にないファイルか生成ファイルのディレクトリ。FindOrphans が返したものを渡す。
type OrphanTarget struct {
	PoolID     string
	Path       string
	SegmentDir bool
}

// DeleteOrphansResult は、DeleteOrphans の結果。
type DeleteOrphansResult struct {
	// Deleted は、消したファイルとディレクトリの数。
	Deleted int
	// Skipped は、確認し直すと、DB にあるか、使っているか、書いたばかりか、Kotatsu が作っていないファイルを含むか、もうなかったので、消さなかった数。
	Skipped int
}

// DeleteOrphans は、FindOrphans が返したファイルか生成ファイルのディレクトリを、確認し直して消し、1 つずつ監査ログに残す。
func (l *Library) DeleteOrphans(ctx context.Context, db Database, actor *audit.Actor, targets []*OrphanTarget) (*DeleteOrphansResult, error) {
	result := &DeleteOrphansResult{Deleted: 0, Skipped: 0}
	used, err := l.usedFiles(ctx, db)
	if err != nil {
		return nil, err
	}
	checker := l.store.NewChecker()
	defer checker.Close()
	unchecked := &uncheckedFiles{count: 0, err: nil}
	defer func() { unchecked.log(ctx, l.logger) }()
	for _, target := range targets {
		err := l.deleteOrphan(ctx, db, actor, used, checker, target)
		switch {
		case errors.Is(err, errUnchecked):
			unchecked.add(err)
			result.Skipped++
		case errors.Is(err, ErrNotOrphan), errors.Is(err, ErrNotFound):
			result.Skipped++
		case err != nil:
			return nil, err
		default:
			result.Deleted++
		}
	}

	return result, nil
}

// deleteOrphan は、target を確認し直して消す。DB にあるか、使っているか、書いたばかりか、Kotatsu が作っていないファイルを含むなら ErrNotOrphan を、
// DB にあるかを確認できなければ errUnchecked を、なければ ErrNotFound を返す。
func (l *Library) deleteOrphan(ctx context.Context, db Database, actor *audit.Actor, used *usedFiles, checker *kago.Checker, target *OrphanTarget) error {
	// 走査の対象でないもの (タイムシフトのバッファなど) は、DB にないのが正常なので、孤児として消さない。
	if !slices.Contains(l.store.ScanPoolIDs(), target.PoolID) {
		return fmt.Errorf("%w: pool %s is not scanned", ErrNotOrphan, target.PoolID)
	}
	entry, err := l.store.Inspect(target.PoolID, target.Path, target.SegmentDir)
	switch {
	case errors.Is(err, kago.ErrInvalidPath), errors.Is(err, kago.ErrPoolNotMounted):
		return fmt.Errorf("%w: %w", ErrNotOrphan, err)
	case errors.Is(err, fs.ErrNotExist):
		return ErrNotFound
	case err != nil:
		return err
	}
	// ほかのプールかデータディレクトリの中のファイルは、そのプールかデータディレクトリとして確認していないので、消さない。
	owns, err := l.store.Owns(target.PoolID, entry.Path)
	if err != nil {
		return fmt.Errorf("%w: %w", errUnchecked, err)
	}
	if !owns {
		return fmt.Errorf("%w: it belongs to another pool", ErrNotOrphan)
	}
	orphan, err := used.orphan(checker, target.PoolID, entry, l.clock.Now())
	if err != nil {
		return fmt.Errorf("%w: %w", errUnchecked, err)
	}
	if !orphan {
		return ErrNotOrphan
	}
	if len(entry.ForeignFiles) > 0 {
		return fmt.Errorf("%w: the segment directory contains files that Kotatsu did not create", ErrNotOrphan)
	}
	// 一覧に出すだけなら取り返しがつくが、消すと戻せないので、記録した場所をすべて確認できるときだけ消す。
	// 生成ファイルのディレクトリは、名前の ID だけで持ち主を見分けるので、記録した場所は確認しない。
	if !entry.SegmentDir {
		if err := used.files.Inspected(checker); err != nil {
			return fmt.Errorf("%w: %w", errUnchecked, err)
		}
	}

	// 監査ログを書けなければ消さず、消せなければ監査ログを残さない。
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		err := l.recorder.Record(ctx, tx, &audit.Event{
			Actor:      actor,
			Action:     "storage_file.deleted",
			TargetType: orphanAuditTarget,
			TargetID:   target.PoolID,
			Summary:    map[string]any{"path": entry.Path, "segment_dir": entry.SegmentDir, "size": entry.Size},
			SourceIP:   netip.Addr{},
			UserAgent:  "",
		})
		if err != nil {
			return err
		}
		err = l.store.RemoveEntry(target.PoolID, entry.Path, entry.SegmentDir)
		if errors.Is(err, kago.ErrInvalidPath) {
			// 確認した後に、Kotatsu が作っていないファイルが入った。
			return fmt.Errorf("%w: %w", ErrNotOrphan, err)
		}
		if err != nil {
			return fmt.Errorf("failed to remove an orphan file: %w", err)
		}

		return nil
	})
}

// usedFiles は、DB にある録画ファイルと、つなぐ処理が使っているファイルの場所と ID。
// ID は、生成ファイルのディレクトリの持ち主を確認するのに使う。
type usedFiles struct {
	files *kago.FileSet
	ids   map[uuid.UUID]struct{}
}

func (u *usedFiles) add(id uuid.UUID, poolID, path string) {
	// つないでいる途中のファイルは、つないだ後のファイル (最初のセグメント) の隣に置く。
	for _, used := range []string{path, segjoin.JoiningPath(path)} {
		u.files.Add(kago.Location{PoolID: poolID, Path: used})
	}
	if id != uuid.Nil() {
		u.ids[id] = struct{}{}
	}
}

// usedFiles は、DB にある録画ファイル (録画中のものも含む) と、終わっていないつなぐ処理が置き換えるファイルと消すファイル、
// DB にあるキャプチャの画像を返す。
func (l *Library) usedFiles(ctx context.Context, db sqlc.DBTX) (*usedFiles, error) {
	rows, err := sqlc.New(db).ListRecordingFileLocations(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	used := &usedFiles{files: kago.NewFileSet(), ids: map[uuid.UUID]struct{}{}}
	for _, row := range rows {
		used.add(row.ID, row.PoolID, row.Path)
	}
	// タイムシフトのチャンクのインデックスは、録画のセグメントと同じく、データディレクトリの「ID/」に置く。チャンクの行があるうちは使っているとみなす。
	// チャンクのファイルも足す。タイムシフトのディレクトリがプールの中にあり、このインスタンスにはマウントしていないと、プールのファイルとして見つかる。
	chunks, err := sqlc.New(db).ListTimeshiftChunkIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift chunks: %w", err)
	}
	for _, chunk := range chunks {
		used.ids[chunk.ID] = struct{}{}
		used.files.Add(kago.Location{PoolID: kago.TimeshiftPoolID, Path: chunk.Path})
	}
	// キャプチャの画像は、データディレクトリの「captures/ユーザーの ID/キャプチャの ID.png」に置く (設計書 7.5)。行があるうちは使っているとみなす。
	// 行のない画像 (記録する前に止まったものや、行を消した後に消せなかったもの) は、DB にないファイルとして出す。
	captures, err := sqlc.New(db).ListCaptureLocations(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the captures: %w", err)
	}
	for _, c := range captures {
		location := kago.CaptureLocation(c.UserID, c.ID)
		used.add(uuid.Nil(), location.PoolID, location.Path)
	}
	// 字幕の自動生成のモデルは、データディレクトリの既定の場所 (whisper/) に置く (#1682)。管理者が画面から置いたものも、手で置いたものも、
	// 使っているとみなす。設定でデータディレクトリの下に置いた whisper.cpp のコマンドとモデルも、同じく扱う。
	// ダウンロードの途中で止まった .part は、DB にないファイルとして出す。データディレクトリがマウントされていなければ、走査もしないので、パスは空でよい。
	dataDir, err := l.store.Path(kago.DataPoolID, ".")
	if err != nil && !errors.Is(err, kago.ErrPoolNotMounted) {
		return nil, err
	}
	for _, path := range autocaption.DataFiles(l.captions, dataDir) {
		used.add(uuid.Nil(), kago.DataPoolID, path)
	}
	// macOS でスリープから起こす予約を置いた時刻のファイル。消すと、置いた予約を取り消せなくなる (設計書 11.7)。
	used.add(uuid.Nil(), kago.DataPoolID, power.WakeFileName)
	pending, err := segjoin.PendingFiles(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, file := range pending {
		used.add(file.ID, file.PoolID, file.Path)
	}

	return used, nil
}

// orphan は、プール poolID の entry が、DB にも、つなぐ処理にもなく、書くか名前を変えてから orphanGrace が過ぎたかを返す。
// 録画ファイルの名前を付け直すときは、ファイルを移してから記録を書き換えるので、移したばかりのファイルは DB にないことがある。
// DB にあるかを確認できなければ、消さないよう、false とエラーを返す。
func (u *usedFiles) orphan(checker *kago.Checker, poolID string, entry *kago.Entry, now time.Time) (bool, error) {
	if now.Sub(entry.ChangedAt) < orphanGrace {
		return false, nil
	}
	// ライブラリのファイルのインデックス (#1734) は、DB に行がないので、使っているとみなす。ファイルを書き換えたら、同じ場所に作り直す。
	if poolID == kago.DataPoolID && strings.HasPrefix(entry.Path, kago.LibraryIndexDir+"/") {
		return false, nil
	}
	if entry.SegmentDir {
		owner, err := kago.SegmentDirOwner(poolID, entry.Path)
		if err != nil {
			// 持ち主の分からないディレクトリは、消さないよう、使っているとみなす。
			return false, err
		}
		_, ok := u.ids[owner]

		return !ok, nil
	}
	if generated, err := u.generated(checker, entry.Path); generated || err != nil {
		return false, err
	}
	used, err := u.files.Contains(checker, kago.Location{PoolID: poolID, Path: entry.Path})

	return !used && err == nil, err
}

// generated は、データディレクトリがプールの中に見えていて、そのプールのファイルとして見つけた rel が、使っている生成ファイルかを返す。
// 重なりは ScanOwn が除くので、ここに来るのは、データディレクトリのマウントが外れているときか、実体が別に見えるときである。
// DB にある ID のディレクトリの中は、使っているとみなす。ライブラリのファイルのインデックスは DB に行がないので、
// データディレクトリを確認できなければ、エラーを返す。
func (u *usedFiles) generated(checker *kago.Checker, rel string) (bool, error) {
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		if part == kago.LibraryIndexDir {
			if err := checker.Available(kago.DataPoolID); err != nil {
				return false, err
			}
		}
		if owner, err := uuid.Parse(part); err == nil {
			if _, ok := u.ids[owner]; ok {
				return true, nil
			}
		}
	}

	return false, nil
}
