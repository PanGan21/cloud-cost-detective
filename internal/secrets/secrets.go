// Package secrets keeps the secrets of a workspace, for example the API key
// of the AI provider (section 10.1). It reads a secret from the environment,
// then from the OS keychain, then from the file secrets.yaml in the
// workspace. The database never holds a secret.
package secrets

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// KeyStore is the place that holds a secret.
type KeyStore string

const (
	StoreNone     KeyStore = "none"
	StoreEnv      KeyStore = "env"
	StoreKeychain KeyStore = "keychain"
	StoreFile     KeyStore = "file"
)

func (KeyStore) Values() []KeyStore { return []KeyStore{StoreNone, StoreEnv, StoreKeychain, StoreFile} }

// AIKey is the name of the API key of the AI provider.
const AIKey = "ai_api_key"

const (
	// service is the keychain service of all items of the tool.
	service = "cloud-cost-detective"
	// FileName is the file store in the workspace folder.
	FileName = "secrets.yaml"
	// envPrefix starts the environment variable of each secret, for example CCD_SECRET_AI_API_KEY.
	envPrefix = "CCD_SECRET_"
	// StoreEnvVar set to "file" makes the tool use only the file store. Tests and the container image set it.
	StoreEnvVar = "CCD_SECRET_STORE"
)

// names lists all secrets, so that the deletion of a workspace removes each keychain item.
var names = []string{AIKey}

// Keychain is the OS keychain. Each call can fail when the computer has no keychain.
type Keychain interface {
	Get(service, user string) (string, error)
	Set(service, user, password string) error
	Delete(service, user string) error
}

// keychainTimeout stops a keychain call that waits too long, for example for a prompt of the Secret Service.
const keychainTimeout = 5 * time.Second

type osKeychain struct{}

// timed runs a keychain call with keychainTimeout. A call that does not end in time continues, but the tool does not wait for it.
func timed(fn func() (string, error)) (string, error) {
	type result struct {
		v   string
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := fn()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-time.After(keychainTimeout):
		return "", errors.New("the keychain did not answer in 5 seconds")
	}
}

func (osKeychain) Get(service, user string) (string, error) {
	return timed(func() (string, error) { return keyring.Get(service, user) })
}

func (osKeychain) Set(service, user, password string) error {
	_, err := timed(func() (string, error) { return "", keyring.Set(service, user, password) })
	return err
}

func (osKeychain) Delete(service, user string) error {
	_, err := timed(func() (string, error) { return "", keyring.Delete(service, user) })
	return err
}

// Store reads and writes the secrets of one workspace.
type Store struct {
	dir      string
	keychain Keychain
	getenv   func(string) string
	// err is a configuration error that each call returns, for example a CCD_SECRET_STORE value that is not known.
	err error
}

// New returns the secret store of the workspace in dir, which must be an
// absolute path. With CCD_SECRET_STORE=file, the store never calls the keychain.
func New(dir string) *Store {
	s := &Store{dir: dir, keychain: osKeychain{}, getenv: os.Getenv}
	switch v := os.Getenv(StoreEnvVar); v {
	case "":
	case "file":
		s.keychain = nil
	default:
		s.err = domain.Errorf(domain.KindInvalid, "Set "+StoreEnvVar+" to file, or remove it.", "%s has the value %q. The only value is file.", StoreEnvVar, v)
	}
	return s
}

// NewWithKeychain returns the secret store of the workspace in dir with another keychain, for example a fake in a test.
func NewWithKeychain(dir string, k Keychain) *Store {
	s := New(dir)
	s.keychain = k
	return s
}

// ConnectionSecret is the name of the secret of a connection (section 5.9.2).
func ConnectionSecret(id string) string { return "connection_" + id + "_secret" }

// EnvName is the environment variable of a secret, for example CCD_SECRET_CONNECTION_<ID>_SECRET.
func EnvName(name string) string { return envName(name) }

func envName(name string) string { return envPrefix + strings.ToUpper(name) }

// noteName is the entry in secrets.yaml that says why the file holds a secret and not the keychain.
func noteName(name string) string { return name + "_note" }

// TooLongNote is the note of a secret that is too long for the keychain of macOS.
const TooLongNote = "The key is too long for the macOS keychain, so secrets.yaml in the workspace holds it."

// account is the keychain account of a secret: the workspace folder and the secret name.
func (s *Store) account(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) path() string { return filepath.Join(s.dir, FileName) }

// Get returns a secret and the store that holds it. A secret that no store
// holds gives an empty value and StoreNone.
func (s *Store) Get(name string) (string, KeyStore, error) {
	if s.err != nil {
		return "", StoreNone, s.err
	}
	if v := s.getenv(envName(name)); v != "" {
		return v, StoreEnv, nil
	}
	if s.keychain != nil {
		// Each error other than "not found" means that no keychain is available, so the file store applies.
		if v, err := s.keychain.Get(service, s.account(name)); err == nil && v != "" {
			return v, StoreKeychain, nil
		}
	}
	values, err := s.readFile()
	if err != nil {
		return "", StoreNone, err
	}
	if v := values[name]; v != "" {
		return v, StoreFile, nil
	}
	return "", StoreNone, nil
}

// Note says why secrets.yaml holds a secret and not the keychain, or is empty.
func (s *Store) Note(name string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	values, err := s.readFile()
	if err != nil {
		return "", err
	}
	if values[name] == "" {
		return "", nil
	}
	return values[noteName(name)], nil
}

// EnvError is the error of a change to a secret that the environment sets.
func EnvError(name string) error { return errFromEnv(name) }

// errFromEnv is the error of a change to a secret that the environment sets.
func errFromEnv(name string) error {
	return domain.Errorf(domain.KindConflict, "Change or remove the environment variable, then start ccd again.",
		"The environment variable %s sets this secret. The tool cannot change it.", envName(name))
}

// Set stores a secret in the keychain, or in secrets.yaml when no keychain is available.
func (s *Store) Set(name, value string) (KeyStore, error) {
	if s.err != nil {
		return StoreNone, s.err
	}
	if s.getenv(envName(name)) != "" {
		return StoreNone, errFromEnv(name)
	}
	var note string
	if s.keychain != nil {
		err := s.keychain.Set(service, s.account(name), value)
		if err == nil {
			// An older copy in the file must not stay on the disk.
			return StoreKeychain, s.changeFile(func(values map[string]string) { delete(values, name); delete(values, noteName(name)) })
		}
		if errors.Is(err, keyring.ErrSetDataTooBig) {
			note = TooLongNote
		}
		// Get reads the keychain first, so an older key must not stay there when the new key goes to the file.
		if derr := s.deleteKeychainItem(name); derr != nil {
			if old, gerr := s.keychain.Get(service, s.account(name)); gerr == nil && old != "" {
				return StoreNone, derr
			}
		}
	}
	return StoreFile, s.changeFile(func(values map[string]string) {
		values[name] = value
		delete(values, noteName(name))
		if note != "" {
			values[noteName(name)] = note
		}
	})
}

// Delete removes a secret from secrets.yaml and from the keychain. A keychain
// error other than "not found" fails the delete, because the item can still exist.
func (s *Store) Delete(name string) error {
	if s.err != nil {
		return s.err
	}
	if s.getenv(envName(name)) != "" {
		return errFromEnv(name)
	}
	if err := s.changeFile(func(values map[string]string) { delete(values, name); delete(values, noteName(name)) }); err != nil {
		return err
	}
	return s.deleteKeychainItem(name)
}

// Erase removes a stored secret from secrets.yaml and from the keychain, for
// example at the permanent delete of a connection. It ignores the environment,
// because the tool cannot change it. It calls the keychain delete only for an
// item that the keychain holds, so a computer with no working keychain can erase.
func (s *Store) Erase(name string) error {
	if s.err != nil {
		return s.err
	}
	if err := s.changeFile(func(values map[string]string) { delete(values, name); delete(values, noteName(name)) }); err != nil {
		return err
	}
	if !s.inKeychain(name) {
		return nil
	}
	return s.deleteKeychainItem(name)
}

// inKeychain reports whether the keychain holds the secret. A keychain error counts as no item, as in Get.
func (s *Store) inKeychain(name string) bool {
	if s.keychain == nil {
		return false
	}
	v, err := s.keychain.Get(service, s.account(name))
	return err == nil && v != ""
}

func (s *Store) deleteKeychainItem(name string) error {
	if s.keychain == nil {
		return nil
	}
	if err := s.keychain.Delete(service, s.account(name)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return domain.Errorf(domain.KindUpstream, "Delete the item \""+s.account(name)+"\" of the service \""+service+"\" in the keychain, or set "+StoreEnvVar+"=file on a computer with no keychain.",
			"The keychain did not delete the secret: %v.", err)
	}
	return nil
}

// Forget removes the keychain items of the workspace: the fixed secrets and
// the secret of each connection ID. The deletion of the workspace folder
// removes secrets.yaml.
func (s *Store) Forget(connectionIDs []string) error {
	if s.err != nil {
		return s.err
	}
	var errs []error
	all := slices.Clone(names)
	for _, id := range connectionIDs {
		all = append(all, ConnectionSecret(id))
	}
	for _, name := range all {
		errs = append(errs, s.deleteKeychainItem(name))
	}
	return errors.Join(errs...)
}

// readFile returns the secrets in secrets.yaml. It refuses a file that other users can read.
func (s *Store) readFile() (map[string]string, error) {
	info, err := os.Stat(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", s.path(), err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return nil, domain.Errorf(domain.KindForbidden, "Run \"chmod 600 "+s.path()+"\" and try again.",
			"The file %s has the permission %04o. Other users can read it, so the tool does not use it.", s.path(), perm)
	}
	data, err := os.ReadFile(s.path())
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", s.path(), err)
	}
	values := map[string]string{}
	if err := yaml.Unmarshal(data, &values); err != nil {
		// The parse error can quote the file, which holds secrets, so the message does not include it.
		return nil, domain.Errorf(domain.KindInvalid, "Delete it and store the key again.", "The file %s is not valid.", s.path())
	}
	return values, nil
}

// changeFile changes the secrets in secrets.yaml. It writes a new file with
// the permission 0600 and puts it in place in one step. A change that leaves
// no secret removes the file.
func (s *Store) changeFile(change func(map[string]string)) error {
	values, err := s.readFile()
	if err != nil {
		return err
	}
	change(values)
	if len(values) == 0 {
		if err := os.Remove(s.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", s.path(), err)
		}
		return nil
	}
	data, err := yaml.Marshal(values)
	if err != nil {
		return fmt.Errorf("write %s: %w", s.path(), err)
	}
	return storage.WritePrivateFile(s.path(), data)
}
