package durablefile

import (
	"errors"
	"os"
	"path/filepath"
)

// ReplaceFile durably replaces one owned file through a same-directory staging
// file: create, owner-only chmod, write, sync, close, rename, then directory
// sync. If an operation before publication fails and staging cleanup fails too,
// the returned error preserves both causes.
func ReplaceFile(root, temporaryPrefix, finalName string, raw []byte) error {
	return replaceFile(root, temporaryPrefix, finalName, raw, (*os.File).Sync, os.Remove)
}

func replaceFile(root, temporaryPrefix, finalName string, raw []byte, syncFile func(*os.File) error, removeFile func(string) error) error {
	temporary, err := CreateOwnerOnlyTemp(root, temporaryPrefix)
	if err != nil {
		return err
	}
	path := temporary.Name()
	if err = temporary.Chmod(0o600); err == nil {
		_, err = temporary.Write(raw)
	}
	if err == nil {
		err = syncFile(temporary)
	}
	closeErr := temporary.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(path, filepath.Join(root, finalName))
	}
	if err != nil {
		if removeErr := removeFile(path); removeErr != nil {
			return errors.Join(err, removeErr)
		}
		return err
	}
	return SyncDirectory(root)
}
