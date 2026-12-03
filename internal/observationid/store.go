package observationid

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

const keySize = 32
const keyName = "observation-id.key"

// Store derives observation IDs from an install-local secret.
type Store struct {
	secret *[keySize]byte
}

// Default opens the store under the user's OpenTracker config directory.
func Default() (*Store, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(home) {
		return nil, errors.New("observation ID home directory must be absolute")
	}
	return open(filepath.Join(home, ".config", "opentracker"), true)
}

// Open loads or creates the key in an absolute private directory. The parent
// directory must exist.
func Open(dir string) (*Store, error) {
	return open(dir, false)
}

// ID returns a versioned identifier, or an empty string if any input is missing.
func (s *Store) ID(provider, credential string) string {
	if s == nil || s.secret == nil || provider == "" || credential == "" {
		return ""
	}
	mac := hmac.New(sha256.New, s.secret[:])
	_, _ = mac.Write([]byte("opentracker:observation-id:v1\x00"))
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(provider)))
	_, _ = mac.Write(size[:])
	_, _ = mac.Write([]byte(provider))
	_, _ = mac.Write([]byte(credential))
	return "v1-" + hex.EncodeToString(mac.Sum(nil))
}
