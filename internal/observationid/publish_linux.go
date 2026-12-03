package observationid

import "golang.org/x/sys/unix"

func publishKey(dir int, name string) error {
	return unix.Renameat2(dir, name, dir, keyName, unix.RENAME_NOREPLACE)
}
