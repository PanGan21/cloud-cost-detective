package sample

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// Reporter receives the progress of the sample import.
type Reporter interface {
	Progress(percent int, message string)
	SetImport(importID string)
}

// part is one part of the sample: its files, in import order, and its word for the user.
type part struct {
	word  string
	files []string
}

var parts = []part{
	{"billing", []string{BillingFile, RestatedFile}},
	{"metrics", []string{MetricsFile}},
	{"inventory", []string{InventoryFile}},
	{"Kubernetes data", []string{KubernetesCostFile, KubernetesMetricsFile}},
}

// Plan says which parts of the sample a workspace has.
type Plan struct {
	// Missing are the parts that the import adds, and Present are the parts that the workspace has.
	Missing, Present []string
	// OlderBilling is true when the billing sample of the workspace comes from an older version of the tool.
	OlderBilling bool
	// committed holds the sample files that the workspace has. The import of a missing part skips them.
	committed map[string]bool
}

// Complete is true when the workspace has all parts of the sample.
func (p Plan) Complete() bool { return len(p.Missing) == 0 }

// Summary says what the import of the plan adds, for example
// "Added the sample metrics and inventory. The billing sample is already in the workspace."
func (p Plan) Summary() string {
	if len(p.Present) == 0 {
		return "Imported the sample data: 120 days of made-up costs, metrics, inventory, and Kubernetes data."
	}
	text := "Added the sample " + joinWords(p.Missing) + "."
	if len(p.Present) == 1 {
		text += " The " + p.Present[0] + " sample is already in the workspace."
	} else {
		text += " The " + joinWords(p.Present) + " samples are already in the workspace."
	}
	if p.OlderBilling {
		text += " The billing sample in the workspace is from an older version. The tool keeps it."
	}
	return text
}

// PlanImport finds the parts of the sample that the workspace has. A part is
// present when the workspace has a committed sample import of each of its
// files, also when a file is from an older version of the tool.
func PlanImport(ctx context.Context, store *storage.Store) (Plan, error) {
	imports, err := store.ListImports(ctx)
	if err != nil {
		return Plan{}, err
	}
	committed := map[string]storage.Import{}
	p := Plan{committed: map[string]bool{}}
	for _, imp := range imports {
		if imp.InputMethod == domain.InputSample && imp.State == domain.ImportCommitted {
			committed[imp.SourceName] = imp
			p.committed[imp.SourceName] = true
		}
	}
	for _, pt := range parts {
		if !slices.ContainsFunc(pt.files, func(name string) bool { _, ok := committed[name]; return !ok }) {
			p.Present = append(p.Present, pt.word)
			continue
		}
		p.Missing = append(p.Missing, pt.word)
	}
	if billing, ok := committed[BillingFile]; ok && slices.Contains(p.Present, "billing") {
		sum := sha256.Sum256(Files()[BillingFile])
		p.OlderBilling = billing.Fingerprint != hex.EncodeToString(sum[:])
	}
	return p, nil
}

// Import imports the parts of the sample data set that the workspace does not
// have: the billing file and the restated September file with the choice
// replace, the metrics, the inventory, and the Kubernetes files. It first adds the identity pattern
// of the sample. It keeps a part that the workspace has, also an older version,
// so that it never changes data that the user reviewed.
func Import(ctx context.Context, in *ingest.Ingester, store *storage.Store, r Reporter) error {
	if err := addPattern(ctx, store); err != nil {
		return err
	}
	plan, err := PlanImport(ctx, store)
	if err != nil {
		return err
	}
	files := Files()
	steps := []struct {
		name, profile string
		choice        domain.ConflictChoice
		from, to      int
	}{
		{BillingFile, mappings.IDSample, "", 0, 40},
		{RestatedFile, mappings.IDSample, domain.ConflictReplace, 40, 60},
		{MetricsFile, mappings.IDGenericMetrics, "", 60, 80},
		{InventoryFile, mappings.IDGenericInventory, "", 80, 85},
		{KubernetesCostFile, mappings.IDGeneric, "", 85, 90},
		{KubernetesMetricsFile, mappings.IDGenericMetrics, "", 90, 100},
	}
	first := true
	for _, s := range steps {
		if !slices.Contains(plan.Missing, partOf(s.name)) || plan.committed[s.name] {
			continue
		}
		progress := func(percent int, message string) {
			r.Progress(s.from+percent*(s.to-s.from)/100, message)
		}
		profile, err := store.GetProfile(ctx, s.profile)
		if err != nil {
			return err
		}
		id, err := importFile(ctx, in, profile, s.name, files[s.name], s.choice, progress)
		if err != nil {
			return err
		}
		if first {
			r.SetImport(id)
			first = false
		}
	}
	return nil
}

// joinWords joins words as in a sentence, for example "metrics and inventory".
func joinWords(words []string) string {
	switch len(words) {
	case 1:
		return words[0]
	case 2:
		return words[0] + " and " + words[1]
	}
	return strings.Join(words[:len(words)-1], ", ") + ", and " + words[len(words)-1]
}

// partOf returns the word of the part that has the file.
func partOf(name string) string {
	for _, pt := range parts {
		if slices.Contains(pt.files, name) {
			return pt.word
		}
	}
	return ""
}

// addPattern adds the identity pattern of the sample, unless the workspace has it.
func addPattern(ctx context.Context, store *storage.Store) error {
	patterns, err := store.IdentityPatterns(ctx)
	if err != nil || slices.Contains(patterns, IdentityPattern) {
		return err
	}
	return store.SetIdentityPatterns(ctx, append(patterns, IdentityPattern))
}

func importFile(ctx context.Context, in *ingest.Ingester, profile storage.MappingProfile, name string, data []byte,
	choice domain.ConflictChoice, progress storage.Progress) (string, error) {
	progress(0, "Reading "+name)
	got, err := in.ReceiveFiles(ctx, domain.InputSample, name, map[string][]byte{name: data})
	if err != nil {
		return "", err
	}
	id := got.Import.ID
	if got.AlreadyImported {
		return id, nil
	}
	fail := func(err error) (string, error) {
		return "", errors.Join(err, in.Cancel(context.WithoutCancel(ctx), id, "the sample import failed"))
	}
	// A file of the sample need not have all columns of its profile, for example the Kubernetes cost has no ListCost.
	columns := make([]string, len(got.Import.Columns))
	for i, c := range got.Import.Columns {
		columns[i] = c.Name
	}
	mapping, ok := ingest.FitProfile(profile.Mapping, columns)
	if !ok {
		return fail(fmt.Errorf("the profile %s does not fit the sample file %s", profile.ID, name))
	}
	if _, err := in.SetMapping(ctx, id, mapping, profile.ID, ""); err != nil {
		return fail(err)
	}
	if err := in.Validate(ctx, id, progress); err != nil {
		return fail(err)
	}
	if err := in.Commit(ctx, id, choice, progress); err != nil {
		return "", err
	}
	return id, nil
}
