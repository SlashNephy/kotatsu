// Package kago は、録画の保存先プール (kago) を扱う (設計書 5.6)。
//
// プールは、ディレクトリと、その設定 (容量の閾値と優先順位) の組である。
// 録画のパスは「プール ID ＋ プール内の相対パス」で記録し、プール ID とマウント先の対応はロールごとの設定で与える。
// そのため、ロールごとにマウント先のパスが違っていても、同じ録画を指せる。
package kago

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// Pool は保存先プールの設定。
type Pool struct {
	ID string
	// Priority は選ばれる優先順位。大きいほど先に選ぶ。
	Priority int
	// MinFreeBytes は容量の閾値。録画を書いた後の空き容量がこれを下回らないプールを優先して選ぶ (#511)。
	MinFreeBytes uint64
}

// FreeSpaceFunc は、path を含むファイルシステムの、使える空き容量 (バイト) を返す。
type FreeSpaceFunc func(path string) (uint64, error)

// TotalSpaceFunc は、path を含むファイルシステムの容量 (バイト) を返す。
type TotalSpaceFunc func(path string) (uint64, error)

// Store は、このロールから見えるプールのマウント先を持つ。
type Store struct {
	mounts map[string]string
	// order は、設定に書いたプールの順。優先順位が同じプールは、この順に選ぶ。
	order     []string
	freeSpace FreeSpaceFunc
	// totalSpace は、プールのファイルシステムの容量を取得する。
	totalSpace TotalSpaceFunc
	// dataDir は、データディレクトリ。
	dataDir string
	// timeshiftDir は、タイムシフトのバッファを置くディレクトリ。
	timeshiftDir string
}

// DataPoolID は、データディレクトリ (WithDataDir) を、Store の中でプールと同じく扱うときの ID。
// DB にも API にも出さない。設定のプールの ID とは重ならないよう、_ で始める。
const DataPoolID = "_data"

// TimeshiftPoolID は、タイムシフトのディレクトリ (WithTimeshiftDir) を、Store の中でプールと同じく扱うときの ID。
// DataPoolID と同じく、DB にも API にも出さず、PoolIDs と ScanPoolIDs にも含めない。
const TimeshiftPoolID = "_timeshift"

// Location は、プールの中のファイルの場所。
type Location struct {
	PoolID string
	Path   string
}

var (
	// ErrPoolNotMounted は、プール ID に対応するマウント先が設定されていないことを表す。CheckMounted は、設定したディレクトリがないときにも返す。
	ErrPoolNotMounted = errors.New("pool is not mounted on this instance")
	// ErrNoPoolFits は、推定サイズを収められるプールがないことを表す。
	ErrNoPoolFits = errors.New("no pool has enough free space")
	// ErrPoolUnavailable は、空き容量を取得できたプールが 1 つもないことを表す (#526)。
	ErrPoolUnavailable = errors.New("no pool could be measured")
	// ErrInvalidPath は、プール内の相対パスとして使えないパスであることを表す。
	ErrInvalidPath = errors.New("invalid path in a pool")
)

// New は Store を作る。mounts はプール ID からマウント先への対応 (config.Storage.Pools)。
// プールの順は ID の昇順にする。設定に書いた順を使うなら NewOrdered を使う。
// freeSpace が nil なら、ファイルシステムに問い合わせる FreeSpace を使う。
func New(mounts map[string]string, freeSpace FreeSpaceFunc) *Store {
	return NewOrdered(mounts, nil, freeSpace)
}

// NewOrdered は、プールの順を order (config.Storage.PoolOrder) にした Store を作る。
// 優先順位が同じプールは、この順に選ぶ。order にないプールは、order にあるものの後に、ID の昇順で並べる。
func NewOrdered(mounts map[string]string, order []string, freeSpace FreeSpaceFunc) *Store {
	if freeSpace == nil {
		freeSpace = FreeSpace
	}
	ordered := make([]string, 0, len(mounts))
	for _, id := range order {
		if _, ok := mounts[id]; ok && !slices.Contains(ordered, id) {
			ordered = append(ordered, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(mounts)) {
		if !slices.Contains(ordered, id) {
			ordered = append(ordered, id)
		}
	}

	// 呼び出し側が後から書き換えても影響しないよう、複製して持つ。プールがなくても、データやタイムシフトのディレクトリを足せるよう、空の対応にする。
	cloned := make(map[string]string, len(mounts))
	maps.Copy(cloned, mounts)

	return &Store{mounts: cloned, order: ordered, freeSpace: freeSpace, totalSpace: TotalSpace, dataDir: "", timeshiftDir: ""}
}

// WithTotalSpace は、プールの容量を totalSpace で取得する Store を返す。totalSpace が nil なら、s をそのまま返す。
func (s *Store) WithTotalSpace(totalSpace TotalSpaceFunc) *Store {
	if totalSpace == nil {
		return s
	}

	return &Store{mounts: s.mounts, order: s.order, freeSpace: s.freeSpace, totalSpace: totalSpace, dataDir: s.dataDir, timeshiftDir: s.timeshiftDir}
}

// WithDataDir は、セグメントの生成ファイルを、dir の中の「セグメントのファイルの ID/」に置く Store を返す (設計書 5.6)。
// dir が空なら、s をそのまま返す。そのときは、生成ファイルを作れない。
func (s *Store) WithDataDir(dir string) *Store {
	if dir == "" {
		return s
	}
	mounts := maps.Clone(s.mounts)
	mounts[DataPoolID] = dir

	return &Store{mounts: mounts, order: s.order, freeSpace: s.freeSpace, totalSpace: s.totalSpace, dataDir: dir, timeshiftDir: s.timeshiftDir}
}

// WithTimeshiftDir は、タイムシフトのバッファを、dir の中に置く Store を返す。
// dir が空なら、s をそのまま返す。そのときは、タイムシフトのどの処理も動かない。
// dir は TimeshiftPoolID のプールとして引けるが、PoolIDs と ScanPoolIDs には出ない。
func (s *Store) WithTimeshiftDir(dir string) *Store {
	if dir == "" {
		return s
	}
	mounts := maps.Clone(s.mounts)
	mounts[TimeshiftPoolID] = dir

	return &Store{mounts: mounts, order: s.order, freeSpace: s.freeSpace, totalSpace: s.totalSpace, dataDir: s.dataDir, timeshiftDir: dir}
}

// HasTimeshiftDir は、タイムシフトのディレクトリを設定してあるかを返す。
func (s *Store) HasTimeshiftDir() bool {
	return s.timeshiftDir != ""
}

// SegmentDir は、セグメントのファイル fileID (recording_files.id) の生成ファイルのディレクトリの場所を返す。
func SegmentDir(fileID uuid.UUID) *Location {
	return &Location{PoolID: DataPoolID, Path: fileID.String()}
}

// DataLocation は、データディレクトリの、セグメントのファイル fileID のディレクトリにある、name のファイルの場所を返す。
func DataLocation(fileID uuid.UUID, name string) *Location {
	return &Location{PoolID: DataPoolID, Path: fileID.String() + "/" + name}
}

// IndexLocation は、セグメントのファイル fileID のインデックスの場所を返す。
func IndexLocation(fileID uuid.UUID) *Location {
	return DataLocation(fileID, IndexFileName)
}

// CapturesDir は、データディレクトリの、キャプチャの画像を置くディレクトリ (設計書 5.6、7.5)。
// 中に「ユーザーの ID/キャプチャの ID.png」の形で置く。セグメントのファイルの ID の名前ではないので、生成ファイルのディレクトリとはみなさない。
const CapturesDir = "captures"

// LibraryIndexDir は、データディレクトリの、ライブラリのファイル (録画として登録していない TS) のインデックスを置くディレクトリ (設計書 5.6、5.8)。
// 中に「ライブラリの名前とパスのハッシュ/」の形で置く。ファイルが DB に行を持たないので、中のものは DB にないファイルとして出さない。
const LibraryIndexDir = "libraries"

// CaptureLocation は、ユーザー userID のキャプチャ captureID の画像の場所を返す。
func CaptureLocation(userID, captureID uuid.UUID) *Location {
	return &Location{PoolID: DataPoolID, Path: CapturesDir + "/" + userID.String() + "/" + captureID.String() + ".png"}
}

// HasDataDir は、データディレクトリを設定してあるかを返す。
func (s *Store) HasDataDir() bool {
	return s.dataDir != ""
}

// WriteFile は、プール poolID の rel (プール内の相対パス) に data を書く。ディレクトリがなければ作る。
// 同じディレクトリの一時ファイル (rel に .tmp を付けたもの。長すぎれば切り詰める) に書いてから名前を変え、読む側に書きかけのファイルを見せない。
// プールの中に限って書くので、シンボリックリンクでもプールの外には書かない。
func (s *Store) WriteFile(poolID, rel string, data []byte) error {
	mount, ok := s.mounts[poolID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	root, err := os.OpenRoot(mount)
	if err != nil {
		return fmt.Errorf("failed to open pool %s: %w", poolID, err)
	}
	defer root.Close()
	dir, name := filepath.Split(rel)
	tmp := dir + domain.FitFileName(name, tempSuffix)
	// ディレクトリを作ってから書くまでの間に、同じディレクトリの最後のファイルを消すと、Remove が空のディレクトリを消すことがある。
	// そのときは、ディレクトリを作り直して、もう一度だけ書く。
	for attempt := 0; ; attempt++ {
		if err := s.mkdirAll(poolID, filepath.Dir(rel)); err != nil {
			return err
		}
		err := writeRootFile(root, tmp, data)
		if err == nil {
			break
		}
		_ = root.Remove(tmp)
		if attempt == 0 && errors.Is(err, os.ErrNotExist) {
			continue
		}

		return fmt.Errorf("failed to write a file in pool %s: %w", poolID, err)
	}
	if err := root.Rename(tmp, rel); err != nil {
		_ = root.Remove(tmp)

		return fmt.Errorf("failed to rename a file in pool %s: %w", poolID, err)
	}

	return nil
}

// writeRootFile は、root の中の name に data を書き、ディスクに書き終えるまで待つ。
func writeRootFile(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()

		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()

		return err
	}

	return f.Close()
}

// PoolIDs は、このロールにマウントされているプールの ID を、プールの順に返す。
func (s *Store) PoolIDs() []string {
	return slices.Clone(s.order)
}

// Path は、プール ID とプール内の相対パスから、このロールでのパスを返す。
// 相対パスがプールの外を指すとき (絶対パスや .. を含むとき) は ErrInvalidPath を返す。
func (s *Store) Path(poolID, rel string) (string, error) {
	mount, ok := s.mounts[poolID]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}

	return filepath.Join(mount, rel), nil
}

// Open は、プール ID とプール内の相対パスのファイルを、読むために開く。
// ファイルは、プールのマウント先の中に限って開くので、シンボリックリンクでもプールの外は開かない。
func (s *Store) Open(poolID, rel string) (*os.File, error) {
	mount, ok := s.mounts[poolID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}

	return os.OpenInRoot(mount, rel)
}

// Stat は、プール ID とプール内の相対パスのファイルの情報を返す。Open と同じく、プールのマウント先の中に限って確認する。
func (s *Store) Stat(poolID, rel string) (os.FileInfo, error) {
	f, err := s.Open(poolID, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return f.Stat()
}

// Select は、推定サイズ estimated (バイト) を書いても空き容量が閾値を下回らないプールのうち、
// 優先順位が最も高いものを選ぶ。優先順位が同じなら、プールの順 (設定に書いた順) で先のものを選ぶ。
// どのプールも閾値を下回るなら、推定サイズが入るプールのうち、優先順位が最も高いものを選ぶ。
// 閾値は録画を始めるかどうかの条件ではなく、容量の管理が古い録画を消して保つ空き容量なので、録画を失敗させない (#511)。
// このロールにマウントされていないプールと、空き容量を取得できなかったプールは選ばない。
// どれも選べなければ ErrNoPoolFits を返す。空き容量を取得できたプールが 1 つもなければ、ErrPoolUnavailable を返す。
func (s *Store) Select(pools []*Pool, estimated uint64) (*Pool, error) {
	ordered := slices.Clone(pools)
	slices.SortStableFunc(ordered, func(a, b *Pool) int {
		return cmp.Or(cmp.Compare(b.Priority, a.Priority), cmp.Compare(s.rank(a.ID), s.rank(b.ID)), cmp.Compare(a.ID, b.ID))
	})

	errs := []error{}
	measured := 0
	var fallback *Pool
	for _, pool := range ordered {
		mount, ok := s.mounts[pool.ID]
		if !ok {
			continue
		}
		free, err := s.freeSpace(mount)
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to get the free space of pool %s: %w", pool.ID, err))

			continue
		}
		measured++
		if free < estimated {
			continue
		}
		if free-estimated >= pool.MinFreeBytes {
			return pool, nil
		}
		if fallback == nil {
			fallback = pool
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	// 空き容量を取得できたプールがなければ、容量が足りないのではない。取得できなかった理由を返す (#526)。
	if measured == 0 {
		return nil, errors.Join(append([]error{ErrPoolUnavailable}, errs...)...)
	}

	return nil, errors.Join(append([]error{fmt.Errorf("%w: estimated %d bytes", ErrNoPoolFits, estimated)}, errs...)...)
}

// IndexFileName は、生成ファイルのディレクトリに置く、セグメントのインデックスのファイルの名前 (設計書 5.6)。
const IndexFileName = "index"

// ThumbnailFileName、PreviewFileName、ManifestFileName は、生成ファイルのディレクトリに置く、代表画像、プレビュー画像、
// プレビュー画像の説明のファイルの名前 (設計書 5.6)。
const (
	ThumbnailFileName = "thumbnail.jpg"
	PreviewFileName   = "preview.jpg"
	ManifestFileName  = "preview.json"
)

// tempSuffix は、生成ファイルを書いている途中の一時ファイルの名前に付ける接尾辞。書いている途中で落ちると残る。
const tempSuffix = ".tmp"

// isSegmentFile は、name が、Kotatsu が生成ファイルのディレクトリに作るファイルの名前かどうかを返す。
// 生成ファイルの名前を変えるときも、前の名前を残す。前のバージョンが作ったディレクトリを片付けられなくなるためである (#3285)。
func isSegmentFile(name string) bool {
	switch strings.TrimSuffix(name, tempSuffix) {
	case IndexFileName, ThumbnailFileName, PreviewFileName, ManifestFileName:
		return true
	default:
		return false
	}
}

// CreateSegmentDir は、セグメントのファイル fileID の生成ファイル (インデックスやサムネイル) を置くディレクトリを作り、その場所を返す。
// すでにあれば、そのまま使う。
func (s *Store) CreateSegmentDir(fileID uuid.UUID) (*Location, error) {
	target := SegmentDir(fileID)
	mount, ok := s.mounts[target.PoolID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrPoolNotMounted, target.PoolID)
	}
	root, err := os.OpenRoot(mount)
	if err != nil {
		return nil, fmt.Errorf("failed to open pool %s: %w", target.PoolID, err)
	}
	defer root.Close()
	if err := root.MkdirAll(target.Path, 0o755); err != nil {
		// 同じ名前のディレクトリでないものがあれば、生成ファイルを置けない。
		if info, statErr := root.Lstat(target.Path); statErr == nil && !info.IsDir() {
			return nil, fmt.Errorf("%w: %q exists and is not a directory", ErrInvalidPath, target.Path)
		}

		return nil, fmt.Errorf("failed to create the segment directory: %w", err)
	}

	return target, nil
}

// RemoveSegmentDir は、データディレクトリの、セグメントのファイル fileID のディレクトリと、その中のファイルを消す。なければ何もしない。
func (s *Store) RemoveSegmentDir(fileID uuid.UUID) error {
	dir := SegmentDir(fileID)
	// 録画の削除なので、中のファイルの名前は見分けない。
	if err := s.removeSegmentDir(dir.PoolID, dir.Path, func(string) bool { return true }); err != nil {
		return fmt.Errorf("failed to remove the segment directory: %w", err)
	}

	return nil
}

// DataDirFreeSpace は、データディレクトリの空き容量 (バイト) を返す。データディレクトリを設定していなければ ErrPoolNotMounted を返す。
func (s *Store) DataDirFreeSpace() (uint64, error) {
	return s.PoolFreeSpace(DataPoolID)
}

// PoolFreeSpace は、プール poolID の空き容量 (バイト) を返す。
func (s *Store) PoolFreeSpace(poolID string) (uint64, error) {
	mount, ok := s.mounts[poolID]
	if !ok {
		return 0, fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	free, err := s.freeSpace(mount)
	if err != nil {
		return 0, fmt.Errorf("failed to get the free space of pool %s: %w", poolID, err)
	}

	return free, nil
}

// PoolTotalSpace は、プール poolID のファイルシステムの容量 (バイト) を返す。
func (s *Store) PoolTotalSpace(poolID string) (uint64, error) {
	mount, ok := s.mounts[poolID]
	if !ok {
		return 0, fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	total, err := s.totalSpace(mount)
	if err != nil {
		return 0, fmt.Errorf("failed to get the total space of pool %s: %w", poolID, err)
	}

	return total, nil
}

// Remove は、プールの録画ファイル rel と、そのファイル fileID (recording_files.id) の生成ファイルのディレクトリを消す。
// どちらもなければ、何もしない。fileID が uuid.Nil() なら、生成ファイルのディレクトリは消さない。
// プールの中に限って消すので、シンボリックリンクをたどってプールの外を消すことはない (#2721)。
func (s *Store) Remove(poolID, rel string, fileID uuid.UUID) error {
	root, err := s.openPool(poolID, rel)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// プールのディレクトリがなければ、消すファイルもない。生成ファイルのディレクトリは消す。
		root = nil
	case err != nil:
		return err
	default:
		defer root.Close()
		if err := root.Remove(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("failed to remove a file in pool %s: %w", poolID, err)
		}
	}
	if _, mounted := s.mounts[DataPoolID]; mounted && fileID != uuid.Nil() {
		if err := s.RemoveSegmentDir(fileID); err != nil {
			return err
		}
	}
	// ファイル名のテンプレートで掘ったディレクトリが空になれば、プールの直下まで遡って消す。
	// 消せなければ (空でないか、ほかの理由で)、そこで止める。録画ファイルは消せているので、エラーにはしない。
	if root != nil {
		removeEmptyParents(root, rel)
	}

	return nil
}

// CheckRemovable は、プールのファイル rel を消せない (ディレクトリに書き込む権限がないか、読み取り専用でマウントされている) と
// 分かれば、エラーを返す。権限を確認できない OS では、権限がなくてもエラーを返さない。
// Remove はプールの中に限って消すので、シンボリックリンクをたどってプールの外に出るファイルも、消せないものとする。
func (s *Store) CheckRemovable(poolID, rel string) error {
	root, err := s.openPool(poolID, rel)
	if err != nil {
		return err
	}
	defer root.Close()
	dir := filepath.Dir(rel)
	if _, err := root.Stat(dir); err != nil {
		return fmt.Errorf("failed to open the directory in pool %s: %w", poolID, err)
	}

	return checkRemovable(filepath.Join(s.mounts[poolID], dir))
}

// CheckMounted は、プール poolID のファイルを操作できるかを確認する。マウント先が設定されていないときのほか、設定したディレクトリが
// ないときも ErrPoolNotMounted を返す。マウントポイントの中のディレクトリをプールにしていると、マウントが外れている間は
// ディレクトリごとなくなる (設計書 5.6)。ファイルがないことを「もう済んだ」とみなす処理は、先にこれで確認する。
func (s *Store) CheckMounted(poolID string) error {
	mount, mounted := s.mounts[poolID]
	if !mounted {
		return fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	if _, err := os.Stat(mount); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: the directory of pool %s does not exist", ErrPoolNotMounted, poolID)
	} else if err != nil {
		return fmt.Errorf("failed to inspect the directory of pool %s: %w", poolID, err)
	}

	return nil
}

// Exists は、プールにファイル rel があるかを返す。プールがこのインスタンスにマウントされていなければ ErrPoolNotMounted を返す。
// プールの中に限って確認するので、シンボリックリンクでもプールの外は確認しない。続けて多くのファイルを確認するときは NewChecker を使う。
func (s *Store) Exists(poolID, rel string) (bool, error) {
	checker := s.NewChecker()
	defer checker.Close()

	return checker.Exists(poolID, rel)
}

// Checker は、プールを開き直さずに、ファイルの有無を続けて確認する。使い終わったら Close する。
type Checker struct {
	store *Store
	roots map[string]*os.Root
	// directories と files は、FileSet.Contains が確認したディレクトリとファイル。
	directories map[Location]inspected
	files       map[Location]inspected
	// pools は、プールの中を確認できない理由 (確認できれば nil)。
	pools map[string]error
	// links は、FileSet の場所のうち、シンボリックリンクであるものの、リンクの先のファイル。
	links map[*FileSet]*linkTargets
}

// NewChecker は Checker を返す。
func (s *Store) NewChecker() *Checker {
	return &Checker{
		store: s, roots: map[string]*os.Root{}, directories: map[Location]inspected{}, files: map[Location]inspected{},
		pools: map[string]error{}, links: map[*FileSet]*linkTargets{},
	}
}

// Exists は、Store.Exists と同じく、プールにファイル rel があるかを返す。
func (c *Checker) Exists(poolID, rel string) (bool, error) {
	root, err := c.root(poolID, rel)
	if err != nil {
		return false, err
	}
	_, err = root.Stat(rel)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("failed to inspect a file in pool %s: %w", poolID, err)
	}
}

// SameFile は、プールの a と b が、同じファイルを指すかを返す。どちらかがなければ false を返す。
// 大文字と小文字を区別しないファイルシステム (NTFS、APFS の既定) や、名前を NFD で保存する HFS+ では、
// 大文字と小文字や Unicode の正規化だけが違う a と b が、同じファイルになる。
func (c *Checker) SameFile(poolID, a, b string) (bool, error) {
	infos := make([]os.FileInfo, 0, 2)
	for _, rel := range []string{a, b} {
		root, err := c.root(poolID, rel)
		if err != nil {
			return false, err
		}
		info, err := root.Stat(rel)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("failed to inspect a file in pool %s: %w", poolID, err)
		}
		infos = append(infos, info)
	}

	return os.SameFile(infos[0], infos[1]), nil
}

// Close は、開いたプールを閉じる。
func (c *Checker) Close() {
	for _, root := range c.roots {
		_ = root.Close()
	}
	c.roots = map[string]*os.Root{}
	c.directories = map[Location]inspected{}
	c.files = map[Location]inspected{}
	c.pools = map[string]error{}
	c.links = map[*FileSet]*linkTargets{}
}

// root は、プール poolID を開いて返す。開いたプールは、Close まで使い回す。rel がプールの外を指すときは ErrInvalidPath を返す。
func (c *Checker) root(poolID, rel string) (*os.Root, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	if root, ok := c.roots[poolID]; ok {
		return root, nil
	}
	mount, mounted := c.store.mounts[poolID]
	if !mounted {
		return nil, fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	root, err := os.OpenRoot(mount)
	if err != nil {
		return nil, fmt.Errorf("failed to open pool %s: %w", poolID, err)
	}
	c.roots[poolID] = root

	return root, nil
}

// rank は、プールの順での位置を返す。マウントされていないプールは、どれよりも後にする。
func (s *Store) rank(id string) int {
	if i := slices.Index(s.order, id); i >= 0 {
		return i
	}

	return len(s.order)
}

// openPool は、プール poolID を、中に限って操作するために開く。rel がプールの中を指さなければ ErrInvalidPath を返す。
func (s *Store) openPool(poolID, rel string) (*os.Root, error) {
	if _, err := s.Path(poolID, rel); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.mounts[poolID])
	if err != nil {
		return nil, fmt.Errorf("failed to open pool %s: %w", poolID, err)
	}

	return root, nil
}

// removeEmptyParents は、rel の親のディレクトリが空なら、プールの直下まで遡って消す。空でないディレクトリで止める。
// 親がシンボリックリンクなど、ディレクトリそのものでなければ、消さずに止める。root.Remove は、リンクの先が空でなくても
// リンクを消すので、先に残った録画を、リンクを通したパスで開けなくなる (#3281)。
// プールの中に限って消すので、シンボリックリンクをたどってプールの外を消すことはない。
func removeEmptyParents(root *os.Root, rel string) {
	for dir := filepath.Dir(rel); dir != "."; dir = filepath.Dir(dir) {
		// Windows のジャンクションも、IsDir は false を返す。
		if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
			return
		}
		if err := root.Remove(dir); err != nil {
			return
		}
	}
}

// removeSegmentDir は、生成ファイルのディレクトリ dir (プール内の相対パス) と、その中のファイルを消す。
// 中にディレクトリがあれば、生成ファイルのディレクトリではない (ほかの録画を置いたディレクトリと重なった) とみなし、内容ごとは消さない。
// プールの中に限って消すので、シンボリックリンクをたどってプールの外を消すことはない (リンクそのものは消す)。
// removable が false を返す名前のファイルがあるときも、どのファイルも消さずに ErrInvalidPath を返す。
func (s *Store) removeSegmentDir(poolID, dir string, removable func(name string) bool) error {
	mount, ok := s.mounts[poolID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrPoolNotMounted, poolID)
	}
	root, err := os.OpenRoot(mount)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return root.Remove(dir)
	}
	f, err := root.Open(dir)
	if err != nil {
		return err
	}
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return fmt.Errorf("%w: %q contains a directory", ErrInvalidPath, dir)
		}
		if !removable(entry.Name()) {
			return fmt.Errorf("%w: %q contains a file that Kotatsu did not create", ErrInvalidPath, dir)
		}
	}
	for _, entry := range entries {
		if err := root.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := root.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return nil
}
