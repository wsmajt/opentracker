//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package antigravity

import "context"

const supportsProcessGroups = false

func run(context.Context, string, string, []string, int, ...string) (string, error) {
	return "", ErrUnsupportedPlatform
}
