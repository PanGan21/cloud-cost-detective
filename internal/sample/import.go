package sample

import (
	"context"
	"errors"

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

// Import imports the sample data set with the sample mapping profile: the
// billing file, then the restated September file with the choice replace.
// A file that is already imported is skipped.
func Import(ctx context.Context, in *ingest.Ingester, store *storage.Store, r Reporter) error {
	profile, err := store.GetProfile(ctx, mappings.IDSample)
	if err != nil {
		return err
	}
	files := Files()
	steps := []struct {
		name     string
		choice   domain.ConflictChoice
		from, to int
	}{
		{BillingFile, "", 0, 70},
		{RestatedFile, domain.ConflictReplace, 70, 100},
	}
	for i, s := range steps {
		progress := func(percent int, message string) {
			r.Progress(s.from+percent*(s.to-s.from)/100, message)
		}
		id, err := importFile(ctx, in, profile.Mapping, s.name, files[s.name], s.choice, progress)
		if err != nil {
			return err
		}
		if i == 0 {
			r.SetImport(id)
		}
	}
	return nil
}

func importFile(ctx context.Context, in *ingest.Ingester, m domain.Mapping, name string, data []byte,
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
	if _, err := in.SetMapping(ctx, id, m, mappings.IDSample, ""); err != nil {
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
