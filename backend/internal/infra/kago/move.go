package kago

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// Move は、録画ファイルの名前の付け直しで、記録を書き換えるまで元の名前も残しておく移動 (設計書 4.7)。
// 移す先の名前をハードリンクで作り、記録を書き換えたら Finish で元の名前を、書き換えられなければ Undo で移す先の名前を消す。
// どちらも呼ばずにプロセスが落ちても、記録のパスにはファイルがある。残った名前は、同じファイルの別の名前なので、消しても録画は残る。
//
// ハードリンクを作れないファイルシステムと、大文字と小文字や正規化だけを変えるときは、すぐに名前を変える。
type Move struct {
	store  *Store
	poolID string
	from   string
	to     string
	// linked は、移す先の名前がハードリンクで、元の名前も残していることを表す。
	linked bool
}

// To は、移した先のプール内の相対パス (/ 区切り)。
func (m *Move) To() string {
	return m.to
}

// BeginMove は、録画ファイル from を to (どちらもプール内の相対パス) に移す。元の名前は Finish まで残す。
// to に別のファイルがあれば、上書きせずに失敗する。
func (s *Store) BeginMove(poolID, from, to string) (*Move, error) {
	linked := false
	err := s.restore(poolID, from, to, func(root *os.Root, from, to string) error {
		var err error
		linked, err = linkOrRename(root, from, to)

		return err
	})
	if err != nil {
		return nil, err
	}

	return &Move{store: s, poolID: poolID, from: from, to: to, linked: linked}, nil
}

// Finish は、記録を書き換えた後に、元の名前を消す。元の名前のあったディレクトリが空になれば消す。
// 移した先の名前が、書き換えるまでの間に消されていれば、元の名前から移し直す。
func (m *Move) Finish() error {
	if !m.linked {
		return nil
	}
	root, err := m.store.openPool(m.poolID, m.from)
	if err != nil {
		return err
	}
	defer root.Close()
	switch _, err := root.Lstat(m.to); {
	case errors.Is(err, os.ErrNotExist):
		if err := root.MkdirAll(path.Dir(m.to), 0o755); err != nil {
			return fmt.Errorf("failed to create a directory in pool %s: %w", m.poolID, err)
		}
		if err := root.Rename(m.from, m.to); err != nil {
			return fmt.Errorf("failed to rename a file in pool %s: %w", m.poolID, err)
		}
	case err != nil:
		return fmt.Errorf("failed to inspect a file in pool %s: %w", m.poolID, err)
	case !exists(root, m.from):
	case !sameFile(root, m.from, m.to):
		return fmt.Errorf("failed to remove the old name of a file in pool %s: %q is not the same file as %q", m.poolID, m.from, m.to)
	default:
		if err := root.Remove(m.from); err != nil {
			return fmt.Errorf("failed to remove the old name of a file in pool %s: %w", m.poolID, err)
		}
	}
	removeEmptyParents(root, m.from)

	return nil
}

// Undo は、記録を書き換えられなかったときに、元の名前に戻す。
func (m *Move) Undo() error {
	if !m.linked {
		return m.store.Restore(m.poolID, m.to, m.from)
	}
	root, err := m.store.openPool(m.poolID, m.from)
	if err != nil {
		return err
	}
	defer root.Close()
	// 元の名前がなくなっていれば、移した先の名前だけが残っているので、消さずに戻す。
	if !exists(root, m.from) {
		return m.store.Restore(m.poolID, m.to, m.from)
	}
	// 移した先が、ほかのファイルに置き換わっていれば消さない。
	if !sameFile(root, m.from, m.to) {
		return nil
	}
	if err := root.Remove(m.to); err != nil {
		return fmt.Errorf("failed to remove the new name of a file in pool %s: %w", m.poolID, err)
	}
	removeEmptyParents(root, m.to)

	return nil
}

// linkOrRename は、from のハードリンクを to に作る。作れなければ名前を変える。to がハードリンクで、from も残っているかを返す。
// 前の付け直しが途中で落ちて、to に from のハードリンクが残っていれば、それを使う。to に別のファイルがあれば os.ErrExist を返す。
func linkOrRename(root *os.Root, from, to string) (bool, error) {
	if sameFile(root, from, to) {
		if distinctNames(root, from, to) {
			return true, nil
		}

		// 大文字と小文字や正規化だけを変えるときは、to が from 自身として見つかる。
		return false, root.Rename(from, to)
	}
	err := root.Link(from, to)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrExist) {
		return false, err
	}

	return false, root.Rename(from, to)
}

// distinctNames は、同じファイルを指す a と b が、片方を消してももう片方が残る、別々の名前かを返す。
// 大文字と小文字や正規化を区別しないファイルシステムでは、1 つの名前を a と b のどちらでも開けるので、
// ディレクトリの一覧に両方があるときだけ、別々の名前とする。確認できなければ、消さないよう、同じ名前とみなす。
func distinctNames(root *os.Root, a, b string) bool {
	dirA, err := root.Open(filepath.Dir(a))
	if err != nil {
		return false
	}
	defer dirA.Close()
	infoA, err := dirA.Stat()
	if err != nil {
		return false
	}
	infoB, err := root.Stat(filepath.Dir(b))
	if err != nil {
		return false
	}
	// シンボリックリンクや大文字と小文字の違いで、ディレクトリの書き方だけが違うことがあるので、パスではなく実体で見比べる。
	if !os.SameFile(infoA, infoB) {
		return true
	}
	names, err := dirA.Readdirnames(-1)

	return err == nil && filepath.Base(a) != filepath.Base(b) &&
		slices.Contains(names, filepath.Base(a)) && slices.Contains(names, filepath.Base(b))
}
