package muxd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const crashLogSize = 1 << 20

// A failed archive leaves the only copy in the active file.
const retainedLogSize = 2 * crashLogSize

// rotateLog runs only after winning the endpoint lock. The spawner already
// opened path for append as both stdout and stderr. Keep that file in place
// (also required on Windows) so runtime panics still land in the current log.
// Preserve the recent tail before shortening a log, even on archive failure.
func rotateLog(path string, stderr *os.File) error {
	info, err := stderr.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	// A cleanly exiting predecessor can unlink even an empty inherited
	// log before releasing the endpoint lock. Leave any replacement intact.
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) || (err == nil && !os.SameFile(fi, info)) {
		return reconnectLog(path, os.Stdout, stderr)
	}
	if err != nil || info.Size() == 0 {
		return err
	}
	current, err := os.OpenFile(path, os.O_RDWR, 0)
	if os.IsNotExist(err) {
		return reconnectLog(path, os.Stdout, stderr)
	}
	if err != nil {
		return err
	}
	defer current.Close()
	fi, err = current.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(fi, info) {
		return reconnectLog(path, os.Stdout, stderr)
	}
	if err := archiveLog(path, current, fi.Size()); err != nil {
		if trimErr := trimLog(current, fi.Size()); trimErr != nil {
			return fmt.Errorf("%w (could not limit active log: %v)", err, trimErr)
		}
		return err // warn and keep this log on clean exit
	}
	return current.Truncate(0)
}

func archiveLog(path string, current *os.File, length int64) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crash-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	size := min(length, crashLogSize)
	_, err = io.CopyN(tmp, io.NewSectionReader(current, length-size, size), size)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path+".1")
}

// Copy the newest 2 MiB to the front only when the two regions are
// disjoint. A short write or failed sync leaves the original tail intact.
func trimLog(current *os.File, length int64) error {
	if length <= 2*retainedLogSize {
		return nil
	}
	tail := make([]byte, retainedLogSize)
	if _, err := current.ReadAt(tail, length-retainedLogSize); err != nil {
		return err
	}
	if _, err := current.WriteAt(tail, 0); err != nil {
		return err
	}
	if err := current.Sync(); err != nil {
		return err
	}
	return current.Truncate(retainedLogSize)
}
