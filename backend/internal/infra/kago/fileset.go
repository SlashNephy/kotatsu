package kago

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// ErrPoolEmpty は、プールのディレクトリに何もないことを表す。ディスクがマウントされていないマウントポイントかもしれないので、
// ファイルが見つからなくても、ないとは言い切れない。
var ErrPoolEmpty = errors.New("the pool directory is empty; it may not be mounted")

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
	for _, recorded := range s.names[foldName(location.Path)] {
		same, err := checker.sameEntry(location, recorded)
		if same {
			return true, nil
		}
		if unknown == nil {
			unknown = err
		}
	}

	return false, unknown
}

// foldName は、パスのファイル名の、大文字と小文字と Unicode の正規化をそろえて返す。
func foldName(rel string) string {
	return strings.ToLower(norm.NFC.String(path.Base(rel)))
}

// directory は、確認したディレクトリ。err は、確認できなかった理由。
type directory struct {
	info os.FileInfo
	err  error
}

// sameEntry は、見つけたファイル found と、foldName の同じ recorded が、同じディレクトリの同じ名前のファイルかを返す。
// 名前の付け直しの途中で落ちて別のディレクトリに残ったハードリンクは、消しても元のファイルが残るので、同じとはみなさない (設計書 4.7)。
func (c *Checker) sameEntry(found, recorded Location) (bool, error) {
	if err := c.available(recorded.PoolID); err != nil {
		return false, err
	}
	foundDir := c.directory(found.PoolID, path.Dir(found.Path))
	if foundDir.err != nil {
		return false, foundDir.err
	}
	recordedDir := c.directory(recorded.PoolID, path.Dir(recorded.Path))
	switch {
	case errors.Is(recordedDir.err, os.ErrNotExist):
		return false, nil
	case recordedDir.err != nil:
		return false, recordedDir.err
	case !os.SameFile(foundDir.info, recordedDir.info):
		return false, nil
	case path.Base(found.Path) == path.Base(recorded.Path):
		return true, nil
	}

	// 同じディレクトリなので、どちらの名前も、見つけたファイルのプールで確認する。
	return c.SameFile(found.PoolID, found.Path, path.Join(path.Dir(found.Path), path.Base(recorded.Path)))
}

// directory は、プール poolID のディレクトリ dir を確認する。同じディレクトリは 1 回だけ確認し、結果を Close まで使い回す。
func (c *Checker) directory(poolID, dir string) directory {
	key := Location{PoolID: poolID, Path: dir}
	if checked, ok := c.directories[key]; ok {
		return checked
	}
	checked := directory{info: nil, err: nil}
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

// available は、プール poolID の中を確認できなければ、その理由を返す。結果を Close まで使い回す。
func (c *Checker) available(poolID string) error {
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
