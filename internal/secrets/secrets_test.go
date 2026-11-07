package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// fakeKeychain is a keychain in memory. With broken, each call fails, as on a computer with no keychain.
type fakeKeychain struct {
	items  map[string]string
	broken bool
	// setFails makes only Set fail, for example with a timeout.
	setFails bool
	// limit is the largest secret that the keychain takes, or 0 for no limit.
	limit int
}

func (k *fakeKeychain) Get(service, user string) (string, error) {
	if k.broken {
		return "", errors.New("no keychain")
	}
	v, ok := k.items[service+"|"+user]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return v, nil
}

func (k *fakeKeychain) Set(service, user, password string) error {
	if k.broken {
		return errors.New("no keychain")
	}
	if k.setFails {
		return errors.New("timeout")
	}
	if k.limit > 0 && len(password) > k.limit {
		return keyring.ErrSetDataTooBig
	}
	k.items[service+"|"+user] = password
	return nil
}

func (k *fakeKeychain) Delete(service, user string) error {
	if k.broken {
		return errors.New("no keychain")
	}
	if _, ok := k.items[service+"|"+user]; !ok {
		return keyring.ErrNotFound
	}
	delete(k.items, service+"|"+user)
	return nil
}

func newStore(t *testing.T, k *fakeKeychain, env map[string]string) *Store {
	t.Helper()
	return &Store{dir: t.TempDir(), keychain: k, getenv: func(name string) string { return env[name] }}
}

func TestKeychainFirstThenFile(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}}
	s := newStore(t, k, nil)
	if v, store, err := s.Get(AIKey); err != nil || v != "" || store != StoreNone {
		t.Fatalf("got %q %s %v", v, store, err)
	}
	if store, err := s.Set(AIKey, "k1"); err != nil || store != StoreKeychain {
		t.Fatalf("got %s %v", store, err)
	}
	if k.items["cloud-cost-detective|"+filepath.Join(s.dir, "ai_api_key")] != "k1" {
		t.Fatalf("the keychain item has the wrong name: %v", k.items)
	}
	if _, err := os.Stat(filepath.Join(s.dir, FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a save to the keychain wrote secrets.yaml")
	}
	if v, store, _ := s.Get(AIKey); v != "k1" || store != StoreKeychain {
		t.Fatalf("got %q %s", v, store)
	}
	if err := s.Delete(AIKey); err != nil || len(k.items) != 0 {
		t.Fatalf("got %v, %v", k.items, err)
	}
}

func TestFileWhenNoKeychain(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}, broken: true}
	s := newStore(t, k, nil)
	if store, err := s.Set(AIKey, "k2"); err != nil || store != StoreFile {
		t.Fatalf("got %s %v", store, err)
	}
	info, err := os.Stat(filepath.Join(s.dir, FileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("got %v, %v", info, err)
	}
	if v, store, err := s.Get(AIKey); err != nil || v != "k2" || store != StoreFile {
		t.Fatalf("got %q %s %v", v, store, err)
	}
	// A keychain that works again takes the key, and the file copy goes.
	k.broken = false
	if store, err := s.Set(AIKey, "k3"); err != nil || store != StoreKeychain {
		t.Fatalf("got %s %v", store, err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the old key stays in secrets.yaml")
	}
}

func TestEnvironmentFirst(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}}
	s := newStore(t, k, map[string]string{"CCD_SECRET_AI_API_KEY": "from-env"})
	if v, store, _ := s.Get(AIKey); v != "from-env" || store != StoreEnv {
		t.Fatalf("got %q %s", v, store)
	}
	for _, err := range []error{func() error { _, err := s.Set(AIKey, "x"); return err }(), s.Delete(AIKey)} {
		if e, ok := domain.AsError(err); !ok || e.Kind != domain.KindConflict {
			t.Fatalf("got %v", err)
		}
	}
}

func TestFileStoreOnly(t *testing.T) {
	t.Setenv(StoreEnvVar, "file")
	s := New(t.TempDir())
	if s.keychain != nil {
		t.Fatal("CCD_SECRET_STORE=file still uses the keychain")
	}
	if store, err := s.Set(AIKey, "k4"); err != nil || store != StoreFile {
		t.Fatalf("got %s %v", store, err)
	}
	if err := os.Chmod(filepath.Join(s.dir, FileName), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(AIKey); err == nil {
		t.Fatal("a secrets.yaml that other users can read is used")
	}
}

func TestDeleteFailsWhenTheKeychainFails(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}, broken: true}
	s := newStore(t, k, nil)
	if _, err := s.Set(AIKey, "k"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(AIKey); err == nil {
		t.Fatal("a keychain error is hidden")
	}
	if v, _, _ := s.Get(AIKey); v != "" {
		t.Fatal("the key stays in secrets.yaml")
	}
}

func TestTooLongForTheKeychain(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}, limit: 10}
	s := newStore(t, k, nil)
	if store, err := s.Set(AIKey, "a-very-long-key"); err != nil || store != StoreFile {
		t.Fatalf("got %s %v", store, err)
	}
	if note, err := s.Note(AIKey); err != nil || note != TooLongNote {
		t.Fatalf("got %q %v", note, err)
	}
	if _, err := s.Set(AIKey, "short"); err != nil {
		t.Fatal(err)
	}
	if note, _ := s.Note(AIKey); note != "" {
		t.Fatalf("the note stays: %q", note)
	}
}

func TestUnknownStoreValueIsRefused(t *testing.T) {
	t.Setenv(StoreEnvVar, "keychain-only")
	s := New(t.TempDir())
	if _, _, err := s.Get(AIKey); err == nil {
		t.Fatal("an unknown CCD_SECRET_STORE value is accepted")
	}
}

func TestFallbackToTheFileRemovesTheOldKeychainKey(t *testing.T) {
	for _, k := range []*fakeKeychain{{items: map[string]string{}, limit: 10}, {items: map[string]string{}}} {
		s := newStore(t, k, nil)
		if _, err := s.Set(AIKey, "old"); err != nil {
			t.Fatal(err)
		}
		k.setFails = k.limit == 0
		if store, err := s.Set(AIKey, "a-new-key-that-is-long"); err != nil || store != StoreFile {
			t.Fatalf("got %s %v", store, err)
		}
		if v, store, _ := s.Get(AIKey); v != "a-new-key-that-is-long" || store != StoreFile {
			t.Fatalf("the old key stays in the keychain: got %q from %s", v, store)
		}
	}
}

func TestSecretsFileErrorDoesNotQuoteTheFile(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}, broken: true}
	s := newStore(t, k, nil)
	if err := os.WriteFile(filepath.Join(s.dir, FileName), []byte("ai_api_key: [sk-secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(AIKey); err == nil || strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("got %v", err)
	}
}

func TestEraseWithNoWorkingKeychain(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}, broken: true}
	s := newStore(t, k, nil)
	name := ConnectionSecret("c1")
	if _, err := s.Set(name, "pw"); err != nil {
		t.Fatal(err)
	}
	if err := s.Erase(name); err != nil {
		t.Fatal(err)
	}
	if v, _, err := s.Get(name); err != nil || v != "" {
		t.Fatalf("got %q, %v", v, err)
	}
	if err := s.Erase(ConnectionSecret("c2")); err != nil {
		t.Fatal(err)
	}
}

func TestEraseDeletesTheKeychainItem(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}}
	s := newStore(t, k, nil)
	name := ConnectionSecret("c1")
	if _, err := s.Set(name, "pw"); err != nil {
		t.Fatal(err)
	}
	if err := s.Erase(name); err != nil || len(k.items) != 0 {
		t.Fatalf("got %v, %v", k.items, err)
	}
}

func TestForgetDeletesEachConnectionSecret(t *testing.T) {
	k := &fakeKeychain{items: map[string]string{}}
	s := newStore(t, k, nil)
	for _, name := range []string{AIKey, ConnectionSecret("c1"), ConnectionSecret("c2")} {
		if _, err := s.Set(name, "v"); err != nil {
			t.Fatal(err)
		}
	}
	other := newStore(t, k, nil)
	if _, err := other.Set(ConnectionSecret("c1"), "v"); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget([]string{"c1", "c2", "c3"}); err != nil {
		t.Fatal(err)
	}
	// Only the item of the other workspace stays.
	if _, ok := k.items[service+"|"+other.account(ConnectionSecret("c1"))]; len(k.items) != 1 || !ok {
		t.Fatalf("got %v", k.items)
	}
}
