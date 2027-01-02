package kago

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"uuid"
)

// lostAndFound は、ext4 などがファイルシステムの直下に作るディレクトリ。プールの内容ではないので確認しない。
const lostAndFound = "lost+found"

// Entry は、プールを走査して見つけたファイルか、生成ファイルのディレクトリ。
type Entry struct {
	// Path は、プール内の相対パス (/ 区切り)。
	Path string
	// SegmentDir は、データディレクトリの、セグメントのファイルの ID の生成ファイルのディレクトリかどうか。そうなら、Size と ModifiedAt は中のファイルから求める。
	SegmentDir bool
	// Size は、ファイルの大きさ (バイト)。生成ファイルのディレクトリでは、中のファイルの合計。
	Size int64
	// ModifiedAt は、ファイルを最後に書いた日時。生成ファイルのディレクトリでは、中のファイルのうち最も新しいもの。
	ModifiedAt time.Time
	// ChangedAt は、書いたか、名前を変えたかで、ファイルを最後に変えた日時。生成ファイルのディレクトリでは、中のものも含めて最も新しいもの。
	// 名前を変えても更新日時は変わらないので、移したばかりのファイルを見分けるのに使う。
	ChangedAt time.Time
	// ForeignFiles は、生成ファイルのディレクトリの中にある、Kotatsu が作る名前でないファイルの名前。名前の順に並べる。
	// 利用者やほかのソフトが置いたものかもしれないので、あればディレクトリごと消さない (#3285)。
	ForeignFiles []string
}

// ScanResult は、プールを走査した結果。
type ScanResult struct {
	// Entries は、見つけたファイルと、生成ファイルのディレクトリ。
	Entries []*Entry
	// Unreadable は、読む権限がなく、中を走査できずに飛ばしたディレクトリ。中のファイルはないのではなく、あるかどうかが分からない。
	Unreadable []*UnreadableDir
}

// UnreadableDir は、読む権限がなく、走査できずに飛ばしたディレクトリ。
type UnreadableDir struct {
	// Path は、プール内の相対パス (/ 区切り)。
	Path string
	// Err は、読めなかった理由。
	Err error
}

// newEntry は、root の中のファイル rel の Entry を返す。
func newEntry(root *os.Root, rel string, info fs.FileInfo) *Entry {
	return &Entry{Path: rel, SegmentDir: false, Size: info.Size(), ModifiedAt: info.ModTime(), ChangedAt: latest(info.ModTime(), changeTime(root, rel, info)), ForeignFiles: []string{}}
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}

	return a
}

// ScanPoolIDs は、Scan で走査するプールの ID を返す。設定の順のプールの後に、データディレクトリを続ける。
func (s *Store) ScanPoolIDs() []string {
	ids := s.PoolIDs()
	if s.dataDir != "" {
		ids = append(ids, DataPoolID)
	}

	return ids
}

// Scan は、プールの中のファイルと、生成ファイルのディレクトリを返す。生成ファイルのディレクトリの中には入らず、1 つとして返す。
// 隠しファイル (. で始まる名前) と lost+found、シンボリックリンクのような普通のファイルでないものは返さない。
// 走査している間に消えたファイルとディレクトリは返さない。
// 読む権限のないディレクトリは飛ばして ScanResult.Unreadable に入れる。プールのディレクトリそのものを読めないときと、
// 入出力のエラーのような、権限のほかの理由で読めないときは、飛ばさずにエラーを返す。
// プールがこのインスタンスにマウントされていなければ ErrPoolNotMounted を返す。
func (s *Store) Scan(poolID string) (*ScanResult, error) {
	return s.scan(poolID, []os.FileInfo{}, "")
}

// ScanOwn は、Scan と同じくプールの中を返す。ただし、設定が重なっていて、ほかのプールかデータディレクトリがこのプールの中にあれば、
// その中は返さない。中のファイルの扱いは、そのプールかデータディレクトリとして決めるためである。
// 同じディレクトリを指すものがいくつもあれば、そのうちの 1 つ (scanRank の小さいもの) だけが中を返し、ほかは空を返す。
func (s *Store) ScanOwn(poolID string) (*ScanResult, error) {
	others, own, err := s.otherRoots(poolID, slices.Collect(maps.Keys(s.mounts)))
	if err != nil {
		return nil, err
	}
	if !own {
		return &ScanResult{Entries: []*Entry{}, Unreadable: []*UnreadableDir{}}, nil
	}

	return s.scan(poolID, others, "")
}

// ScanImportable は、Scan と同じく、プールのディレクトリ dir (/ 区切り。空ならプールの全体) の中を返す。dir の外は、dir までの親のディレクトリの
// 一覧だけを読む。dir か親のディレクトリを読めなければ、何も走査できていないので、エラーを返す。
// データディレクトリとタイムシフトのディレクトリがプールの中にあれば、その中は返さない。
// ほかのプールの中は返す。どのプールとしてインポートするかは、頼んだ人が選ぶためである。
func (s *Store) ScanImportable(poolID, dir string) (*ScanResult, error) {
	others, _, err := s.otherRoots(poolID, []string{DataPoolID, TimeshiftPoolID})
	if err != nil {
		return nil, err
	}

	return s.scan(poolID, others, dir)
}

// Owns は、プールの rel が、ScanOwn がこのプールのものとして走査する場所にあるかを返す。
func (s *Store) Owns(poolID, rel string) (bool, error) {
	others, own, err := s.otherRoots(poolID, slices.Collect(maps.Keys(s.mounts)))
	if err != nil || !own {
		return false, err
	}
	root, err := s.openPool(poolID, rel)
	if err != nil {
		return false, err
	}
	defer root.Close()
	for dir := filepath.Clean(rel); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Stat(dir)
		if err != nil {
			return false, fmt.Errorf("failed to inspect a file in pool %s: %w", poolID, err)
		}
		if sameAny(info, others) {
			return false, nil
		}
	}

	return true, nil
}

// otherRoots は、ids のうち、プール poolID とは別のディレクトリを指すマウント先と、このプールとして走査するかどうかを返す。
// 同じディレクトリを指すほかのマウント先が先に走査するなら、このプールとしては走査しない。ディレクトリがないマウント先は、このプールの中にもないので除く。
func (s *Store) otherRoots(poolID string, ids []string) ([]os.FileInfo, bool, error) {
	mount, ok := s.mounts[poolID]
	if !ok {
		return nil, false, fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	self, err := os.Stat(mount)
	if err != nil {
		return nil, false, fmt.Errorf("failed to inspect pool %s: %w", poolID, err)
	}
	others, own := make([]os.FileInfo, 0, len(ids)), true
	for _, id := range ids {
		mount, ok := s.mounts[id]
		if !ok || id == poolID {
			continue
		}
		info, err := os.Stat(mount)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return nil, false, fmt.Errorf("failed to inspect pool %s: %w", id, err)
		case !os.SameFile(self, info):
			others = append(others, info)
		case s.scanRank(id) < s.scanRank(poolID):
			own = false
		}
	}

	return others, own, nil
}

// scanRank は、同じディレクトリを指すマウント先のうち、どれとして走査するかの順を返す。タイムシフトのチャンクと生成ファイルを、
// プールのファイルとして扱わないよう、タイムシフトのディレクトリ、データディレクトリ、プールの順にする。
func (s *Store) scanRank(poolID string) int {
	switch poolID {
	case TimeshiftPoolID:
		return -2
	case DataPoolID:
		return -1
	default:
		return s.rank(poolID)
	}
}

// skipped は、走査で見つけた rel を返さず、ディレクトリなら中にも入らないかどうかを返す。
// 隠しファイルと lost+found、others のどれかと同じディレクトリが当たる。
func skipped(root *os.Root, rel string, d fs.DirEntry, others []os.FileInfo) (bool, error) {
	if strings.HasPrefix(d.Name(), ".") || rel == lostAndFound {
		return true, nil
	}
	if !d.IsDir() || len(others) == 0 {
		return false, nil
	}
	// 消えかけのディレクトリは、scanFS と同じく、消え終わるまで待って確認し直す。
	for attempt := 1; ; attempt++ {
		info, err := root.Lstat(rel)
		if waitForRemoval(err, attempt) {
			continue
		}
		if err != nil {
			return false, err
		}

		return sameAny(info, others), nil
	}
}

func sameAny(info os.FileInfo, others []os.FileInfo) bool {
	return slices.ContainsFunc(others, func(other os.FileInfo) bool { return os.SameFile(info, other) })
}

// scan は、Scan の本体。others のどれかと同じディレクトリの中と、ディレクトリ dir (空ならプールの全体) の外には入らない。
func (s *Store) scan(poolID string, others []os.FileInfo, dir string) (*ScanResult, error) {
	mount, ok := s.mounts[poolID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	root, err := os.OpenRoot(mount)
	if err != nil {
		return nil, fmt.Errorf("failed to open pool %s: %w", poolID, err)
	}
	defer root.Close()

	return scanRoot(root, root.FS(), poolID, others, dir)
}

// scanRoot は、プール poolID のディレクトリ root を、fsys を通して走査する。
func scanRoot(root *os.Root, fsys fs.FS, poolID string, others []os.FileInfo, dir string) (*ScanResult, error) {
	s := &scanner{
		root: root, poolID: poolID, others: others, dir: dir,
		result: &ScanResult{Entries: []*Entry{}, Unreadable: []*UnreadableDir{}}, unreadable: map[string]struct{}{},
	}
	if err := fs.WalkDir(scanFS{FS: fsys}, ".", s.visit); err != nil {
		return nil, fmt.Errorf("failed to scan pool %s: %w", poolID, err)
	}

	return s.result, nil
}

// scanner は、1 回の走査の状態を持つ。
type scanner struct {
	root   *os.Root
	poolID string
	others []os.FileInfo
	// dir は、走査するディレクトリ。空ならプールの全体。
	dir    string
	result *ScanResult
	// unreadable は、result.Unreadable に入れたディレクトリのパス。
	unreadable map[string]struct{}
}

// visit は、fs.WalkDir が見つけた rel を、走査の結果に足す。
func (s *scanner) visit(rel string, d fs.DirEntry, err error) error {
	switch {
	case err != nil:
		return s.failed(rel, rel, err)
	case rel == ".":
		return nil
	case d.IsDir():
		return s.visitDir(rel, d)
	case s.inside(rel):
		return s.visitFile(rel, d)
	default:
		return nil
	}
}

// visitDir は、ディレクトリ rel の中に入らないなら、fs.SkipDir を返す。生成ファイルのディレクトリは、1 つとして結果に足す。
// dir までの親のディレクトリも、隠しディレクトリやほかのプールなら入らない。
func (s *scanner) visitDir(rel string, d fs.DirEntry) error {
	if !s.inside(rel) && !s.leadsToDir(rel) {
		return fs.SkipDir
	}
	skip, err := skipped(s.root, rel, d, s.others)
	if err != nil {
		return cmp.Or(s.failed(rel, deniedDir(rel), err), fs.SkipDir)
	}
	if skip {
		return fs.SkipDir
	}
	if !IsSegmentDir(s.poolID, rel) {
		return nil
	}
	entry, err := segmentDirEntry(s.root, rel)
	switch {
	case err == nil:
		s.result.Entries = append(s.result.Entries, entry)
	case errors.Is(err, ErrInvalidPath), errors.Is(err, fs.ErrNotExist):
		// 中にディレクトリのあるものは、生成ファイルのディレクトリとしては消せないので、返さない。走査している間に消えたものも返さない。
	default:
		return cmp.Or(s.failed(rel, rel, err), fs.SkipDir)
	}

	return fs.SkipDir
}

// deniedDir は、ディレクトリ rel の確認を拒否されたときに、権限のないディレクトリとして飛ばすものを返す。
// 確認を拒否するのは親のディレクトリの権限だが、Windows では、消えかけのディレクトリも拒否する。親を読めないものとすると、
// rel がプールの直下にあるときに走査の全体が失敗するので、rel だけを飛ばす。
func deniedDir(rel string) string {
	if runtime.GOOS == "windows" {
		return rel
	}

	return path.Dir(rel)
}

// visitFile は、ディレクトリでない rel が、普通のファイルなら結果に足す。
func (s *scanner) visitFile(rel string, d fs.DirEntry) error {
	skip, err := skipped(s.root, rel, d, s.others)
	if err != nil || skip || !d.Type().IsRegular() {
		return err
	}
	info, err := d.Info()
	if err != nil {
		return s.failed(rel, path.Dir(rel), err)
	}
	s.result.Entries = append(s.result.Entries, newEntry(s.root, rel, info))

	return nil
}

// inside は、rel が、走査するディレクトリの中にあるかを返す。
func (s *scanner) inside(rel string) bool {
	return s.dir == "" || strings.HasPrefix(rel, s.dir+"/")
}

// leadsToDir は、rel が、走査するディレクトリか、そこまでの親のディレクトリかを返す。
func (s *scanner) leadsToDir(rel string) bool {
	return rel == "." || rel == s.dir || strings.HasPrefix(s.dir, rel+"/")
}

// failed は、rel を確認できなかったエラー err を、続けてよければ nil にする。走査している間に消えたものは無視する。
// ディレクトリ dir に権限がないためなら、dir を飛ばしたことを結果に残す。権限のほかの理由 (入出力のエラーなど) なら、ディスクの障害かもしれないので、
// エラーのままにする。走査の始まりのディレクトリと、そこまでの親なら、何も走査できていないので、権限がなくてもエラーのままにする。
func (s *scanner) failed(rel, dir string, err error) error {
	if err = ignoreRemoved(err, rel == "."); err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrPermission) || s.leadsToDir(dir) {
		return err
	}
	if _, ok := s.unreadable[dir]; !ok {
		s.unreadable[dir] = struct{}{}
		s.result.Unreadable = append(s.result.Unreadable, &UnreadableDir{Path: dir, Err: err})
	}

	return nil
}

// scanFS は、走査するファイルシステム。Windows では、消えかけのディレクトリを読むと、見つからないエラーではなく、アクセスを拒否されたエラーになる。
// 消え終わるか、同じ名前で作り直されるまで、少し待って読み直す。権限がないときとは区別できないので、待っても読めなければ、そのエラーのままにする。
type scanFS struct {
	fs.FS
}

var (
	_ fs.ReadDirFS = scanFS{FS: nil}
	_ fs.StatFS    = scanFS{FS: nil}
)

func (f scanFS) ReadDir(name string) ([]fs.DirEntry, error) {
	for attempt := 1; ; attempt++ {
		entries, err := fs.ReadDir(f.FS, name)
		if !waitForRemoval(err, attempt) {
			return entries, err
		}
	}
}

func (f scanFS) Stat(name string) (fs.FileInfo, error) {
	for attempt := 1; ; attempt++ {
		info, err := fs.Stat(f.FS, name)
		if !waitForRemoval(err, attempt) {
			return info, err
		}
	}
}

// ignoreRemoved は、走査の途中のエラー err が、走査している間に消えたことを表すなら nil を返し、ほかのエラーはそのまま返す。
// 走査の始まりのディレクトリ (start) がなければ、走査できていないので、エラーのままにする。
func ignoreRemoved(err error, start bool) error {
	if !start && errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	return err
}

// segmentDirEntry は、生成ファイルのディレクトリ dir の中のファイルの大きさの合計と、最も新しい日時と、Kotatsu が作る名前でないファイルを返す。
// 中にディレクトリがあれば、生成ファイルのディレクトリではない (removeSegmentDir で消せない) ので、ErrInvalidPath を返す。
func segmentDirEntry(root *os.Root, dir string) (*Entry, error) {
	entry := &Entry{Path: dir, SegmentDir: true, Size: 0, ModifiedAt: time.Time{}, ChangedAt: time.Time{}, ForeignFiles: []string{}}
	err := fs.WalkDir(scanFS{FS: root.FS()}, dir, func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return ignoreRemoved(err, rel == dir)
		}
		if d.IsDir() && rel != dir {
			return fmt.Errorf("%w: %q contains a directory", ErrInvalidPath, dir)
		}
		info, err := d.Info()
		if err != nil {
			return ignoreRemoved(err, rel == dir)
		}
		if d.Type().IsRegular() {
			entry.Size += info.Size()
		}
		if !d.IsDir() && !isSegmentFile(d.Name()) {
			entry.ForeignFiles = append(entry.ForeignFiles, d.Name())
		}
		entry.ModifiedAt = latest(entry.ModifiedAt, info.ModTime())
		entry.ChangedAt = latest(entry.ChangedAt, latest(info.ModTime(), changeTime(root, rel, info)))

		return nil
	})
	if err != nil {
		return nil, err
	}

	return entry, nil
}

// IsSegmentDir は、プール poolID の相対パス rel が、生成ファイルのディレクトリかどうかを返す。
// 生成ファイルのディレクトリは、データディレクトリ (DataPoolID) の直下の、セグメントのファイルの ID の名前のもの。
func IsSegmentDir(poolID, rel string) bool {
	_, err := SegmentDirOwner(poolID, rel)

	return err == nil
}

// SegmentDirOwner は、生成ファイルのディレクトリ (プール poolID の dir) を持つセグメントのファイルの ID を返す。
func SegmentDirOwner(poolID, dir string) (uuid.UUID, error) {
	id, err := uuid.Parse(dir)
	if poolID != DataPoolID || err != nil || id.String() != dir {
		return uuid.Nil(), fmt.Errorf("%w: %q is not a segment directory", ErrInvalidPath, dir)
	}

	return id, nil
}

// RemoveEntry は、Scan が返したファイルか生成ファイルのディレクトリを消し、空になったディレクトリをプールの直下まで遡って消す。
// DB にないファイルの ID は分からないので、ファイルを消すときに、生成ファイルのディレクトリは消さない。
// 生成ファイルのディレクトリに Kotatsu が作っていないファイルがあれば、何も消さずに ErrInvalidPath を返す。
func (s *Store) RemoveEntry(poolID, rel string, segmentDir bool) error {
	if _, err := s.Path(poolID, rel); err != nil {
		return err
	}
	if !segmentDir {
		return s.Remove(poolID, rel, uuid.Nil())
	}
	if !IsSegmentDir(poolID, rel) {
		return fmt.Errorf("%w: %q is not a segment directory", ErrInvalidPath, rel)
	}
	// 確認した後に入ったファイルも消さないよう、消す直前にもう一度見分ける (#3285)。
	if err := s.removeSegmentDir(poolID, rel, isSegmentFile); err != nil {
		return fmt.Errorf("failed to remove the segment directory in pool %s: %w", poolID, err)
	}
	root, err := s.openPool(poolID, rel)
	if err != nil {
		return err
	}
	defer root.Close()
	removeEmptyParents(root, rel)

	return nil
}

// Inspect は、Scan が返すものと同じ形で、プールのファイルか生成ファイルのディレクトリ rel を確認し直す。
// Scan が返さないもの (隠しファイル、lost+found、シンボリックリンクのディレクトリの中、普通のファイルでないもの、segmentDir と種類の合わないもの) なら
// ErrInvalidPath を返す。
// なければ os.ErrNotExist を包んで返す。
func (s *Store) Inspect(poolID, rel string, segmentDir bool) (*Entry, error) {
	if _, err := s.Path(poolID, rel); err != nil {
		return nil, err
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	// Scan が返すものだけを受け付ける。隠しファイルと、生成ファイルのディレクトリの中は返さない。
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if strings.HasPrefix(part, ".") {
			return nil, fmt.Errorf("%w: %q is hidden", ErrInvalidPath, rel)
		}
	}
	if len(parts) > 1 && IsSegmentDir(poolID, parts[0]) {
		return nil, fmt.Errorf("%w: %q is in a segment directory", ErrInvalidPath, rel)
	}
	if rel == lostAndFound || strings.HasPrefix(rel, lostAndFound+"/") {
		return nil, fmt.Errorf("%w: %q is in %s", ErrInvalidPath, rel, lostAndFound)
	}
	root, err := os.OpenRoot(s.mounts[poolID])
	if err != nil {
		return nil, fmt.Errorf("failed to open pool %s: %w", poolID, err)
	}
	defer root.Close()
	if err := checkParents(root, rel); err != nil {
		return nil, fmt.Errorf("failed to inspect a file in pool %s: %w", poolID, err)
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect a file in pool %s: %w", poolID, err)
	}
	switch {
	case segmentDir && info.IsDir() && IsSegmentDir(poolID, rel):
		return segmentDirEntry(root, rel)
	case !segmentDir && info.Mode().IsRegular():
		return newEntry(root, rel, info), nil
	default:
		return nil, fmt.Errorf("%w: %q is not a file of the expected kind", ErrInvalidPath, rel)
	}
}

// checkParents は、rel の親に、シンボリックリンクのようなディレクトリでないものがあれば、ErrInvalidPath を返す。Scan はその中に入らない。
func checkParents(root *os.Root, rel string) error {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: %q is not a directory", ErrInvalidPath, dir)
		}
	}

	return nil
}
