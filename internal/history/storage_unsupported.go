//go:build !linux && !darwin

package history

import (
	"errors"
	"os"
)

type directory struct{}

var errUnsupported = errors.New("private history storage requires Linux or macOS")

func openDirectory(string, bool) (directory, error) { return directory{}, errUnsupported }
func (directory) close()                            {}
func (directory) openHistory() (*os.File, error)    { return nil, errUnsupported }
func (directory) lock() (*os.File, error)           { return nil, errUnsupported }
func (directory) replace([]byte) error              { return errUnsupported }
