package cursor

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"opentracker/internal/provider"
)

const maxAuthBytes = 64 << 10

var (
	jwtPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)
	userPattern    = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	errInvalidAuth = provider.WithFailure(provider.FailureAuth, errors.New("cursor-agent auth file has no usable access token; sign in with 'cursor-agent login'"))
	errExpiredAuth = provider.WithFailure(provider.FailureAuth, errors.New("cursor-agent session has expired or will expire soon; sign in with 'cursor-agent login'"))
	errReadAuth    = provider.WithFailure(provider.FailureAuth, errors.New("cannot read cursor-agent auth file"))
)

func authPath(configHome, home string, accountHome func() string) (string, error) {
	if !filepath.IsAbs(configHome) {
		if !filepath.IsAbs(home) {
			home = accountHome()
		}
		if !filepath.IsAbs(home) {
			return "", errors.New("cannot locate cursor-agent auth file")
		}
		configHome = filepath.Join(home, ".config")
	}
	return filepath.Join(configHome, "cursor", "auth.json"), nil
}

func loadSession() (string, error) {
	path, err := authPath(os.Getenv("XDG_CONFIG_HOME"), os.Getenv("HOME"), func() string {
		account, err := user.Current()
		if err != nil {
			return ""
		}
		return account.HomeDir
	})
	if err != nil {
		return "", err
	}
	return readSession(path, time.Now())
}

func readSession(path string, now time.Time) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNotConfigured
	}
	if err != nil {
		return "", errReadAuth
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxAuthBytes {
		return "", errReadAuth
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		return "", errReadAuth
	}
	body, err := io.ReadAll(io.LimitReader(file, maxAuthBytes+1))
	if err != nil || len(body) > maxAuthBytes {
		return "", errReadAuth
	}
	var auth struct {
		AccessToken string `json:"accessToken"`
	}
	if json.Unmarshal(body, &auth) != nil {
		return "", errInvalidAuth
	}
	return sessionCookie(strings.TrimSpace(auth.AccessToken), now)
}

func sessionCookie(token string, now time.Time) (string, error) {
	if !jwtPattern.MatchString(token) {
		return "", errInvalidAuth
	}
	parts := strings.Split(token, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errInvalidAuth
	}
	// Cursor verifies the token. These claims only select the cookie user ID and reject stale logins.
	var claims struct {
		Subject string   `json:"sub"`
		Expiry  *float64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Expiry == nil {
		return "", errInvalidAuth
	}
	parts = strings.Split(strings.TrimRight(claims.Subject, "|"), "|")
	id := parts[len(parts)-1]
	if !userPattern.MatchString(id) {
		return "", errInvalidAuth
	}
	if *claims.Expiry <= float64(now.Unix())+float64(now.Nanosecond())/1e9+60 {
		return "", errExpiredAuth
	}
	return "WorkosCursorSessionToken=" + id + "%3A%3A" + token, nil
}
