package connectors

import (
	"encoding/json"
	"time"
)

// Configurable gives the fields and the rules of a connector (sections 5.9.2 and 8.2). Each built-in connector
// implements it. The core fills in the defaults, rejects unknown keys, and checks the types of the fields and the
// address rules of section 10.1, item 11. Check adds the rules of the connector.
type Configurable interface {
	Describe() Description
	// Check returns the problems of a config that has all keys and values of the right types, for example a
	// missing user name for basic sign-in. It returns nil for a valid config.
	Check(config json.RawMessage) []FieldError
	// Target is the place of a valid config in plain words, for example "127.0.0.1:9090", "Context prod-eks",
	// or "/var/run/docker.sock".
	Target(config json.RawMessage) string
}

// Description tells the user and the core about a connector. GET /connectors returns it.
type Description struct {
	Name        string // for example "Prometheus"
	Description string // one sentence about what the connector reads
	Fields      []Field
	// DefaultIntervalHours is the interval of a new connection: 24, or 1 for Docker.
	DefaultIntervalHours int
	// MaxIntervalHours is the largest interval: 168, or 2 for Docker.
	MaxIntervalHours int
	// LocalOnly is true for a connector that reads local files or sockets, so it needs a server on 127.0.0.1.
	LocalOnly bool
	// Unavailable says why the connector cannot run on this computer, for example Docker on Windows. Empty when it can.
	Unavailable string
	// Group is the group of the connector in the UI. Empty means usage.
	Group Group
	// LocalAuth are the values of the select field auth that use the sign-in of this computer, for example "profile".
	// They need a server on 127.0.0.1 (section 5.12.4, rule 1). On another server, a new connection gets the first
	// other option of auth as its default. A connector with only such options is then not available.
	LocalAuth []string
}

// Group is the group of a connector in the UI (section 8.2).
type Group string

const (
	GroupUsage      Group = "usage"
	GroupBilling    Group = "billing"
	GroupQuickStart Group = "quick_start"
	// GroupProgram is the group of the connector programs (section 5.11.6).
	GroupProgram Group = "program"
)

func (Group) Values() []Group {
	return []Group{GroupUsage, GroupBilling, GroupQuickStart, GroupProgram}
}

// FieldType tells the UI how to show a field (section 8.2).
type FieldType string

const (
	FieldText    FieldType = "text"
	FieldURL     FieldType = "url"
	FieldPath    FieldType = "path"
	FieldSelect  FieldType = "select"
	FieldList    FieldType = "list"
	FieldQueries FieldType = "queries"
	// FieldNumber is a whole number from Min to Max. The config holds it as a JSON number.
	FieldNumber FieldType = "number"
	// FieldSecret is the password or the token. The secret store holds it, never the config.
	FieldSecret FieldType = "secret"
)

func (FieldType) Values() []FieldType {
	return []FieldType{FieldText, FieldURL, FieldPath, FieldSelect, FieldList, FieldQueries, FieldNumber, FieldSecret}
}

// Field is one field of the config of a connector.
//
// The core checks the value of each type: text, path, and select are strings, a select value is one of Options,
// url follows the address rules, list is a list of strings, and number is a whole number from Min to Max. The
// connector checks the items of a queries field.
type Field struct {
	Name  string // the JSON name, for example "url"
	Label string // for example "Address"
	Type  FieldType
	// Default is the value of a missing key: a string, a list of strings, an int for a number, or for queries the
	// list of the connector. A secret field has no default.
	Default  any
	Help     string
	Required bool
	// LocalPath is true for a path on this computer, for example ca_file. A non-empty value needs a server on 127.0.0.1.
	LocalPath bool
	Options   []string // the values of a select field
	// Capitals is true for a code in capitals, for example a currency. The core changes a text value to capitals.
	Capitals bool
	Min, Max int // the range of a number field
	// When shows the field only for some values of other fields, for example {"auth": ["access_key"]}. The core
	// keeps and checks a hidden field as usual. The connector ignores it.
	When map[string][]string
	// SecretBound is true when the stored secret belongs to the value, so that a change deletes the secret, for
	// example auth or access_key_id (section 5.12.4, rule 8).
	SecretBound bool
}

// FieldError is one problem of a config. Text names the field and the rule, never the value, for example
// "The address must not contain a user name or a password." Fix is optional.
type FieldError struct {
	Field string
	Text  string
	Fix   string
}

// SecretChecker is an optional interface of a Configurable connector. PUT /connections/{id}/secret calls it before
// it stores the secret (section 5.12.4, rule 7). The core first refuses a secret of more than 16 KB.
type SecretChecker interface {
	// CheckSecret returns the problem of a secret with the wrong form, or nil. The text never repeats the secret, for
	// example "The secret is not a SAS token." The secret has no space at the start or the end. It can be empty.
	CheckSecret(secret string) *FieldError
}

// SecretNormalizer is an optional interface of a SecretChecker. After CheckSecret, PUT /connections/{id}/secret
// calls it with the config of the connection and stores the secret that it returns (section 5.12.4, rule 7).
type SecretNormalizer interface {
	// NormalizeSecret returns the form of the secret to store, or a *ConfigError when the secret does not fit the
	// config. The text never repeats the secret.
	NormalizeSecret(config json.RawMessage, secret string) (string, error)
}

// SetupHelper is an optional interface of a Configurable connector: the setup helper of section 5.12.9.
// POST /connectors/{id}/setup and ccd connections setup call it. Only the billing and quick-start connectors have it.
type SetupHelper interface {
	// Setup returns the steps and the files for a valid config with all keys. The connector shows an empty field as
	// a placeholder in capitals, for example BUCKET. now is the current time in UTC, for example for the expiry date
	// of a SAS token. Setup reads no external system.
	Setup(config json.RawMessage, now time.Time) Setup
}

// Setup is the result of the setup helper.
type Setup struct {
	Steps []SetupStep
	Files []SetupFile
	// Invalid are the fields whose values are not valid. The steps show their placeholders.
	Invalid []FieldError
}

// SetupStep is one numbered step. Copy is the command or the policy that the user can copy, or empty.
type SetupStep struct {
	Text string
	Copy string
}

// SetupFile is a file that the user needs for the steps, for example aws-read-policy.json.
type SetupFile struct {
	Name string
	Text string
}
