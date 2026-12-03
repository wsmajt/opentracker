package zai

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/zalando/go-keyring"
	"opentracker/internal/provider"
)

const EnvKey = "OPENTRACKER_ZAI_API_KEY"
const credentialID = "zai:api-key"

var ErrNotConfigured = errors.New("z.ai API key is not configured; run 'opentracker login zai' or set " + EnvKey)

type CredentialStore interface {
	Get(id string) (string, error)
	Put(id, value string) error
}

type keyringStore struct{}

func NewCredentialStore() CredentialStore { return keyringStore{} }

func (keyringStore) Get(id string) (string, error) { return keyring.Get("opentracker", id) }
func (keyringStore) Put(id, value string) error    { return keyring.Set("opentracker", id, value) }

func resolveKey(store CredentialStore) (string, error) {
	if key := strings.TrimSpace(os.Getenv(EnvKey)); key != "" {
		return key, nil
	}
	key, err := store.Get(credentialID)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotConfigured
	}
	if err != nil {
		return "", provider.WithFailure(provider.FailureKeyring, errors.New("cannot read the z.ai API key; unlock or configure the system keyring, or set "+EnvKey))
	}
	if key = strings.TrimSpace(key); key == "" {
		return "", ErrNotConfigured
	}
	return key, nil
}

func SaveKey(ctx context.Context, key string, store CredentialStore) error {
	return saveKey(ctx, key, store, nil)
}

func saveKey(ctx context.Context, key string, store CredentialStore, transport http.RoundTripper) error {
	p := &quotaProvider{key: strings.TrimSpace(key), transport: transport}
	body, err := p.Fetch(ctx)
	if err != nil {
		return err
	}
	if _, err := p.Parse(body); err != nil {
		return err
	}
	if err := store.Put(credentialID, p.key); err != nil {
		return errors.New("cannot save the z.ai API key; unlock or configure the system keyring")
	}
	return nil
}
