package wasmrule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tetratelabs/wazero"

	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/pluginrule"
	"github.com/PanGan21/cloud-cost-detective/sdk/rule"
)

// Rule is a WASM rule plugin in the rule runner (plugins.WASMRule of section 5.11.5).
type Rule struct {
	pluginrule.Base
	host *Host
}

// Rule returns the adapter of a valid wasm_rule plugin.
func (h *Host) Rule(s plugins.Status) (*Rule, error) {
	def, problems := pluginrule.Decode(&s.Manifest.Rule, nil)
	if len(problems) > 0 {
		return nil, fmt.Errorf("read the rule of the plugin %s: %s", s.Name, problems[0].Text)
	}
	return &Rule{Base: pluginrule.Base{Plugin: s, Def: def}, host: h}, nil
}

// Evaluate runs the module once. A failure of the module gives the status failed and does not stop the run.
func (r *Rule) Evaluate(ctx context.Context, rc detection.RuleContext) (detection.Result, error) {
	if res, short := r.HistoryCheck(rc); short {
		return res, nil
	}
	cm, err := r.host.compile(ctx, r.Plugin.Name, r.Plugin.Hash, r.Plugin.Module)
	if err != nil {
		return r.Failed(ReasonStopped, err), nil
	}
	stderr := &tail{}
	res, err := r.run(ctx, cm, rc, stderr)
	var f *failure
	switch {
	case errors.As(err, &f) && stderr.String() != "":
		return r.Failed(f.Reason, fmt.Errorf("%w (standard error: %q)", f, stderr)), nil
	case errors.As(err, &f):
		return r.Failed(f.Reason, f), nil
	case err != nil:
		return detection.Result{}, err
	}
	return res, nil
}

// run evaluates the module with the input of rc and checks its result. stderr receives the standard error of the module.
func (r *Rule) run(ctx context.Context, cm wazero.CompiledModule, rc detection.RuleContext, stderr *tail) (detection.Result, error) {
	in, err := inputOf(r.ID(), rc)
	if err != nil {
		return detection.Result{}, err
	}
	out, err := r.host.evaluate(ctx, cm, rc.Analytics, in, stderr)
	if err != nil {
		return detection.Result{}, err
	}
	return parseResult(out, r.ID(), r.Kind())
}

// inputOf returns the input JSON of an evaluation from the rule context.
func inputOf(ruleID string, rc detection.RuleContext) ([]byte, error) {
	in := rule.Input{
		ABI: rule.ABI, RuleID: ruleID, LookbackDays: rc.LookbackDays, Accounts: []rule.Account{},
		Params: map[string]string{}, Available: []string{},
	}
	if span, ok := rc.Span(); ok {
		in.ReferenceDate = span.To.String()
	}
	for _, a := range rc.Accounts {
		in.Accounts = append(in.Accounts, rule.Account{
			Provider: a.Provider, BillingAccountID: a.ID, Currency: string(a.Currency), FirstDate: a.FirstDate.String(),
			DataEndDate: a.DataEndDate.String(), ReferenceDate: a.ReferenceDate.String(),
			MissingDays: dates(a.MissingDays), TotalsDays: dates(a.TotalsDays),
		})
	}
	for name, v := range rc.Params {
		in.Params[name] = v.String()
	}
	for _, n := range rc.Available {
		in.Available = append(in.Available, string(n))
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("make the input of the rule %s: %w", ruleID, err)
	}
	return b, nil
}

func dates(days []domain.Date) []string {
	out := make([]string, len(days))
	for i, d := range days {
		out[i] = d.String()
	}
	return out
}
