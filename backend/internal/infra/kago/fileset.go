package kago

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"syscall"

	"golang.org/x/text/unicode/norm"
)

// ErrPoolEmpty は、プールのディレクトリに何もないことを表す。ディスクがマウントされていないマウントポイントかもしれないので、
// ファイルが見つからなくても、ないとは言い切れない。
var ErrPoolEmpty = errors.New("the pool directory is empty; it may not be mounted")

// ErrLookalike は、見つけたファイルが、名前、大きさ、更新日時の同じ記録したファイルと、実体が別に見えることを表す。
// 1 つのディレクトリを 2 つの方法でマウントしていると、同じファイルでも実体が別に見えるので、別のファイルとは言い切れない。
var ErrLookalike = errors.New("a recorded file in another directory has the same name, size, and modification time")

// FileSet は、DB に記録した場所のような、ファイルの場所の集まり。走査で見つけたファイルが集まりのどれかと同じかを確認するのに使う。
//
// 同じファイルでも、見つかる場所が記録と違うことがある。大文字と小文字を区別しないファイルシステムや HFS+ では、名前の大文字と小文字や
// Unicode の正規化が違う (#1095)。プールやデータディレクトリの設定が重なっていれば、プールの ID とパスが違う。
type FileSet struct {
	locations map[Location]struct{}
	// names は、foldName でそろえたファイル名から、場所を検索する。同じファイルの候補だけを、ファイルシステムで比較するのに使う。
	names map[string][]Location
}

// NewFileSet は、空の FileSet を返す。
func NewFileSet() *FileSet {
	return &FileSet{locations: map[Location]struct{}{}, names: map[string][]Location{}}
}

// Add は、location を集まりに足す。
func (s *FileSet) Add(location Location) {
	if _, ok := s.locations[location]; ok {
		return
	}
	s.locations[location] = struct{}{}
	name := foldName(location.Path)
	s.names[name] = append(s.names[name], location)
}

// Contains は、走査で見つけたファイル location が、集まりのどれかと同じファイルかを返す。
// 同じ名前のものを確認できなければ (プールがマウントされていないなど)、エラーを返す。そのときは、集まりにあるかもしれないものとして扱う。
func (s *FileSet) Contains(checker *Checker, location Location) (bool, error) {
	if _, ok := s.locations[location]; ok {
		return true, nil
	}
	var unknown error
	var found *foundFile
	candidates := s.names[foldName(location.Path)]
	if len(candidates) > 0 {
		// 名前の同じ場所が多いこともあるので、見つけたファイルの側は、比較を繰り返す前に 1 回だけ確認する。
		dir, file := checker.directory(location.PoolID, path.Dir(location.Path)), checker.file(location)
		if err := errors.Join(dir.err, file.err); err != nil {
			return false, err
		}
		found = &foundFile{location: location, dir: dir.info, file: file.info}
	}
	for _, recorded := range candidates {
		same, err := checker.sameEntry(found, recorded)
		if same {
			return true, nil
		}
		if unknown == nil {
			unknown = err
		}
	}
	if unknown != nil {
		return false, unknown
	}

	return checker.linked(s, location)
}

// Inspected は、集まりの場所に、シンボリックリンクかどうかも確認できないものがあれば、その理由を返す。
// 確認できない場所がシンボリックリンクなら、Contains が集まりにないとしたファイルも、その先かもしれない。ファイルを消す前に呼ぶ。
func (s *FileSet) Inspected(checker *Checker) error {
	return checker.linkTargets(s).uninspected
}

// foldName は、パスのファイル名の、大文字と小文字と Unicode の正規化をそろえて返す。
func foldName(rel string) string {
	return strings.ToLower(norm.NFC.String(path.Base(rel)))
}

// inspected は、確認したディレクトリかファイル。err は、確認できなかった理由。
type inspected struct {
	info os.FileInfo
	err  error
}

// foundFile は、走査で見つけたファイルと、そのディレクトリ。
type foundFile struct {
	location  Location
	dir, file os.FileInfo
}

// linkTargets は、シンボリックリンクの先のファイル。err は、先を確認できなかったリンクがあるときの、その理由。
// uninspected は、シンボリックリンクかどうかも確認できなかった場所があるときの、その理由。
type linkTargets struct {
	files       []os.FileInfo
	err         error
	uninspected error
}

// sameEntry は、見つけたファイル found と、foldName の同じ recorded が、同じディレクトリの同じ名前のファイルかを返す。
// 名前の付け直しの途中で落ちて別のディレクトリに残ったハードリンクは、消しても元のファイルが残るので、同じとはみなさない (設計書 4.7)。
func (c *Checker) sameEntry(found *foundFile, recorded Location) (bool, error) {
	if err := c.Available(recorded.PoolID); err != nil {
		return false, err
	}
	recordedDir := c.directory(recorded.PoolID, path.Dir(recorded.Path))
	switch {
	case notFound(recordedDir.err):
		return false, nil
	case recordedDir.err != nil:
		return false, recordedDir.err
	case !os.SameFile(found.dir, recordedDir.info):
		return false, c.lookalike(found.file, recorded)
	case path.Base(found.location.Path) == path.Base(recorded.Path):
		return true, nil
	}

	// 同じディレクトリなので、どちらの名前も、見つけたファイルのプールで確認する。
	return c.SameFile(found.location.PoolID, found.location.Path, path.Join(path.Dir(found.location.Path), path.Base(recorded.Path)))
}

// lookalike は、別のディレクトリにある、名前の同じ found と recorded が、実体は別に見えても、大きさと更新日時が同じなら ErrLookalike を返す。
// 更新日時は、マウントの方法で細かさが変わることがあるので、秒で比較する。
func (c *Checker) lookalike(found os.FileInfo, recorded Location) error {
	file := c.file(recorded)
	switch {
	case notFound(file.err):
		return nil
	case file.err != nil:
		return file.err
	case found.Size() != file.info.Size(), found.ModTime().Unix() != file.info.ModTime().Unix(), os.SameFile(found, file.info):
		return nil
	}

	return fmt.Errorf("%w: %s in pool %s", ErrLookalike, recorded.Path, recorded.PoolID)
}

// linked は、found が、files の場所にあるシンボリックリンクの先のファイルかを返す。リンクの先を消すと、記録したファイルを開けなくなる。
// リンクの先は名前が違うこともあるので、files の場所を、初めて呼ばれたときに 1 回だけすべて確認する。
func (c *Checker) linked(files *FileSet, found Location) (bool, error) {
	targets := c.linkTargets(files)
	if len(targets.files) > 0 {
		file := c.file(found)
		if file.err != nil {
			return false, file.err
		}
		if sameAny(file.info, targets.files) {
			return true, nil
		}
	}

	return false, targets.err
}

// linkTargets は、files の場所にあるシンボリックリンクの先を返す。結果を Close まで使い回す。
func (c *Checker) linkTargets(files *FileSet) *linkTargets {
	if targets, ok := c.links[files]; ok {
		return targets
	}
	targets := &linkTargets{files: []os.FileInfo{}, err: nil, uninspected: nil}
	c.links[files] = targets
	for location := range files.locations {
		// 生成ファイルとタイムシフトのチャンクは、Kotatsu が普通のファイルとして書く。
		if location.PoolID == DataPoolID || location.PoolID == TimeshiftPoolID {
			continue
		}
		name, err := c.store.Path(location.PoolID, location.Path)
		if err != nil {
			continue
		}
		info, err := os.Lstat(name)
		if err != nil {
			// 1 つの場所のために、名前の違うファイルまで確認できないものにしないよう、Contains の結果には入れない。
			// 名前の同じファイルは、sameEntry が確認できないものとしている。ファイルシステムに置けない長さの名前なら、ファイルはない。
			if !notFound(err) && !nameTooLong(err) {
				targets.uninspected = fmt.Errorf("failed to inspect a file in pool %s: %w", location.PoolID, err)
			}

			continue
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		// リンクの先は、ほかのプールにあることもあるので、プールの中に限らずに確認する。
		info, err = os.Stat(name)
		switch {
		case err == nil:
			targets.files = append(targets.files, info)
		case !notFound(err):
			targets.err = fmt.Errorf("failed to inspect the target of a symbolic link in pool %s: %w", location.PoolID, err)
		}
	}

	return targets
}

// notFound は、err が、ファイルがないことを表すかを返す。親のディレクトリの場所にファイルがあるときも、ないものとする。
func notFound(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// directory は、プール poolID のディレクトリ dir を確認する。同じディレクトリは 1 回だけ確認し、結果を Close まで使い回す。
func (c *Checker) directory(poolID, dir string) inspected {
	key := Location{PoolID: poolID, Path: dir}
	if checked, ok := c.directories[key]; ok {
		return checked
	}
	checked := inspected{info: nil, err: nil}
	root, err := c.root(poolID, dir)
	if err == nil {
		checked.info, err = root.Stat(dir)
	}
	if err != nil {
		checked.err = fmt.Errorf("failed to inspect a directory in pool %s: %w", poolID, err)
	}
	c.directories[key] = checked

	return checked
}

// file は、location のファイルを確認する。同じファイルは 1 回だけ確認し、結果を Close まで使い回す。
// 大きさなどを確認するだけなので、シンボリックリンクの先がプールの外にあってもたどる。
func (c *Checker) file(location Location) inspected {
	if checked, ok := c.files[location]; ok {
		return checked
	}
	checked := inspected{info: nil, err: nil}
	name, err := c.store.Path(location.PoolID, location.Path)
	if err == nil {
		checked.info, err = os.Stat(name)
	}
	if err != nil {
		checked.err = fmt.Errorf("failed to inspect a file in pool %s: %w", location.PoolID, err)
	}
	c.files[location] = checked

	return checked
}

// Available は、プール poolID の中を確認できなければ、その理由を返す。結果を Close まで使い回す。
// マウントしていないときと、ディレクトリがないときのほか、マウントが外れているかもしれない、空のディレクトリのときも確認できないとする。
func (c *Checker) Available(poolID string) error {
	if err, ok := c.pools[poolID]; ok {
		return err
	}
	err := c.checkAvailable(poolID)
	c.pools[poolID] = err

	return err
}

func (c *Checker) checkAvailable(poolID string) error {
	root, err := c.root(poolID, ".")
	if err != nil {
		return fmt.Errorf("failed to inspect pool %s: %w", poolID, err)
	}
	dir, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("failed to inspect pool %s: %w", poolID, err)
	}
	defer dir.Close()
	if _, err := dir.Readdirnames(1); errors.Is(err, io.EOF) {
		return fmt.Errorf("failed to inspect pool %s: %w", poolID, ErrPoolEmpty)
	} else if err != nil {
		return fmt.Errorf("failed to inspect pool %s: %w", poolID, err)
	}

	return nil
}
