//go:build linux || darwin

package observationid

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

func open(dir string, defaults bool) (*Store, error) {
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || dir == "/" {
		return nil, errors.New("observation ID directory must be a clean absolute path")
	}
	fd, err := unix.Open("/", dirFlags, 0)
	if err != nil {
		return nil, fmt.Errorf("open observation ID root: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	uid := uint32(os.Geteuid())
	parts := strings.Split(dir[1:], "/")
	for i, part := range parts {
		last := i == len(parts)-1
		next, err := unix.Openat(fd, part, dirFlags, 0)
		if errors.Is(err, unix.ENOENT) && (last || (defaults && i == len(parts)-2)) {
			if err := unix.Mkdirat(fd, part, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
				return nil, fmt.Errorf("create observation ID directory: %w", err)
			}
			next, err = unix.Openat(fd, part, dirFlags, 0)
		}
		if err != nil {
			return nil, fmt.Errorf("open observation ID directory: %w", err)
		}
		_ = unix.Close(fd)
		fd = next
		var info unix.Stat_t
		if err := unix.Fstat(fd, &info); err != nil {
			return nil, fmt.Errorf("inspect observation ID directory: %w", err)
		}
		if last {
			if info.Uid != uid || info.Mode&07777 != 0700 {
				return nil, errors.New("observation ID directory must be owned by the current user with mode 0700")
			}
		} else if (info.Uid != uid && info.Uid != 0) ||
			(info.Mode&0022 != 0 && (info.Uid != 0 || info.Mode&unix.S_ISVTX == 0)) {
			return nil, errors.New("observation ID directory has an unsafe ancestor")
		}
	}

	store, err := readKey(fd, uid)
	if !errors.Is(err, unix.ENOENT) {
		return store, err
	}
	if err := createKey(fd); err != nil {
		return nil, err
	}
	return readKey(fd, uid)
}

func readKey(dir int, uid uint32) (*Store, error) {
	fd, err := unix.Openat(dir, keyName, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open observation ID key: %w", err)
	}
	file := os.NewFile(uintptr(fd), keyName)
	defer func() { _ = file.Close() }()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return nil, fmt.Errorf("inspect observation ID key: %w", err)
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Uid != uid || info.Mode&07777 != 0600 || info.Size != keySize || info.Nlink != 1 {
		return nil, errors.New("observation ID key must be a 32-byte regular file owned by the current user with mode 0600 and no other links")
	}
	var key [keySize + 1]byte
	n, err := io.ReadFull(file, key[:])
	if n != keySize || !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, errors.New("cannot read a 32-byte observation ID key")
	}
	secret := new([keySize]byte)
	copy(secret[:], key[:])
	return &Store{secret: secret}, nil
}

func createKey(dir int) error {
	var nonce [16]byte
	rand.Read(nonce[:])
	name := ".observation-id-" + hex.EncodeToString(nonce[:])
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0600)
	if err != nil {
		return fmt.Errorf("create temporary observation ID key: %w", err)
	}
	defer func() { _ = unix.Unlinkat(dir, name, 0) }()
	file := os.NewFile(uintptr(fd), name)
	defer func() { _ = file.Close() }()
	if err := file.Chmod(0600); err != nil {
		return fmt.Errorf("set observation ID key permissions: %w", err)
	}
	var key [keySize]byte
	rand.Read(key[:])
	if _, err := file.Write(key[:]); err != nil {
		return fmt.Errorf("write observation ID key: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync observation ID key: %w", err)
	}
	// Publish only a complete key. A concurrent creator may already have won.
	if err := publishKey(dir, name); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("publish observation ID key: %w", err)
	}
	if err := unix.Fsync(dir); err != nil {
		return fmt.Errorf("sync observation ID directory: %w", err)
	}
	return nil
}
