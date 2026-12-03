package antigravity

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const Name = "antigravity"

var ErrNotConfigured = errors.New("agy was not found on PATH; install Antigravity CLI and sign in there")
var ErrUnsupported = errors.New("reading Antigravity usage requires agy 1.5.22 or later")
var ErrUnsupportedPlatform = errors.New("this platform does not support Antigravity usage")
var ErrUnresolvable = errors.New("could not resolve or start agy; check the Antigravity CLI installation")

type antigravityProvider struct{}

func init() {
	provider.Register(Name, func(*config.Config) (provider.Provider, error) {
		return antigravityProvider{}, nil
	})
}

func (antigravityProvider) Name() string { return Name }

func (antigravityProvider) Fetch(ctx context.Context) (string, error) {
	if !supportsProcessGroups {
		return "", ErrUnsupportedPlatform
	}
	binary, err := exec.LookPath("agy")
	if errors.Is(err, exec.ErrNotFound) {
		return "", ErrNotConfigured
	}
	if err != nil || !filepath.IsAbs(binary) {
		return "", ErrUnresolvable
	}
	workDir, err := os.MkdirTemp("", "opentracker-agy-")
	if err != nil {
		return "", errors.New("could not create a temporary directory for agy")
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	emptyPath := filepath.Join(workDir, "bin")
	if err := os.Mkdir(emptyPath, 0o700); err != nil {
		return "", errors.New("could not prepare an empty PATH for agy")
	}
	disabled := filepath.Join(emptyPath, "disabled")
	env := []string{
		"AGY_CLI_DISABLE_AUTO_UPDATE=true",
		"PATH=" + emptyPath,
		"BROWSER=" + disabled,
		"SHELL=" + disabled,
		"EDITOR=" + disabled,
		"VISUAL=" + disabled,
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	versionCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	version, err := run(versionCtx, binary, workDir, env, 1024, "--version")
	cancel()
	if err != nil {
		return "", err
	}
	if !supportedVersion(version) {
		return "", ErrUnsupported
	}
	usageCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return run(usageCtx, binary, workDir, env, 1<<20, "usage", "--output-format", "json")
}

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func supportedVersion(version string) bool {
	parts := versionPattern.FindStringSubmatch(strings.TrimSpace(version))
	if parts == nil {
		return false
	}
	var numbers [3]uint64
	for i := range numbers {
		n, err := strconv.ParseUint(parts[i+1], 10, 64)
		if err != nil {
			return false
		}
		numbers[i] = n
	}
	major, minor, patch := numbers[0], numbers[1], numbers[2]
	return major > 1 || major == 1 && (minor > 5 || minor == 5 && patch >= 22)
}

var errOutputLimit = errors.New("agy returned too much output")
