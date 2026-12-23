package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"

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
)

// ErrNotOrphan は、消そうとしたファイルが、DB にあるか、録画やつなぐ処理で使っているか、書いたばかりであることを表す。
var ErrNotOrphan = errors.New("the file is in use or recently written")

// OrphanFile は、プールにあるのに DB に記録のないファイルか、持ち主の録画ファイルが DB にない生成ファイルのディレクトリ (設計書 5.6)。
type OrphanFile struct {
	PoolID string
	Entry  *kago.Entry
}

// FindOrphans は、このインスタンスにマウントしたプールと、データディレクトリを走査し、DB にないファイルを、プールとパスの順に返す。
// 録画中のファイル、つないでいる途中のファイルとつなぐ元のファイル、書いたばかりのファイルは返さない。
func (l *Library) FindOrphans(ctx context.Context, db sqlc.DBTX) ([]*OrphanFile, error) {
	used, err := l.usedFiles(ctx, db)
	if err != nil {
		return nil, err
	}
	checker := l.store.NewChecker()
	defer checker.Close()
	now := l.clock.Now()
	result := []*OrphanFile{}
	for _, poolID := range l.store.ScanPoolIDs() {
		entries, err := l.store.Scan(poolID)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if used.orphan(checker, poolID, entry, now) {
				result = append(result, &OrphanFile{PoolID: poolID, Entry: entry})
			}
		}
	}

	return result, nil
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
	// Skipped は、確認し直すと、DB にあるか、使っているか、書いたばかりか、もうなかったので、消さなかった数。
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
	for _, target := range targets {
		err := l.deleteOrphan(ctx, db, actor, used, checker, target)
		switch {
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

// deleteOrphan は、target を確認し直して消す。DB にあるか、使っているか、書いたばかりなら ErrNotOrphan を、なければ ErrNotFound を返す。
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
	if !used.orphan(checker, target.PoolID, entry, l.clock.Now()) {
		return ErrNotOrphan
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
		if err := l.store.RemoveEntry(target.PoolID, entry.Path, entry.SegmentDir); err != nil {
			return fmt.Errorf("failed to remove an orphan file: %w", err)
		}

		return nil
	})
}

// usedFiles は、DB にある録画ファイルと、つなぐ処理が使っているファイルのパスと ID。
// ID は、生成ファイルのディレクトリの持ち主を確認するのに使う。
type usedFiles struct {
	locations map[kago.Location]struct{}
	// folded は、パスを foldPath で揃えた場所から、DB の場所を検索する。走査した名前が DB と一致しないときに、同じファイルの候補を探すのに使う。
	folded map[kago.Location][]kago.Location
	ids    map[uuid.UUID]struct{}
}

func (u *usedFiles) add(id uuid.UUID, poolID, path string) {
	location := kago.Location{PoolID: poolID, Path: path}
	u.locations[location] = struct{}{}
	key := kago.Location{PoolID: poolID, Path: foldPath(path)}
	u.folded[key] = append(u.folded[key], location)
	if id != uuid.Nil() {
		u.ids[id] = struct{}{}
	}
}

// foldPath は、大文字と小文字と Unicode の正規化を揃えたパスを返す。同じファイルの候補を探すためのもので、同じファイルかは確認しない。
func foldPath(path string) string {
	return strings.ToLower(norm.NFC.String(path))
}

// uses は、location を使っているかを返す。DB のパスと名前が一致しなくても、大文字と小文字や正規化だけが違い、
// ファイルシステムが同じファイルとみなすなら、使っているとする (#1095)。区別しないファイルシステムや HFS+ では、
// 走査で見つかる名前が DB と違うことがある。確認できなければ、消さないよう、使っているとみなす。
func (u *usedFiles) uses(checker *kago.Checker, location kago.Location) bool {
	if _, ok := u.locations[location]; ok {
		return true
	}
	for _, recorded := range u.folded[kago.Location{PoolID: location.PoolID, Path: foldPath(location.Path)}] {
		same, err := checker.SameFile(location.PoolID, location.Path, recorded.Path)
		if err != nil || same {
			return true
		}
	}

	return false
}

// usedFiles は、DB にある録画ファイル (録画中のものも含む) と、終わっていないつなぐ処理が置き換えるファイルと消すファイル、
// DB にあるキャプチャの画像を返す。
func (l *Library) usedFiles(ctx context.Context, db sqlc.DBTX) (*usedFiles, error) {
	rows, err := sqlc.New(db).ListRecordingFileLocations(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	used := &usedFiles{locations: map[kago.Location]struct{}{}, folded: map[kago.Location][]kago.Location{}, ids: map[uuid.UUID]struct{}{}}
	for _, row := range rows {
		used.add(row.ID, row.PoolID, row.Path)
	}
	// タイムシフトのチャンクのインデックスは、録画のセグメントと同じく、データディレクトリの「ID/」に置く。チャンクの行があるうちは使っているとみなす。
	// チャンクのファイルはタイムシフトのディレクトリにあり、プールとして走査しないので、場所は足さない。
	chunks, err := sqlc.New(db).ListTimeshiftChunkIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift chunks: %w", err)
	}
	for _, chunk := range chunks {
		used.add(chunk.ID, "", "")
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
	// つないだ後は、DB の記録はつないだファイルに置き換わるが、つなぐ元のファイルは、置き換えるジョブが消すまで残る。
	// ジョブは、マウントが戻るまで何日もやり直すことがあるので、終わっていないジョブのファイルは使っているとみなす。
	jobs, err := db.Query(ctx, `SELECT args FROM river_job WHERE kind = $1 AND state NOT IN ('completed', 'cancelled', 'discarded')`,
		new(segjoin.FinalizeArgs).Kind())
	if err != nil {
		return nil, fmt.Errorf("failed to list the join jobs: %w", err)
	}
	defer jobs.Close()
	for jobs.Next() {
		var raw []byte
		if err := jobs.Scan(&raw); err != nil {
			return nil, fmt.Errorf("failed to read a join job: %w", err)
		}
		var args segjoin.FinalizeArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("failed to decode a join job: %w", err)
		}
		used.add(uuid.Nil(), args.PoolID, args.Path)
		for _, removed := range args.Removed {
			used.add(removed.ID, removed.PoolID, removed.Path)
		}
	}
	if err := jobs.Err(); err != nil {
		return nil, fmt.Errorf("failed to list the join jobs: %w", err)
	}

	return used, nil
}

// orphan は、プール poolID の entry が、DB にも、つなぐ処理にもなく、書くか名前を変えてから orphanGrace が過ぎたかを返す。
// 録画ファイルの名前を付け直すときは、ファイルを移してから記録を書き換えるので、移したばかりのファイルは DB にないことがある。
func (u *usedFiles) orphan(checker *kago.Checker, poolID string, entry *kago.Entry, now time.Time) bool {
	if now.Sub(entry.ChangedAt) < orphanGrace {
		return false
	}
	// ライブラリのファイルのインデックス (#1734) は、DB に行がないので、使っているとみなす。ファイルを書き換えたら、同じ場所に作り直す。
	if poolID == kago.DataPoolID && strings.HasPrefix(entry.Path, kago.LibraryIndexDir+"/") {
		return false
	}
	if entry.SegmentDir {
		owner, err := kago.SegmentDirOwner(poolID, entry.Path)
		if err != nil {
			// 持ち主の分からないディレクトリは、消さないよう、使っているとみなす。
			return false
		}
		_, ok := u.ids[owner]

		return !ok
	}
	owner := &kago.Location{PoolID: poolID, Path: entry.Path}
	candidates := []kago.Location{*owner}
	// つないでいる途中のファイルは、つないだ後のファイル (最初のセグメント) の名前に接尾辞を付けたもの。
	if trimmed, ok := strings.CutSuffix(owner.Path, joiningSuffix); ok {
		candidates = append(candidates, kago.Location{PoolID: owner.PoolID, Path: trimmed})
	}

	return !slices.ContainsFunc(candidates, func(location kago.Location) bool {
		return u.uses(checker, location)
	})
}
