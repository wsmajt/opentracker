//go:build !linux && !darwin

package observationid

import "errors"

func open(string, bool) (*Store, error) {
	return nil, errors.New("secure observation ID storage is unavailable on this platform")
}
