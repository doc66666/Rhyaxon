// Package checkpoint publishes fully written state files.
package checkpoint

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

// Replace publishes a closed, synced file in the same directory as path.
// The caller retains responsibility for removing a temporary file on error.
func Replace(tmp, path string) error {
	// On Windows even a short-lived reader without FILE_SHARE_DELETE can
	// prevent replacing the checkpoint. Retry the same synced file only.
	// Never unlink the last good checkpoint or replay the worker operation.
	err := os.Rename(tmp, path)
	if runtime.GOOS == "windows" {
		for _, delay := range []time.Duration{5, 10, 20, 40, 80, 120} {
			if !errors.Is(err, os.ErrPermission) && !errors.Is(err, syscall.Errno(32)) && !errors.Is(err, syscall.Errno(33)) {
				break
			}
			time.Sleep(delay * time.Millisecond)
			err = os.Rename(tmp, path)
		}
	}
	return err
}
