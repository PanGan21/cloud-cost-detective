package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Problem types of the connection endpoints (section 8.2).
const (
	ProblemInvalid       = "connection-invalid"
	ProblemNameTaken     = "connection-name-taken"
	ProblemLocalFilesOff = "local-files-off"
)

// NeedsLocalServer is the reason of a connection that reads local files on a server that does not bind to 127.0.0.1.
const NeedsLocalServer = "Needs a server on 127.0.0.1."

const (
	testLimit = 60 * time.Second
	maxName   = 64
	// maxInterval is the largest interval_hours of a connector with no own limit (section 5.9.2).
	maxInterval = 168
)

// Options are the parts of the workspace that the connections use.
type Options struct {
	Store   *storage.Store
	Ingest  *ingest.Ingester
	Jobs    *jobs.Queue
	Secrets *secrets.Store
	// Connectors are the built-in connectors. Each one must also implement Configurable.
	Connectors []Connector
	// Programs gives the connector programs that are on and whose Info passed (section 5.11.6). Each one must also
	// implement Configurable. Nil means none. The service calls it at each look-up, so an enable or a disable needs no
	// restart. A built-in connector with the same ID comes first.
	Programs func() []Connector
	// ProgramMissing gives the error of a connection whose program is not in Programs, for example of a program that
	// is off or whose files changed (section 5.11.2). Nil, or a nil result, gives the error of a program that is off.
	ProgramMissing func(ctx context.Context, name string) *domain.Error
	// ProgramReady checks the files of a program before a test or a fetch. Nil, or a nil result, means ready.
	ProgramReady func(ctx context.Context, name string) *domain.Error
	// LastProgram gives the program of the plugin name whose Info passed last in this process, also when it is no
	// longer on, or nil. A connection of a program that is not on gets its target and its type name from it.
	LastProgram func(name string) Connector
	// Analyze is the work of an analysis run. A fetch that commits data starts one or joins the run that waits.
	// A fetch of ccd fetch starts none, because the command starts one run after its last fetch.
	Analyze jobs.Func
	// Policies holds the files of docs/permissions.
	Policies fs.FS
	// Local is false when the server binds to an address other than 127.0.0.1.
	Local bool
	Log   *slog.Logger
	// Now is the clock of the fetches and the schedule. Nil gives the time of the computer. Tests set it.
	Now func() time.Time
}

// registered is one built-in connector with its description.
type registered struct {
	conn Connector
	cfg  Configurable
	desc Description
}

// Service keeps the connections of one workspace: their configuration, tests, fetches, and schedule (section 5.9).
type Service struct {
	opts Options
	list []registered
	byID map[string]registered
	now  func() time.Time
	// mu makes the changes of connections take turns, so that two changes never give one name to two connections.
	mu sync.Mutex
	// wake starts an examination of the scheduler, for example after the first passed test of a connection.
	wake chan struct{}
}

// New returns the service. It fails when a connector does not implement Configurable or two connectors have one ID.
func New(opts Options) (*Service, error) {
	s := &Service{opts: opts, byID: map[string]registered{}, now: func() time.Time { return time.Now().UTC() }, wake: make(chan struct{}, 1)}
	if opts.Now != nil {
		s.now = func() time.Time { return opts.Now().UTC() }
	}
	for _, c := range opts.Connectors {
		cfg, ok := c.(Configurable)
		if !ok {
			return nil, fmt.Errorf("the connector %s does not describe its fields", c.ID())
		}
		if _, dup := s.byID[c.ID()]; dup {
			return nil, fmt.Errorf("two connectors have the ID %s", c.ID())
		}
		r := s.register(c, cfg)
		s.list = append(s.list, r)
		s.byID[c.ID()] = r
	}
	return s, nil
}

func (s *Service) register(c Connector, cfg Configurable) registered {
	desc := cfg.Describe()
	if !s.opts.Local {
		desc = remoteDefaults(desc)
	}
	return registered{conn: c, cfg: cfg, desc: desc}
}

// find returns the built-in connector with the ID, else the program with the ID.
func (s *Service) find(id string) (registered, bool) {
	if r, ok := s.byID[id]; ok {
		return r, true
	}
	for _, r := range s.programs() {
		if r.conn.ID() == id {
			return r, true
		}
	}
	return registered{}, false
}

// programs returns the programs that are on. A program that does not implement Configurable is left out.
func (s *Service) programs() []registered {
	if s.opts.Programs == nil {
		return nil
	}
	var out []registered
	for _, c := range s.opts.Programs() {
		cfg, ok := c.(Configurable)
		if _, builtIn := s.byID[c.ID()]; !ok || builtIn {
			continue
		}
		out = append(out, s.register(c, cfg))
	}
	return out
}

// ConfigError is a config with fields that are not valid. The API gives 422 with the type connection-invalid.
type ConfigError struct {
	Errors []FieldError
}

func (e *ConfigError) Error() string {
	texts := make([]string, len(e.Errors))
	for i, f := range e.Errors {
		texts[i] = f.Text
	}
	return strings.Join(texts, " ")
}

// Fix is the fix of the first problem that has one.
func (e *ConfigError) Fix() string {
	for _, f := range e.Errors {
		if f.Fix != "" {
			return f.Fix
		}
	}
	return "Correct the value, then try again."
}

// fieldErrors joins the field errors of the checks, so that the user sees all problems at once (section 8.1).
// It returns another error as it is.
func fieldErrors(errs ...error) error {
	var all ConfigError
	for _, err := range errs {
		var c *ConfigError
		switch {
		case errors.As(err, &c):
			all.Errors = append(all.Errors, c.Errors...)
		case err != nil:
			return err
		}
	}
	if len(all.Errors) == 0 {
		return nil
	}
	return &all
}

func invalid(field, text, fix string) error {
	return &ConfigError{Errors: []FieldError{{Field: field, Text: text, Fix: fix}}}
}

// errConnectionNotFound is the error of a connection that does not exist or is deleted. It does not repeat the ID of the request.
func errConnectionNotFound() error {
	return domain.Errorf(domain.KindNotFound, "Open the list of connections to see the ones that exist.", "This connection does not exist. Maybe someone deleted it.")
}

func errConnectorNotFound() error {
	return domain.Errorf(domain.KindNotFound, "Open the list of connections to see the types that exist.", "This connection type does not exist.")
}

func errNameTaken() error {
	return &domain.Error{Kind: domain.KindConflict, Type: ProblemNameTaken, Detail: "A connection with this name exists.", Fix: "Use another name."}
}

// Info is one connector for GET /connectors.
type Info struct {
	ID                string
	Description       Description
	Permissions       []string
	AllowedOperations []Operation
	Produces          []domain.ImportKind
	Available         bool
	Reason            string
}

// Connectors returns the built-in connectors and the programs that are on.
func (s *Service) Connectors() []Info {
	all := append(slices.Clone(s.list), s.programs()...)
	out := make([]Info, len(all))
	for i, r := range all {
		reason := r.desc.Unavailable
		if reason == "" && r.desc.LocalOnly && !s.opts.Local {
			reason = NeedsLocalServer
		}
		out[i] = Info{
			ID: r.conn.ID(), Description: r.desc, Permissions: r.conn.Permissions(), AllowedOperations: r.conn.AllowedOperations(),
			Produces: r.conn.Produces(), Available: reason == "", Reason: reason,
		}
	}
	return out
}

// PolicyFile is the name of the permission policy of a connector in docs/permissions (sections 5.9.11 and 5.12.10),
// for example aws-export.md for aws_export.
func PolicyFile(id string) string { return strings.ReplaceAll(id, "_", "-") + ".md" }

// Policy returns the permission policy of a connector as text.
func (s *Service) Policy(id string) (string, error) {
	if _, ok := s.byID[id]; !ok || s.opts.Policies == nil {
		return "", errConnectorNotFound()
	}
	b, err := fs.ReadFile(s.opts.Policies, PolicyFile(id))
	if errors.Is(err, fs.ErrNotExist) {
		return "", errConnectorNotFound()
	}
	if err != nil {
		return "", fmt.Errorf("read the permission policy of %s: %w", id, err)
	}
	return string(b), nil
}

// Setup returns the steps and the files of the setup helper for a config (section 5.12.9). A missing key gets its
// default. A field with a value that is not valid gets its default too, and Invalid names it, so that the user gets
// steps while they type. A connector with no setup helper gives the error not found. Setup reads no external system
// and saves nothing.
func (s *Service) Setup(id string, config map[string]any) (Setup, error) {
	r, ok := s.find(id)
	if !ok {
		return Setup{}, errConnectorNotFound()
	}
	helper, ok := r.conn.(SetupHelper)
	if !ok {
		return Setup{}, domain.Errorf(domain.KindNotFound, "Open the setup steps of a billing connection.", "%s has no setup steps.", r.desc.Name)
	}
	valid, err := s.config(r, config, false)
	var invalid *ConfigError
	if errors.As(err, &invalid) && fieldsOnly(invalid.Errors, config) {
		rest := maps.Clone(config)
		for _, e := range invalid.Errors {
			delete(rest, e.Field)
		}
		valid, err = s.config(r, rest, false)
	}
	if err != nil {
		return Setup{}, err
	}
	setup := helper.Setup(valid, s.now())
	if invalid != nil {
		setup.Invalid = invalid.Errors
	}
	return setup, nil
}

// fieldsOnly reports whether each error names a key of config. An unknown key names no field, so it stays an error.
func fieldsOnly(errs []FieldError, config map[string]any) bool {
	for _, e := range errs {
		if _, ok := config[e.Field]; !ok || e.Field == "" {
			return false
		}
	}
	return true
}

// View is one connection with the values that the API and the CLI show.
type View struct {
	ID            string
	Connector     string
	Name          string
	Config        json.RawMessage
	IntervalHours int
	Ready         bool
	TestedAt      *time.Time
	Test          *TestResult
	// HasSecret is true for a connector with a secret field.
	HasSecret   bool
	SecretSet   bool
	SecretStore secrets.KeyStore
	// SecretEnv is the environment variable of the secret, for example CCD_SECRET_CONNECTION_<ID>_SECRET.
	SecretEnv string
	Target    string
	// ConnectorName is the name of the connector, for example "Prometheus". A connection of a program that is not on
	// has the name of the last Info of the program, else the plugin name.
	ConnectorName string
	FetchedTo     *time.Time
	NextFetchAt   *time.Time
	LastFetch     *storage.FetchRun
	Available     bool
	Reason        string
	CreatedAt     time.Time
	// WatchedMonths are the watched months of a billing or quick-start connection, oldest first, for example "2026-08".
	WatchedMonths []string
}

// Input is the body of a create or a change. A nil field keeps its value, or gets its default for a new connection.
type Input struct {
	Connector     string
	Name          *string
	IntervalHours *int
	Config        map[string]any
}

// List returns the connections that are not deleted, the oldest first.
func (s *Service) List(ctx context.Context) ([]View, error) {
	list, err := s.opts.Store.ListConnections(ctx, false)
	if err != nil {
		return nil, err
	}
	last, err := s.opts.Store.LastFetchRuns(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(list))
	for _, c := range list {
		v, err := s.view(ctx, c, last)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Get returns a connection that is not deleted. A connection of a program that is off has a reason.
func (s *Service) Get(ctx context.Context, id string) (View, error) {
	c, err := s.row(ctx, id)
	if err != nil {
		return View{}, err
	}
	last, err := s.opts.Store.LastFetchRuns(ctx)
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, c, last)
}

// row returns a connection that is not deleted.
func (s *Service) row(ctx context.Context, id string) (storage.Connection, error) {
	c, err := s.opts.Store.GetConnection(ctx, id)
	if errors.Is(err, storage.ErrNotFound) || err == nil && c.DeletedAt != nil {
		return storage.Connection{}, errConnectionNotFound()
	}
	return c, err
}

// active returns a connection that is not deleted, with its connector.
func (s *Service) active(ctx context.Context, id string) (storage.Connection, registered, error) {
	c, err := s.row(ctx, id)
	if err != nil {
		return storage.Connection{}, registered{}, err
	}
	r, ok := s.find(c.Connector)
	if !ok {
		if name, program := strings.CutPrefix(c.Connector, programPrefix); program {
			return storage.Connection{}, registered{}, s.programMissing(ctx, name)
		}
		return storage.Connection{}, registered{}, domain.Errorf(domain.KindUnsupported, "Use a version of ccd that can read this connection.",
			"%s", unknownConnector(c.Connector))
	}
	return c, r, nil
}

func (s *Service) view(ctx context.Context, c storage.Connection, last map[string]storage.FetchRun) (View, error) {
	v := View{
		ID: c.ID, Connector: c.Connector, Name: c.Name, Config: c.Config, IntervalHours: c.IntervalHours,
		TestedAt: c.TestedAt, FetchedTo: c.FetchedTo, CreatedAt: c.CreatedAt, SecretStore: secrets.StoreNone,
	}
	if c.TestResult != nil {
		t, err := decodeTest(c.TestResult)
		if err != nil {
			return View{}, fmt.Errorf("read the test of connection %s: %w", c.ID, err)
		}
		v.Test, v.Ready = &t, t.Ready()
	}
	if f, ok := last[c.ID]; ok {
		v.LastFetch = &f
	}
	r, ok := s.find(c.Connector)
	if !ok {
		v.Reason, v.ConnectorName = unknownConnector(c.Connector), c.Connector
		if name, program := strings.CutPrefix(c.Connector, programPrefix); program {
			e := s.programMissing(ctx, name)
			v.Reason, v.ConnectorName = e.Detail+" "+e.Fix, name
			s.lastProgram(&v, name)
		}
		return v, nil
	}
	v.Reason = s.unavailable(r, c.Config)
	v.Available = v.Reason == ""
	if months(c.Connector) {
		var err error
		if v.WatchedMonths, err = watchedMonths(c.Config, s.now()); err != nil {
			return View{}, fmt.Errorf("read the history of connection %s: %w", c.ID, err)
		}
	}
	v.Target, v.ConnectorName = r.cfg.Target(c.Config), r.desc.Name
	if v.HasSecret = hasSecret(r.desc); v.HasSecret {
		name := secrets.ConnectionSecret(c.ID)
		value, store, err := s.opts.Secrets.Get(name)
		if err != nil {
			return View{}, err
		}
		v.SecretSet, v.SecretStore, v.SecretEnv = value != "", store, secrets.EnvName(name)
	}
	if v.Ready && v.Available && c.IntervalHours > 0 {
		next := c.CreatedAt
		if v.TestedAt != nil {
			next = *v.TestedAt
		}
		if v.LastFetch != nil {
			next = nextFetch(*v.LastFetch, c.IntervalHours)
		}
		v.NextFetchAt = &next
	}
	return v, nil
}

// programPrefix starts the connector ID of a program (section 5.11.1).
const programPrefix = "custom."

// unknownConnector is the reason of a connection that this version of ccd cannot read, for example from a newer version.
func unknownConnector(id string) string {
	return "This version of ccd cannot read " + id + " connections."
}

// lastProgram gives a connection of a program that is not on the target and the type name of the last Info of the
// program. No code of the program runs.
func (s *Service) lastProgram(v *View, name string) {
	if s.opts.LastProgram == nil {
		return
	}
	cfg, ok := s.opts.LastProgram(name).(Configurable)
	if !ok {
		return
	}
	v.Target, v.ConnectorName = cfg.Target(v.Config), cfg.Describe().Name
}

// programMissing returns the error of a connection of the program name that is not on, for example "Needs the plugin
// cmdb." (section 5.11.1). It is a conflict, so the API gives 409.
func (s *Service) programMissing(ctx context.Context, name string) *domain.Error {
	if s.opts.ProgramMissing != nil {
		if e := s.opts.ProgramMissing(ctx, name); e != nil {
			return e
		}
	}
	return &domain.Error{Kind: domain.KindConflict, Detail: "Needs the plugin " + name + ".", Fix: "Enable it in Settings > Plugins."}
}

// programReady returns the error of a program connector whose files changed after the last scan, or nil.
func (s *Service) programReady(ctx context.Context, connector string) error {
	name, program := strings.CutPrefix(connector, programPrefix)
	if !program || s.opts.ProgramReady == nil {
		return nil
	}
	if e := s.opts.ProgramReady(ctx, name); e != nil {
		return e
	}
	return nil
}

// unavailable says why this server cannot use the connection, or is empty (section 5.9.2, "Local server only").
func (s *Service) unavailable(r registered, config json.RawMessage) string {
	if r.desc.Unavailable != "" {
		return r.desc.Unavailable
	}
	if !s.opts.Local && usesLocalFiles(r.desc, config) {
		return NeedsLocalServer
	}
	return ""
}

// requireAvailable fails with 403 local-files-off for a connection that reads local files on a server that does not bind to 127.0.0.1.
func (s *Service) requireAvailable(r registered, config json.RawMessage) error {
	reason := s.unavailable(r, config)
	switch {
	case reason == "":
		return nil
	case reason != NeedsLocalServer:
		return domain.Errorf(domain.KindUnsupported, "Use a connection type that this computer supports.", "%s", reason)
	}
	var values map[string]any
	if json.Unmarshal(config, &values) == nil && localAuth(r.desc, values) {
		// On this server, LocalOnly is true only for a connector with no other sign-in type (remoteDefaults).
		fix := "Start the server on 127.0.0.1."
		if !r.desc.LocalOnly {
			fix = "Start the server on 127.0.0.1, or use another sign-in type."
		}
		return &domain.Error{
			Kind: domain.KindForbidden, Type: ProblemLocalFilesOff, Fix: fix,
			Detail: "The " + r.desc.Name + " connection uses the sign-in of this computer. The server binds to an address other than 127.0.0.1, so it cannot use it.",
		}
	}
	fix := "Start the server on 127.0.0.1."
	if !r.desc.LocalOnly {
		fix = "Start the server on 127.0.0.1, or remove the CA file."
	}
	return &domain.Error{
		Kind: domain.KindForbidden, Type: ProblemLocalFilesOff, Fix: fix,
		Detail: "The " + r.desc.Name + " connection reads local files. The server binds to an address other than 127.0.0.1, so it cannot read them.",
	}
}

// Create saves a new connection with the defaults for the missing fields. It does not run a test.
func (s *Service) Create(ctx context.Context, in Input) (View, error) {
	r, ok := s.find(in.Connector)
	if !ok {
		return View{}, invalid("connector", "The connection type must be one of: "+strings.Join(s.ids(), ", ")+".", "Select one of these types.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	config, configErr := s.config(r, in.Config, true)
	interval := r.desc.DefaultIntervalHours
	if in.IntervalHours != nil {
		interval = *in.IntervalHours
	}
	var name string
	var nameCheck error
	if in.Name != nil {
		name, nameCheck = checkName(*in.Name)
	}
	if err := fieldErrors(nameCheck, checkInterval(r.desc, interval), configErr); err != nil {
		return View{}, err
	}
	if err := s.requireAvailable(r, config); err != nil {
		return View{}, err
	}
	if in.Name == nil {
		var err error
		if name, err = s.defaultName(ctx, r.desc.Name); err != nil {
			return View{}, err
		}
	}
	now := s.now()
	c := storage.Connection{ID: storage.NewID(), Connector: in.Connector, Name: name, Config: config, IntervalHours: interval, CreatedAt: now, UpdatedAt: now}
	if err := s.opts.Store.CreateConnection(ctx, c); err != nil {
		return View{}, nameErr(err)
	}
	return s.Get(ctx, c.ID)
}

// Change replaces the name, the interval, and the config of a connection. A nil field keeps its value. A change of the config clears the
// stored test. A change of the address or of the sign-in type deletes the stored secret: secretRemoved is then true.
func (s *Service) Change(ctx context.Context, id string, in Input) (v View, secretRemoved bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, r, err := s.active(ctx, id)
	if err != nil {
		return View{}, false, err
	}
	config := c.Config
	var configErr error
	if in.Config != nil {
		config, configErr = s.config(r, in.Config, false)
	}
	changed := c
	var nameCheck error
	if in.Name != nil {
		changed.Name, nameCheck = checkName(*in.Name)
	}
	if in.IntervalHours != nil {
		changed.IntervalHours = *in.IntervalHours
	}
	if err := fieldErrors(nameCheck, checkInterval(r.desc, changed.IntervalHours), configErr); err != nil {
		return View{}, false, err
	}
	if err := s.requireAvailable(r, config); err != nil {
		return View{}, false, err
	}
	changed.Config, changed.UpdatedAt = config, s.now()
	configChanged := !sameJSON(c.Config, config)
	if configChanged && hasSecret(r.desc) && secretReset(r.desc, c.Config, config) {
		removed, err := s.eraseSecret(id)
		if err != nil {
			return View{}, false, err
		}
		secretRemoved = removed
	}
	if err := s.opts.Store.UpdateConnection(ctx, changed, configChanged); err != nil {
		return View{}, false, nameErr(err)
	}
	v, err = s.Get(ctx, id)
	return v, secretRemoved, err
}

// eraseSecret deletes the stored secret. It reports whether a stored secret existed. A secret from the
// environment stays, because the user sets it for the process (section 5.9.2).
func (s *Service) eraseSecret(id string) (bool, error) {
	name := secrets.ConnectionSecret(id)
	_, store, err := s.opts.Secrets.Get(name)
	if err != nil {
		return false, err
	}
	if store != secrets.StoreKeychain && store != secrets.StoreFile {
		return false, nil
	}
	return true, s.opts.Secrets.Erase(name)
}

func (s *Service) config(r registered, values map[string]any, create bool) (json.RawMessage, error) {
	if values == nil {
		values = map[string]any{}
	}
	config, errs := normalize(r.cfg, r.desc, values, create)
	if len(errs) > 0 {
		return nil, &ConfigError{Errors: errs}
	}
	return config, nil
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}

func nameErr(err error) error {
	if errors.Is(err, storage.ErrNameTaken) {
		return errNameTaken()
	}
	return err
}

func (s *Service) ids() []string {
	all := append(slices.Clone(s.list), s.programs()...)
	out := make([]string, len(all))
	for i, r := range all {
		out[i] = r.conn.ID()
	}
	return out
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxName {
		return "", invalid("name", "The name must have 1 to 64 characters.", "Type a name of 1 to 64 characters.")
	}
	return name, nil
}

// intervalFix is the fix of an interval that is not valid. 0 means that the schedule does not fetch.
const intervalFix = "Use 0 to fetch only when you start it, or a number of hours in the range."

func checkInterval(d Description, hours int) error {
	limit := d.MaxIntervalHours
	if limit <= 0 {
		limit = maxInterval
	}
	if hours >= 0 && hours <= limit {
		return nil
	}
	if limit >= maxInterval {
		return invalid("interval_hours", fmt.Sprintf("The interval must be a whole number of hours from 0 to %d.", limit), intervalFix)
	}
	values := make([]string, limit+1)
	for i := range values {
		values[i] = strconv.Itoa(i)
	}
	list := strings.Join(values, ", ")
	if len(values) > 1 {
		list = strings.Join(values[:len(values)-1], ", ") + ", or " + values[len(values)-1]
	}
	return invalid("interval_hours", "The interval must be "+list+" hours for "+d.Name+".", intervalFix)
}

// defaultName is the name of the connector, with a number for a second connection, for example "Prometheus 2".
func (s *Service) defaultName(ctx context.Context, base string) (string, error) {
	list, err := s.opts.Store.ListConnections(ctx, false)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, c := range list {
		taken[strings.ToLower(c.Name)] = true
	}
	name := base
	for n := 2; taken[strings.ToLower(name)]; n++ {
		name = fmt.Sprintf("%s %d", base, n)
	}
	return name, nil
}

// article is "An" for a name that starts with a vowel, for example "An Azure cost totals", else "A".
func article(name string) string {
	if name != "" && strings.ContainsRune("AEIOU", rune(name[0])) {
		return "An"
	}
	return "A"
}

// maxSecret is the size limit of the secret of a connector that examines the form of its secret (section 5.12.4, rule 7).
const maxSecret = 16 * 1024

// SetSecret stores the secret of a connection and clears its stored test.
func (s *Service) SetSecret(ctx context.Context, id, value string) (View, error) {
	return s.changeSecret(ctx, id, func(c storage.Connection, r registered, name string) error {
		if err := checkSecret(r, value); err != nil {
			return err
		}
		stored, err := normalizeSecret(c, r, value)
		if err != nil {
			return err
		}
		_, err = s.opts.Secrets.Set(name, stored)
		return err
	})
}

// checkSecret examines the secret before the store saves it. The texts never repeat the secret.
func checkSecret(r registered, value string) error {
	checker, ok := r.conn.(SecretChecker)
	switch {
	case ok && len(value) > maxSecret:
		return invalid("secret", "The secret must have at most 16 KB.", "Check that you copied only the secret.")
	case ok:
		if e := checker.CheckSecret(value); e != nil {
			return invalid("secret", e.Text, e.Fix)
		}
		return nil
	case value == "":
		return invalid("secret", "The password or the token must not be empty.", "Paste the password or the token.")
	}
	return nil
}

// normalizeSecret gives the form of the secret that the store keeps, for example only the query of a SAS URL.
func normalizeSecret(c storage.Connection, r registered, value string) (string, error) {
	n, ok := r.conn.(SecretNormalizer)
	if !ok {
		return value, nil
	}
	return n.NormalizeSecret(c.Config, value)
}

// RemoveSecret deletes the secret of a connection and clears its stored test.
func (s *Service) RemoveSecret(ctx context.Context, id string) (View, error) {
	return s.changeSecret(ctx, id, func(_ storage.Connection, _ registered, name string) error {
		_, store, err := s.opts.Secrets.Get(name)
		if err != nil {
			return err
		}
		if store == secrets.StoreEnv {
			return secrets.EnvError(name)
		}
		return s.opts.Secrets.Erase(name)
	})
}

func (s *Service) changeSecret(ctx context.Context, id string, change func(c storage.Connection, r registered, name string) error) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, r, err := s.active(ctx, id)
	if err != nil {
		return View{}, err
	}
	if !hasSecret(r.desc) {
		return View{}, invalid("secret", article(r.desc.Name)+" "+r.desc.Name+" connection has no secret.", "Do not store a secret for this connection.")
	}
	if err := change(c, r, secrets.ConnectionSecret(id)); err != nil {
		return View{}, err
	}
	if err := s.opts.Store.ClearConnectionTest(ctx, id, s.now()); err != nil {
		return View{}, err
	}
	return s.Get(ctx, id)
}

// Test runs the test of a connection with a time limit of 60 seconds and stores its result (section 5.9.2).
func (s *Service) Test(ctx context.Context, id string) (TestResult, error) {
	c, r, err := s.active(ctx, id)
	if err != nil {
		return TestResult{}, err
	}
	if err := s.programReady(ctx, c.Connector); err != nil {
		return TestResult{}, err
	}
	if err := s.requireAvailable(r, c.Config); err != nil {
		return TestResult{}, err
	}
	conn, err := s.connection(c)
	if err != nil {
		return TestResult{}, err
	}
	tctx, cancel := context.WithTimeout(ctx, testLimit)
	result, err := r.conn.Test(tctx, conn)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return TestResult{}, ctx.Err()
		}
		line := TestLine{State: TestFailed, Text: "The test took more than 60 seconds.", Fix: "Try again later.", Transient: true}
		if !errors.Is(err, context.DeadlineExceeded) {
			e := failure(err, r.desc)
			line = TestLine{State: TestFailed, Text: e.Detail, Fix: e.Fix, Transient: IsTransient(err)}
		}
		result = TestResult{Lines: []TestLine{line}}
	}
	result = keepReady(c.TestResult, result)
	stored, err := encodeTest(result)
	if err != nil {
		return TestResult{}, err
	}
	// A change during the test makes its result old, so the connection does not store it.
	saved, err := s.opts.Store.SetConnectionTest(ctx, id, stored, s.now(), c.UpdatedAt)
	if err != nil {
		return TestResult{}, err
	}
	if saved && result.Ready() {
		// A new connection fetches at once after its first passed test (section 5.9.4).
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return result, nil
}

// keepReady keeps the ready state of a connection after a failure that can pass at the next try, for example a 5xx
// answer (section 5.9.2). When the earlier test was ready and each failed line is transient, these lines become
// warnings.
func keepReady(earlier json.RawMessage, result TestResult) TestResult {
	if result.Ready() || earlier == nil {
		return result
	}
	before, err := decodeTest(earlier)
	if err != nil || !before.Ready() {
		return result
	}
	for _, l := range result.Lines {
		if l.State == TestFailed && !l.Transient {
			return result
		}
	}
	lines := slices.Clone(result.Lines)
	for i := range lines {
		if lines[i].State == TestFailed {
			lines[i].State = TestWarning
		}
	}
	return TestResult{Lines: lines}
}

// connection returns the connection for a connector, with its secret.
func (s *Service) connection(c storage.Connection) (Connection, error) {
	secret, _, err := s.opts.Secrets.Get(secrets.ConnectionSecret(c.ID))
	if err != nil {
		return Connection{}, err
	}
	return Connection{ID: c.ID, Connector: c.Connector, Name: c.Name, Config: c.Config, Secret: secret, Others: s.others(c.ID)}, nil
}

// others returns the connections other than id that are not deleted, with the billing accounts of their active records.
func (s *Service) others(id string) func(ctx context.Context) ([]Other, error) {
	return func(ctx context.Context) ([]Other, error) {
		list, err := s.opts.Store.ListConnections(ctx, false)
		if err != nil {
			return nil, err
		}
		accounts, err := s.opts.Store.ConnectionAccounts(ctx)
		if err != nil {
			return nil, err
		}
		var out []Other
		for _, c := range list {
			if c.ID != id {
				out = append(out, Other{ID: c.ID, Connector: c.Connector, Name: c.Name, Config: c.Config, Accounts: accounts[c.ID]})
			}
		}
		return out, nil
	}
}

// failure gives an error of a test or a fetch the text of the user. A request that the guard blocked names the connector (section 5.9.5, rule 6).
func failure(err error, d Description) *domain.Error {
	if errors.Is(err, ErrBlocked) {
		return BlockedError(d.Name)
	}
	if e, ok := domain.AsError(err); ok {
		return e
	}
	return domain.Errorf(domain.KindUpstream, "Try again. If the problem stays, report it with this message.", "%s", sentence(err.Error()))
}

// sentence makes an error text a sentence with a capital letter and a full stop.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "The connection failed."
	}
	text = strings.ToUpper(text[:1]) + text[1:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

// storedLine is one line of a stored test result.
type storedLine struct {
	State TestState `json:"state"`
	Text  string    `json:"text"`
	Fix   string    `json:"fix,omitempty"`
	Field string    `json:"field,omitempty"`
	Value string    `json:"value,omitempty"`
	// Transient keeps the line in the stored test, so that a later test can keep the ready state.
	Transient bool `json:"transient,omitempty"`
}

func encodeTest(t TestResult) (json.RawMessage, error) {
	lines := make([]storedLine, len(t.Lines))
	for i, l := range t.Lines {
		lines[i] = storedLine(l)
	}
	return json.Marshal(lines)
}

func decodeTest(b json.RawMessage) (TestResult, error) {
	var lines []storedLine
	if err := json.Unmarshal(b, &lines); err != nil {
		return TestResult{}, err
	}
	t := TestResult{Lines: make([]TestLine, len(lines))}
	for i, l := range lines {
		t.Lines[i] = TestLine(l)
	}
	return t, nil
}

// Remove marks a connection as deleted and cancels its fetch that waits or runs. The user can restore it until
// the next delete of a connection or the next server start. Thus it first removes the earlier deleted connections.
func (s *Service) Remove(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, _, err := s.active(ctx, id); err != nil {
		return err
	}
	if err := s.purgeDeleted(ctx); err != nil {
		return err
	}
	if err := s.opts.Store.DeleteConnection(ctx, id, s.now()); err != nil {
		return err
	}
	return s.cancelFetch(ctx, id)
}

// Purge deletes a connection permanently at once, with its secret and its fetch rows. Its imports stay.
func (s *Service) Purge(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, _, err := s.active(ctx, id); err != nil {
		return err
	}
	return s.purge(ctx, []string{id})
}

// Restore undoes the latest delete of a connection.
func (s *Service) Restore(ctx context.Context, id string) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.cancelFetch(ctx, id); err != nil {
		return View{}, err
	}
	if err := s.opts.Store.RestoreConnection(ctx, id); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return View{}, errConnectionNotFound()
		}
		if errors.Is(err, storage.ErrNameTaken) {
			// The deleted connection cannot get another name, so the fix names the other connection.
			return View{}, &domain.Error{Kind: domain.KindConflict, Type: ProblemNameTaken, Detail: "Another connection has this name.",
				Fix: "Rename that connection, then undo the delete again."}
		}
		return View{}, err
	}
	return s.Get(ctx, id)
}

// PurgeDeleted deletes the deleted connections permanently, for example at the server start.
func (s *Service) PurgeDeleted(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.purgeDeleted(ctx)
}

func (s *Service) purgeDeleted(ctx context.Context) error {
	ids, err := s.opts.Store.DeletedConnectionIDs(ctx)
	if err != nil {
		return err
	}
	return s.purge(ctx, ids)
}

// purge removes the secrets first, so that no secret stays when its connection is gone. Only a connection type
// with a secret field calls the secret store, so a computer with no working keychain can still purge the others.
func (s *Service) purge(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if err := s.cancelFetch(ctx, id); err != nil {
			return err
		}
		c, err := s.opts.Store.GetConnection(ctx, id)
		if err != nil {
			return err
		}
		// A connection type of another version of ccd can have a secret.
		if r, known := s.find(c.Connector); known && !hasSecret(r.desc) {
			continue
		}
		if err := s.opts.Secrets.Erase(secrets.ConnectionSecret(id)); err != nil {
			return err
		}
	}
	return s.opts.Store.PurgeConnections(ctx, ids)
}

// cancelFetch cancels the fetches of the connection that wait or run, and waits until they stop. It also waits for
// a fetch that an earlier cancel stopped, so that its last fetch_run row is saved before a purge or a new fetch.
func (s *Service) cancelFetch(ctx context.Context, id string) error {
	for {
		j, ok := s.opts.Jobs.LiveForKey(domain.JobConnectorFetch, id)
		if !ok {
			return nil
		}
		// A conflict means that the job stopped after LiveForKey.
		if _, err := s.opts.Jobs.Cancel(ctx, j.ID); err != nil && !isConflict(err) {
			return err
		}
		if _, err := s.opts.Jobs.Wait(ctx, j.ID); err != nil {
			return err
		}
	}
}

func isConflict(err error) bool {
	e, ok := domain.AsError(err)
	return ok && e.Kind == domain.KindConflict
}
