//go:build linux || darwin

package history

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

type directory struct {
	fd  int
	uid uint32
}

func openDirectory(path string, create bool) (_ directory, err error) {
	if !filepath.IsAbs(path) || path != filepath.Clean(path) || path == "/" {
		return directory{}, errors.New("history directory must be a clean absolute path")
	}
	fd, err := unix.Open("/", dirFlags, 0)
	if err != nil {
		return directory{}, fmt.Errorf("open history root: %w", err)
	}
	defer func() {
		if err != nil {
			_ = unix.Close(fd)
		}
	}()
	uid := uint32(os.Geteuid())
	if err := checkDirectory(fd, uid, false); err != nil {
		return directory{}, err
	}
	parts := strings.Split(path[1:], "/")
	for i, part := range parts {
		next, err := unix.Openat(fd, part, dirFlags, 0)
		if create && errors.Is(err, unix.ENOENT) {
			if mkErr := unix.Mkdirat(fd, part, 0700); mkErr != nil && !errors.Is(mkErr, unix.EEXIST) {
				return directory{}, fmt.Errorf("create history directory: %w", mkErr)
			}
			if err := unix.Fsync(fd); err != nil {
				return directory{}, fmt.Errorf("sync history parent directory: %w", err)
			}
			next, err = unix.Openat(fd, part, dirFlags, 0)
		}
		if err != nil {
			return directory{}, fmt.Errorf("open history directory: %w", err)
		}
		_ = unix.Close(fd)
		fd = next
		if err := checkDirectory(fd, uid, i == len(parts)-1); err != nil {
			return directory{}, err
		}
	}
	return directory{fd: fd, uid: uid}, nil
}

func checkDirectory(fd int, uid uint32, leaf bool) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("inspect history directory: %w", err)
	}
	if leaf {
		if st.Uid != uid || st.Mode&07777 != 0700 {
			return errors.New("history directory must be owned by the current user with mode 0700")
		}
	} else if (st.Uid != uid && st.Uid != 0) ||
		(st.Mode&0022 != 0 && (st.Uid != 0 || st.Mode&unix.S_ISVTX == 0)) {
		return errors.New("history directory has an unsafe ancestor")
	}
	return nil
}

func (dir directory) close() { _ = unix.Close(dir.fd) }

func (dir directory) openFile(name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(dir.fd, name, flags|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, fmt.Errorf("open history file %s: %w", name, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("inspect history file %s: %w", name, err)
	}
	// An atomic update can unlink the old history file after we open it.
	safeLinks := st.Nlink == 1 || (name == fileName && st.Nlink == 0)
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != dir.uid || st.Mode&07777 != 0600 || !safeLinks {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("history file %s must be a regular file owned by the current user with mode 0600 and no other links", name)
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (dir directory) openHistory() (*os.File, error) { return dir.openFile(fileName, unix.O_RDONLY) }

func (dir directory) lock() (*os.File, error) {
	f, err := dir.openFile(".lock", unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("lock history: %w", err)
		}
		return f, nil
	}
}

func (dir directory) replace(data []byte) error {
	const tempfile = ".history.tmp"
	// The lock protects this name, including cleanup after an interrupted write.
	stale, err := dir.openFile(tempfile, unix.O_RDONLY)
	if err == nil {
		_ = stale.Close()
		if err := unix.Unlinkat(dir.fd, tempfile, 0); err != nil {
			return fmt.Errorf("remove stale history temporary file: %w", err)
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return err
	}
	f, err := dir.openFile(tempfile, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Unlinkat(dir.fd, tempfile, 0) }()
	_, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if err := unix.Renameat(dir.fd, tempfile, dir.fd, fileName); err != nil {
		return fmt.Errorf("replace history: %w", err)
	}
	if err := unix.Fsync(dir.fd); err != nil {
		return fmt.Errorf("sync history directory: %w", err)
	}
	return nil
}
