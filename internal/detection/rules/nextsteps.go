package rules

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"text/template"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// templates holds the next steps of each rule: templates/<rule>/<provider>.md,
// and generic.md for the cloud providers with no template (section 5.6).
//
//go:embed templates
var templates embed.FS

// providerKey returns the template name of a cloud provider, or "" when the
// provider has no templates of its own.
func providerKey(provider string) string {
	p := strings.ToLower(provider)
	switch {
	case strings.Contains(p, "aws") || strings.Contains(p, "amazon"):
		return "aws"
	case strings.Contains(p, "azure") || strings.Contains(p, "microsoft"):
		return "azure"
	case strings.Contains(p, "google") || strings.Contains(p, "gcp"):
		return "gcp"
	}
	return ""
}

// stepData are the values that a template can use.
type stepData struct {
	Name, Subject, Account string
	stepValues
}

// stepValues are the values that only some rules give their template. A step that is empty after the fill does not show.
type stepValues struct {
	// Short is the short name of the resource (section 5.4.3, rule 6).
	Short string
	// CPUShare and MemoryShare are the new requests of optimize.k8s_requests, for example "33 %". Empty when the condition does not pass.
	CPUShare, MemoryShare string
}

// nextSteps fills the template of the rule for the cloud provider of the group.
// It parses the template before it adds the billing values, so that a value
// with a line break cannot add a heading or a step.
func nextSteps(ruleID string, g group, values stepValues) (domain.NextSteps, error) {
	text, generic, err := templateText(ruleID, providerKey(g.value(domain.DimensionProvider)))
	if err != nil {
		return domain.NextSteps{}, err
	}
	steps, err := parseSteps(text)
	if err != nil {
		return domain.NextSteps{}, fmt.Errorf("read the next steps of rule %s: %w", ruleID, err)
	}
	data := stepData{Name: g.name(), Subject: g.subject(), Account: g.account(), stepValues: values}
	for _, list := range []*[]string{&steps.Investigate, &steps.Change} {
		filled := []string{}
		for _, step := range *list {
			text, err := fillStep(ruleID, step, data)
			if err != nil {
				return domain.NextSteps{}, err
			}
			if text != "" {
				filled = append(filled, text)
			}
		}
		*list = filled
	}
	// A rule with only generic steps, such as optimize.k8s_requests, has no steps for any cloud provider, so the page does not say so.
	steps.Generic = generic && hasProviderSteps(ruleID)
	return steps, nil
}

// hasProviderSteps reports whether a rule has a template for at least one cloud provider.
func hasProviderSteps(ruleID string) bool {
	files, err := fs.Glob(templates, "templates/"+ruleID+"/*.md")
	return err == nil && len(files) > 1
}

// scopeGroup is the group of the dimensions with one value in a scope, so that the steps of a stored finding can be filled again.
func scopeGroup(scope domain.Scope) group {
	var g group
	for _, f := range scope.Filters {
		if len(f.Values) == 1 {
			g.dims = append(g.dims, f.Dimension)
			g.series.Values = append(g.series.Values, f.Values[0])
		}
	}
	return g
}

func fillStep(ruleID, step string, data stepData) (string, error) {
	t, err := template.New(ruleID).Option("missingkey=error").Parse(step)
	if err != nil {
		return "", fmt.Errorf("read the next steps of rule %s: %w", ruleID, err)
	}
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		return "", fmt.Errorf("write the next steps of rule %s: %w", ruleID, err)
	}
	return b.String(), nil
}

func templateText(ruleID, provider string) (text string, generic bool, err error) {
	if provider != "" {
		b, err := templates.ReadFile("templates/" + ruleID + "/" + provider + ".md")
		if err == nil {
			return string(b), false, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
	}
	b, err := templates.ReadFile("templates/" + ruleID + "/generic.md")
	if err != nil {
		return "", false, fmt.Errorf("rule %s has no generic next steps: %w", ruleID, err)
	}
	return string(b), true, nil
}

// parseSteps reads the list items under the headings "## Investigate" and "## Change".
func parseSteps(text string) (domain.NextSteps, error) {
	steps := domain.NextSteps{Investigate: []string{}, Change: []string{}}
	var list *[]string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "## Investigate":
			list = &steps.Investigate
		case line == "## Change":
			list = &steps.Change
		case strings.HasPrefix(line, "- "):
			if list == nil {
				return steps, errors.New("a step comes before the first heading")
			}
			*list = append(*list, strings.TrimPrefix(line, "- "))
		case line != "":
			return steps, fmt.Errorf("the line %q is not a heading or a step", line)
		}
	}
	if len(steps.Investigate) == 0 || len(steps.Change) == 0 {
		return steps, errors.New("the template needs steps under \"## Investigate\" and \"## Change\"")
	}
	return steps, nil
}
