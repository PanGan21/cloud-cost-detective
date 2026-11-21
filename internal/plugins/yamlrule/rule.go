package yamlrule

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"

	"github.com/duckdb/duckdb-go/v2"
	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/pluginrule"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Check validates the rule key of a yaml_rule plugin (plugins.Check). The rule process prepares the query in a
// sandbox with the empty rule tables, so it finds syntax errors, unknown tables and columns, and the result columns
// before any data exists. The prepare can run the query, so it has the limits of a run. The result of each rule text
// stays in memory, so a scan checks each text only one time.
func Check(p plugins.Plugin) []plugins.Problem {
	_, problems := Decode(&p.Manifest.Rule)
	if len(problems) > 0 {
		return problems
	}
	text, err := ruleText(&p.Manifest.Rule)
	if err != nil {
		return []plugins.Problem{cannotCheck}
	}
	key := sha256.Sum256([]byte(text))
	checks.Lock()
	cached, ok := checks.m[key]
	checks.Unlock()
	if ok {
		return cached
	}
	problems, err = checkInChild(text)
	if err != nil {
		return []plugins.Problem{cannotCheck}
	}
	checks.Lock()
	checks.m[key] = problems
	checks.Unlock()
	return problems
}

// checks holds the problems of each rule text that the rule process checked, by the SHA-256 of the text.
var checks = struct {
	sync.Mutex
	m map[[32]byte][]plugins.Problem
}{m: map[[32]byte][]plugins.Problem{}}

var cannotCheck = plugins.Problem{Text: "The query of rule.query cannot be checked.", Fix: "Correct rule.query in plugin.yaml."}

// checkInChild validates the rule in a new rule process. An error is an error of the host, for example a process
// that did not start. A failure of the query, also a time limit or a crash of the process, is a problem.
func checkInChild(text string) ([]plugins.Problem, error) {
	c, err := startChild()
	if err != nil {
		return nil, err
	}
	defer c.close()
	_, err = c.call(context.Background(), timeLimit, request{Op: opCheck, Rule: text})
	var f *failure
	switch {
	case errors.As(err, &f):
		return []plugins.Problem{problemOf(f)}, nil
	case err != nil:
		return nil, err
	}
	return nil, nil
}

func ruleText(rule *yaml.Node) (string, error) {
	b, err := yaml.Marshal(rule)
	if err != nil {
		return "", fmt.Errorf("write the rule: %w", err)
	}
	return string(b), nil
}

func validate(ctx context.Context, d Definition) error {
	box, err := openEmpty(ctx)
	if err != nil {
		return err
	}
	compiled, err := box.compile(ctx, d)
	if err == nil {
		err = box.prepare(ctx, compiled, false, func(_ *duckdb.Stmt, cols []column) error { return checkColumns(d, cols) })
	}
	return errors.Join(classify(ctx, err), box.close())
}

// Session holds the rule process of the YAML rules of one analysis run. The first YAML rule that runs writes the
// Parquet copies of the rule tables and starts the process, so a run with no enabled YAML rule does neither. A rule
// that stops the process gets a failure, and the next rule starts a new process with the same copies. The caller
// closes the session at the end of the run.
type Session struct {
	store *storage.Store
	mu    sync.Mutex
	// dir is the folder of the Parquet copies, or "" before the first rule.
	dir  string
	proc *child
	// tagKeys holds the tag key of each rollup tag slot of the sandbox.
	tagKeys map[int]string
}

// NewSession returns the session of one analysis run on the workspace of store.
func NewSession(store *storage.Store) *Session { return &Session{store: store} }

// Close stops the rule process and deletes the Parquet copies.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != nil {
		s.proc.close()
		s.proc = nil
	}
	if s.dir == "" {
		return nil
	}
	err := os.RemoveAll(s.dir)
	s.dir = ""
	if err != nil {
		return fmt.Errorf("delete the rule tables: %w", err)
	}
	return nil
}

// Rules returns the rule of each yaml_rule plugin of statuses. Each rule runs in the rule process of the session.
func (s *Session) Rules(statuses []plugins.Status) ([]detection.Rule, error) {
	var out []detection.Rule
	for _, st := range statuses {
		if st.Manifest.Type != plugins.TypeYAMLRule {
			continue
		}
		d, problems := Decode(&st.Manifest.Rule)
		if len(problems) > 0 {
			return nil, fmt.Errorf("read the rule of the plugin %s: %s", st.Name, problems[0].Text)
		}
		text, err := ruleText(&st.Manifest.Rule)
		if err != nil {
			return nil, fmt.Errorf("read the rule of the plugin %s: %w", st.Name, err)
		}
		out = append(out, &Rule{Base: pluginrule.Base{Plugin: st, Def: d.Common}, def: d, text: text, session: s})
	}
	return out, nil
}

// run runs the query of a rule in the rule process. It starts the process at the first call and after a stop.
func (s *Session) run(ctx context.Context, rc detection.RuleContext, reference domain.Date, req request) (response, map[int]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.start(ctx, rc, reference); err != nil {
		return response{}, nil, err
	}
	resp, err := s.proc.call(ctx, timeLimit, req)
	if s.proc.killed.Load() {
		s.proc.close()
		s.proc = nil
	}
	return resp, s.tagKeys, err
}

func (s *Session) start(ctx context.Context, rc detection.RuleContext, reference domain.Date) error {
	if s.proc != nil {
		return nil
	}
	if s.dir == "" {
		accounts := make([]analytics.AccountDates, len(rc.Accounts))
		for i, a := range rc.Accounts {
			accounts[i] = analytics.AccountDates{
				Provider: a.Provider, BillingAccountID: a.ID, Currency: a.Currency,
				FirstDate: a.FirstDate, DataEndDate: a.DataEndDate, ReferenceDate: a.ReferenceDate,
			}
		}
		dir, err := s.store.WriteRuleTables(ctx, accounts, reference)
		if err != nil {
			return err
		}
		s.dir = dir
	}
	c, err := startChild()
	if err != nil {
		return err
	}
	resp, err := c.call(ctx, 0, request{Op: opOpen, Dir: s.dir})
	if err != nil {
		c.close()
		return err
	}
	s.proc, s.tagKeys = c, resp.TagKeys
	return nil
}

func (s *sandbox) tagKeys(ctx context.Context) (map[int]string, error) {
	rows, err := s.conn.QueryContext(ctx, "SELECT slot, tag_key FROM rollup_tag_keys")
	if err != nil {
		return nil, fmt.Errorf("read the rollup tag keys of the rule sandbox: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int]string{}
	for rows.Next() {
		var slot int
		var key string
		if err := rows.Scan(&slot, &key); err != nil {
			return nil, fmt.Errorf("read the rollup tag keys of the rule sandbox: %w", err)
		}
		out[slot] = key
	}
	return out, rows.Err()
}

// Rule is the adapter of a YAML rule into the rule runner (section 5.11.4, runner).
type Rule struct {
	pluginrule.Base
	def Definition
	// text is the YAML of the rule key, which the rule process reads.
	text    string
	session *Session
}

// Evaluate runs the query of the rule in the rule process and makes one finding of each row. An error of the rule
// gives the status failed and does not stop the run. Only an error of the host, for example a canceled run, is an
// error.
func (r *Rule) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	if res, short := r.HistoryCheck(rc); short {
		return res, nil
	}
	span, _ := rc.Span()
	w := windowOf(span.To, r.def.WindowDays)
	resp, tagKeys, err := r.session.run(ctx, rc, w.reference, request{Op: opRun, Rule: r.text, Args: r.args(w, rc.Params)})
	var findings []detection.Finding
	if err == nil {
		findings, err = findingsOf(r, w, rc.Params, resp.Columns, fromWire(resp.Rows), tagKeys)
	}
	var f *failure
	switch {
	case ctx.Err() != nil:
		return detection.Result{}, ctx.Err()
	case errors.As(err, &f):
		return r.Failed(f.reason, err), nil
	case err != nil:
		return detection.Result{}, fmt.Errorf("rule %s: %w", r.ID(), err)
	}
	return detection.Result{Status: domain.RuleEvaluated, Findings: findings}, nil
}

// args returns the text of each parameter value. The compiled query casts each one to its type.
func (r *Rule) args(w window, params detection.Params) map[string]string {
	out := map[string]string{
		"reference_date": w.reference.String(), "period_start": w.start.String(), "window_days": strconv.Itoa(w.days),
	}
	for _, p := range r.def.Params {
		v, ok := params[p.Name]
		if !ok {
			v = p.Default
		}
		out[p.Name] = v.String()
		if n, err := v.Int64(); err == nil && paramTypes(r.def)[p.Name] == typeInteger {
			out[p.Name] = strconv.FormatInt(n, 10)
		}
	}
	return out
}
