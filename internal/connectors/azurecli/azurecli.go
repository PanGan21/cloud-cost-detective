// Package azurecli gets an access token from the Azure CLI (section 5.12.4, rule 4).
// The Azure billing export and the Azure cost totals use it.
package azurecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// Resources of the tokens.
const (
	Storage    = "https://storage.azure.com/"
	Management = "https://management.azure.com/"
)

const (
	commandTimeout = 30 * time.Second
	// renewBefore is the time before the expiry at which the source runs az again.
	renewBefore = 5 * time.Minute
)

var (
	// ErrNotInstalled is the error when no az command is in PATH.
	ErrNotInstalled = errors.New("the Azure CLI is not installed")
	// ErrNoToken is the error of a command that failed or gave no token. It never holds the output of az.
	ErrNoToken = errors.New("the Azure CLI did not give a token")
)

// Source gives the token of one resource. It keeps the token in memory only, for one test or one fetch.
type Source struct {
	resource string
	now      func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

// New returns a source of tokens for the resource, for example Storage.
func New(resource string) *Source {
	return &Source{resource: resource, now: time.Now}
}

// Token returns a token that is valid for at least 5 more minutes. It runs az when it has no such token.
func (s *Source) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && s.expires.Sub(s.now()) >= renewBefore {
		return s.token, nil
	}
	token, expires, err := s.run(ctx)
	if err != nil {
		return "", err
	}
	s.token, s.expires = token, expires
	return token, nil
}

// run starts az with a fixed list of arguments and no shell.
func (s *Source) run(ctx context.Context) (string, time.Time, error) {
	path, err := exec.LookPath("az")
	if err != nil {
		return "", time.Time{}, ErrNotInstalled
	}
	cctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "account", "get-access-token", "--resource", s.resource, "--output", "json")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", time.Time{}, ctx.Err()
		}
		return "", time.Time{}, ErrNoToken
	}
	return parse(out.Bytes())
}

// output holds the fields of the output of az account get-access-token.
type output struct {
	AccessToken string          `json:"accessToken"`
	ExpiresOn   string          `json:"expiresOn"`  // local time, for example "2026-11-14 13:00:00.000000"
	ExpiresOnTS json.RawMessage `json:"expires_on"` // seconds since 1970, in Azure CLI 2.54 and later
}

func parse(b []byte) (string, time.Time, error) {
	var o output
	if err := json.Unmarshal(b, &o); err != nil || o.AccessToken == "" {
		return "", time.Time{}, ErrNoToken
	}
	expires, ok := epoch(o.ExpiresOnTS)
	if !ok {
		t, err := time.ParseInLocation("2006-01-02 15:04:05.999999", o.ExpiresOn, time.Local)
		if err != nil {
			return "", time.Time{}, ErrNoToken
		}
		expires = t
	}
	return o.AccessToken, expires, nil
}

// epoch reads expires_on, a number or a text with a number.
func epoch(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, false
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		text = string(raw)
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}
