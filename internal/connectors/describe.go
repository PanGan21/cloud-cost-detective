package connectors

import "encoding/json"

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
	// FieldSecret is the password or the token. The secret store holds it, never the config.
	FieldSecret FieldType = "secret"
)

func (FieldType) Values() []FieldType {
	return []FieldType{FieldText, FieldURL, FieldPath, FieldSelect, FieldList, FieldQueries, FieldSecret}
}

// Field is one field of the config of a connector.
//
// The core checks the value of each type: text, path, and select are strings, a select value is one of Options,
// url follows the address rules, and list is a list of strings. The connector checks the items of a queries field.
type Field struct {
	Name  string // the JSON name, for example "url"
	Label string // for example "Address"
	Type  FieldType
	// Default is the value of a missing key: a string, a list of strings, or for queries the list of the connector.
	// A secret field has no default.
	Default  any
	Help     string
	Required bool
	// LocalPath is true for a path on this computer, for example ca_file. A non-empty value needs a server on 127.0.0.1.
	LocalPath bool
	Options   []string // the values of a select field
	// Capitals is true for a code in capitals, for example a currency. The core changes a text value to capitals.
	Capitals bool
}

// FieldError is one problem of a config. Text names the field and the rule, never the value, for example
// "The address must not contain a user name or a password." Fix is optional.
type FieldError struct {
	Field string
	Text  string
	Fix   string
}
