// Package atomicfile writes files so that a reader sees the old content or the new, never a
// partial file: evidence, JUnit, baselines and snapshots are read long after the run that
// wrote them, and a crash or a full disk mid-write must not leave one half written.
package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
)

// Write writes data to path atomically, creating path's directory if needed. The data goes
// to a temporary file in the same directory, is synced to disk, then renamed over path. An
// existing path that is read-only is not replaced: it was made read-only on purpose.
func Write(path string, data []byte, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if _, statErr := os.Stat(path); statErr == nil {
		f, err := os.OpenFile(path, os.O_WRONLY, 0) // no O_TRUNC: only proves it may be replaced
		if err != nil {
			return err
		}
		f.Close()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err = os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
