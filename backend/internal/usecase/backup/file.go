package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"filippo.io/age"
)

// fileMode は、バックアップのファイルの許可。バックアップには秘密情報が入るので、持ち主だけが読めるようにする。
const backupFileMode = 0o600

// WriteFile は、Write の出力を path に書く。path と同じディレクトリの一時ファイルに書き、書き終えたら path に置く (publish)。
// 途中で失敗したら、一時ファイルを消す。path が既にあれば、上書きせずに誤りにする。
// 一時ファイルの名前は . で始めるので、古いファイルを消すとき (Prune) に、書きかけのファイルを選ばない。
func WriteFile(ctx context.Context, opts *WriteOptions, path string, recipients []age.Recipient) (*WriteResult, error) {
	if _, err := os.Lstat(path); err == nil {
		return nil, fmt.Errorf("the backup file %s already exists", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return nil, fmt.Errorf("failed to create the backup file: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(backupFileMode); err != nil {
		return nil, fmt.Errorf("failed to restrict the permission of the backup file: %w", err)
	}
	result, err := Write(ctx, opts, tmp, recipients)
	if err != nil {
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("failed to flush the backup file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("failed to close the backup file: %w", err)
	}
	if err := publish(tmp.Name(), path); err != nil {
		return nil, err
	}
	ok = true

	return result, nil
}

// publish は、書き終えた一時ファイル tmp を path に置く。確認してから置くまでの間に、ほかの書き手が path に作ったファイルを
// 上書きしないよう、ハードリンクで path を作り (あれば失敗する)、一時ファイルの名前を消す (#2724)。
// ハードリンクを作れないファイルシステムでは、確認してから名前を変えて置く。
func publish(tmp, path string) error {
	err := os.Link(tmp, path)
	switch {
	case err == nil:
		_ = os.Remove(tmp)

		return nil
	case errors.Is(err, os.ErrExist):
		return fmt.Errorf("the backup file %s already exists", path)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return fmt.Errorf("failed to check the backup file %s: %w", path, err)
		}

		return fmt.Errorf("the backup file %s already exists", path)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("failed to rename the backup file: %w", err)
	}

	return nil
}
