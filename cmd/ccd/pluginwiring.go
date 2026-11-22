package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/program"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/wasmrule"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/yamlrule"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// pluginChecks validate the rule key of each rule type at each scan and install.
func pluginChecks() map[plugins.Type]plugins.Check {
	return map[plugins.Type]plugins.Check{
		plugins.TypeYAMLRule: yamlrule.Check,
		plugins.TypeWASMRule: wasmrule.Check,
	}
}

// pluginRuntime joins the plugins of section 5.11 to one open workspace: the rule plugins to the analysis runs and
// the connector programs to the connections.
type pluginRuntime struct {
	host  *plugins.Host
	store *storage.Store
	log   *slog.Logger

	mu sync.Mutex
	// wasm is the WASM rule host. It starts at the first WASM rule.
	wasm *wasmrule.Host
	// programs holds the programs that are on and whose Info passed, by plugin name.
	programs map[string]loadedProgram
	// last holds the last program of each plugin name whose Info passed, also after it is no longer on. A connection
	// of a program that is off gets its target and its type name from it.
	last map[string]*program.Program
	// failed holds the time of the last start of each program that is on and did not start, by plugin name.
	failed map[string]time.Time
	// load starts the programs that were on at the open of the workspace. Other callers wait until it ends.
	load sync.Once
}

// retryWait is the time between two starts of a program that did not start, so that a broken program does not
// start at each look-up of the connections.
const retryWait = time.Minute

// loadedProgram is a program with the plugin hash of its start.
type loadedProgram struct {
	prog *program.Program
	hash string
}

func newPluginRuntime(host *plugins.Host, store *storage.Store, log *slog.Logger) *pluginRuntime {
	return &pluginRuntime{host: host, store: store, log: log, programs: map[string]loadedProgram{}, last: map[string]*program.Program{}, failed: map[string]time.Time{}}
}

// rules returns the adapter of each valid rule plugin. A plugin that is not on gives the status turned_off. release
// closes the sandbox of the YAML rules after the run.
func (p *pluginRuntime) rules(ctx context.Context) ([]detection.Rule, func() error, error) {
	list, err := p.host.Rules(ctx, p.store)
	if err != nil {
		return nil, nil, err
	}
	return p.adapters(ctx, list)
}

// ruleList returns the adapter of each valid rule plugin for a read of the rule descriptions. It calculates no
// hash when the plugin folder did not change, so the analysis run keeps the hash check before a rule runs.
func (p *pluginRuntime) ruleList(ctx context.Context) ([]detection.Rule, error) {
	list, err := p.host.RulesToRead(ctx, p.store)
	if err != nil {
		return nil, err
	}
	out, release, err := p.adapters(ctx, list)
	if err != nil {
		return nil, err
	}
	return out, release()
}

func (p *pluginRuntime) adapters(ctx context.Context, list []plugins.Status) ([]detection.Rule, func() error, error) {
	session := yamlrule.NewSession(p.store)
	out, err := session.Rules(list)
	if err != nil {
		return nil, nil, errors.Join(err, session.Close())
	}
	for _, st := range list {
		if st.Manifest.Type != plugins.TypeWASMRule {
			continue
		}
		r, err := p.wasmRule(ctx, st)
		if err != nil {
			return nil, nil, errors.Join(err, session.Close())
		}
		out = append(out, r)
	}
	return out, session.Close, nil
}

func (p *pluginRuntime) wasmRule(ctx context.Context, st plugins.Status) (detection.Rule, error) {
	h, err := p.wasmHost(ctx)
	if err != nil {
		return nil, err
	}
	return h.Rule(st)
}

func (p *pluginRuntime) wasmHost(ctx context.Context) (*wasmrule.Host, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wasm != nil {
		return p.wasm, nil
	}
	h, err := wasmrule.NewHost(context.WithoutCancel(ctx), api.CheckQuery)
	if err != nil {
		return nil, err
	}
	p.wasm = h
	return h, nil
}

// startProgram starts a program after its enable and calls Info (section 5.11.2, step 5). A program that passes
// joins the connectors.
func (p *pluginRuntime) startProgram(ctx context.Context, st plugins.Status) error {
	prog, err := program.Load(ctx, st.Plugin, p.programOptions(st.Name))
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.programs[st.Name] = loadedProgram{prog: prog, hash: st.Hash}
	p.last[st.Name] = prog
	delete(p.failed, st.Name)
	return nil
}

func (p *pluginRuntime) programOptions(name string) program.Options {
	return program.Options{
		Log: p.log,
		// The trust check before each start: the plugin must be on, and its files must have the pinned hash.
		Check: func(ctx context.Context) error {
			_, err := p.host.Load(ctx, p.store, name)
			return err
		},
	}
}

// connectors returns the programs that are on and whose Info passed. The connections call it at each look-up, so
// it reads the list in memory. At the first call, it starts each program that was on at the open of the workspace.
// A program that did not start gets a new start after retryWait.
func (p *pluginRuntime) connectors() []connectors.Connector {
	ctx := context.Background()
	p.load.Do(func() { p.loadPrograms(ctx) })
	p.retryPrograms(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]connectors.Connector, 0, len(p.programs))
	for _, lp := range p.programs {
		out = append(out, lp.prog)
	}
	return out
}

// loadPrograms starts each program that is on, and calls Info. A program that fails stays out of the connectors
// until a retry passes, and the server log says why.
func (p *pluginRuntime) loadPrograms(ctx context.Context) {
	list, err := p.host.Programs(ctx, p.store)
	if err != nil {
		p.log.Warn("cannot read the connector programs", "error", err)
		return
	}
	for _, st := range list {
		if st.State == plugins.StateOn {
			p.tryProgram(ctx, st)
		}
	}
}

// retryPrograms starts again each program that did not start, at most one time in retryWait. A program that is no
// longer on leaves the list of failed programs.
func (p *pluginRuntime) retryPrograms(ctx context.Context) {
	now := time.Now()
	var due []string
	p.mu.Lock()
	for name, at := range p.failed {
		if now.Sub(at) >= retryWait {
			p.failed[name] = now
			due = append(due, name)
		}
	}
	p.mu.Unlock()
	for _, name := range due {
		st, err := p.host.Get(ctx, p.store, name)
		if err != nil && !isPluginNotFound(err) {
			p.log.Warn("cannot read the connector program", "plugin", name, "error", err)
			continue
		}
		if err != nil || st.State != plugins.StateOn || st.Manifest.Type != plugins.TypeProgram {
			p.mu.Lock()
			delete(p.failed, name)
			p.mu.Unlock()
			continue
		}
		p.tryProgram(ctx, st)
	}
}

// tryProgram starts a program that is on. A program that fails goes into the list of failed programs.
func (p *pluginRuntime) tryProgram(ctx context.Context, st plugins.Status) {
	if err := p.startProgram(ctx, st); err != nil {
		p.mu.Lock()
		p.failed[st.Name] = time.Now()
		p.mu.Unlock()
		p.log.Warn("the connector program did not start", "plugin", st.Name, "error", err)
	}
}

// programMissing gives the error of a connection whose program is not in the connectors (section 5.11.2): its plugin
// is off, its files changed, it is not valid, or it is not installed. A program that is on but did not start gets
// the error of a crash. The reads of the connections call it, so it uses the last scan and does not calculate the
// hash of each file.
func (p *pluginRuntime) programMissing(ctx context.Context, name string) *domain.Error {
	err := p.host.LoadToRead(ctx, p.store, name)
	if err == nil {
		return domain.Errorf(domain.KindConflict, "Read the server log, or ask the author of the program.", "The program %s did not start.", name)
	}
	return p.notOn(name, err)
}

// programReady checks the hash of the program before a test or a fetch, so a change of its files after the last
// scan gives the 409 of section 5.11.2 and not a test or a job that fails.
func (p *pluginRuntime) programReady(ctx context.Context, name string) *domain.Error {
	if _, err := p.host.Load(ctx, p.store, name); err != nil {
		return p.notOn(name, err)
	}
	return nil
}

// notOn gives the error of a connection whose program is not on, from the error of the host.
func (p *pluginRuntime) notOn(name string, err error) *domain.Error {
	e, ok := domain.AsError(err)
	if !ok {
		p.log.Warn("cannot read the connector program", "plugin", name, "error", err)
		return nil
	}
	if e.Type == plugins.ProblemNotFound {
		return domain.Errorf(domain.KindConflict, "Install it, then enable it in Settings > Plugins.", "%s", plugins.NeedsPlugin(name))
	}
	// The connection exists, so a plugin that is not valid is a conflict, not a field of the request.
	out := *e
	out.Kind = domain.KindConflict
	return &out
}

// lastProgram returns the last program of the plugin name whose Info passed, or nil.
func (p *pluginRuntime) lastProgram(name string) connectors.Connector {
	p.mu.Lock()
	defer p.mu.Unlock()
	if prog, ok := p.last[name]; ok {
		return prog
	}
	return nil
}

func isPluginNotFound(err error) bool {
	e, ok := domain.AsError(err)
	return ok && e.Type == "plugin-not-found"
}

// programsChanged removes each program that is no longer on with the files of its start. The trust check before
// each start of a program still finds a change between two scans.
func (p *pluginRuntime) programsChanged(list []plugins.Status) {
	on := map[string]string{}
	for _, st := range list {
		if st.State == plugins.StateOn {
			on[st.Name] = st.Hash
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, lp := range p.programs {
		if hash, ok := on[name]; !ok || hash != lp.hash {
			delete(p.programs, name)
		}
	}
}

// close stops the WASM rule host.
func (p *pluginRuntime) close(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wasm == nil {
		return nil
	}
	return p.wasm.Close(ctx)
}
