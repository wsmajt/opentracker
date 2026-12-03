package deepseek

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/zalando/go-keyring"
	"opentracker/internal/provider"
)

const EnvKey = "OPENTRACKER_DEEPSEEK_API_KEY"
const credentialService = "opentracker"
const credentialID = "deepseek:api-key"

var ErrNotConfigured = errors.New("DeepSeek API key is not configured; run 'opentracker login deepseek' or set " + EnvKey)

type CredentialStore interface {
	Put(id, value string) error
	Get(id string) (string, error)
}

type keyringStore struct{}

func NewCredentialStore() CredentialStore { return keyringStore{} }

func (keyringStore) Put(id, value string) error    { return keyring.Set(credentialService, id, value) }
func (keyringStore) Get(id string) (string, error) { return keyring.Get(credentialService, id) }

func resolveKey(store CredentialStore) (string, error) {
	if key := strings.TrimSpace(os.Getenv(EnvKey)); key != "" {
		return key, nil
	}
	key, err := store.Get(credentialID)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return "", provider.WithFailure(provider.FailureKeyring, errors.New("cannot read the DeepSeek API key; unlock or configure the system keyring, or set "+EnvKey))
	}
	if key := strings.TrimSpace(key); err == nil && key != "" {
		return key, nil
	}
	return "", ErrNotConfigured
}

func SaveKey(ctx context.Context, key string, store CredentialStore) error {
	return saveKey(ctx, key, store, nil)
}

func saveKey(ctx context.Context, key string, store CredentialStore, transport http.RoundTripper) error {
	p := &deepSeekProvider{key: strings.TrimSpace(key), transport: transport}
	body, err := p.Fetch(ctx)
	if err != nil {
		return err
	}
	if _, err := p.Parse(body); err != nil {
		return err
	}
	if err := store.Put(credentialID, p.key); err != nil {
		return errors.New("cannot save the DeepSeek API key; unlock or configure the system keyring")
	}
	return nil
}
