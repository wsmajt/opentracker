package observationid

import "golang.org/x/sys/unix"

func publishKey(dir int, name string) error {
	return unix.RenameatxNp(dir, name, dir, keyName, unix.RENAME_EXCL)
}
