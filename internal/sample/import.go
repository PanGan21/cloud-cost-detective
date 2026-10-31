package sample

import (
	"context"
	"errors"
	"slices"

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

// Import imports the sample data set: the billing file, the restated
// September file with the choice replace, the metrics, and the inventory. It
// first adds the identity pattern of the sample. It skips a file that is
// already imported.
func Import(ctx context.Context, in *ingest.Ingester, store *storage.Store, r Reporter) error {
	if err := addPattern(ctx, store); err != nil {
		return err
	}
	files := Files()
	steps := []struct {
		name, profile string
		choice        domain.ConflictChoice
		from, to      int
	}{
		{BillingFile, mappings.IDSample, "", 0, 50},
		{RestatedFile, mappings.IDSample, domain.ConflictReplace, 50, 75},
		{MetricsFile, mappings.IDGenericMetrics, "", 75, 95},
		{InventoryFile, mappings.IDGenericInventory, "", 95, 100},
	}
	for i, s := range steps {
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
		if i == 0 {
			r.SetImport(id)
		}
	}
	return nil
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
	if _, err := in.SetMapping(ctx, id, profile.Mapping, profile.ID, ""); err != nil {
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
