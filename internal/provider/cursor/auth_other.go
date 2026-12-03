//go:build !linux

package cursor

import "errors"

func loadSession() (string, error) {
	return "", errors.New("Cursor usage is available only on Linux")
}
