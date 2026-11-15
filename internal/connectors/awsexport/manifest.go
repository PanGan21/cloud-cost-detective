package awsexport

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// layout is the folder layout of an export (section 5.12.5, "Layout").
type layout int

const (
	layoutNone        layout = iota // no files yet
	layoutDataExports               // FOCUS and CUR 2.0
	layoutLegacy                    // a legacy Cost and Usage Report
	layoutAthena                    // a legacy report in the Parquet form for Athena
)

// dateFolder is the folder of one month of a legacy report, for example 20260901-20261001/.
var dateFolder = regexp.MustCompile(`^([0-9]{8})-[0-9]{8}/$`)

// export is the result of the layout step: the months of the export and where their manifests are.
type export struct {
	layout layout
	// manifests holds the manifest of each month of Data Exports, by MonthKey.
	manifests map[string]object
	// createNew holds the months of Data Exports that have only manifests of the create-new mode.
	createNew map[string]bool
	// folders holds the date folder of each month of a legacy report, by MonthKey.
	folders map[string]string
}

// months returns the first day of each month of the export, the oldest first.
func (e export) months() []time.Time {
	var out []time.Time
	add := func(key string) {
		if m, err := time.Parse("2006-01", key); err == nil {
			out = append(out, m)
		}
	}
	for k := range e.manifests {
		add(k)
	}
	for k := range e.folders {
		add(k)
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out
}

// discover finds the layout and the months of the export. The first request is a list of the export path with the
// delimiter /.
func (s *store) discover(ctx context.Context, exportName string) (export, error) {
	e := export{manifests: map[string]object{}, createNew: map[string]bool{}, folders: map[string]string{}}
	_, prefixes, err := s.list(ctx, s.path, "/", 0)
	if err != nil {
		return e, err
	}
	for _, p := range prefixes {
		rel := strings.TrimPrefix(p, s.path)
		if rel == "metadata/" {
			e.layout = layoutDataExports
			return e, s.dataExportManifests(ctx, &e)
		}
	}
	for _, p := range prefixes {
		m := dateFolder.FindStringSubmatch(strings.TrimPrefix(p, s.path))
		if m == nil {
			continue
		}
		start, err := time.Parse("20060102", m[1])
		if err != nil {
			continue
		}
		e.layout = layoutLegacy
		e.folders[billing.MonthKey(start)] = p
	}
	if e.layout == layoutLegacy {
		return e, nil
	}
	if slices.Contains(prefixes, s.path+exportName+"/") {
		athena, _, err := s.list(ctx, s.path+exportName+"/year=", "", 1)
		if err != nil {
			return e, err
		}
		if len(athena) > 0 {
			e.layout = layoutAthena
		}
	}
	return e, nil
}

// dataExportManifests lists metadata/ and finds the manifest of each month: the object directly in
// metadata/BILLING_PERIOD=2026-09/ whose name ends with Manifest.json.
func (s *store) dataExportManifests(ctx context.Context, e *export) error {
	root := s.path + "metadata/"
	objects, _, err := s.list(ctx, root, "", 0)
	if err != nil {
		return err
	}
	for _, o := range objects {
		folder, rest, ok := strings.Cut(strings.TrimPrefix(o.Key, root), "/")
		period, isPeriod := strings.CutPrefix(folder, "BILLING_PERIOD=")
		if !ok || !isPeriod || !strings.HasSuffix(rest, "Manifest.json") {
			continue
		}
		m, err := time.Parse("2006-01", period)
		if err != nil {
			continue
		}
		key := billing.MonthKey(m)
		if strings.Contains(rest, "/") {
			e.createNew[key] = true
			continue
		}
		e.manifests[key] = o
	}
	for key := range e.manifests {
		delete(e.createNew, key)
	}
	return nil
}

// manifest returns the manifest object of a month. ok is false when the month has no manifest.
func (s *store) manifest(ctx context.Context, e export, exportName string, month time.Time) (object, bool, error) {
	key := billing.MonthKey(month)
	if e.layout == layoutDataExports {
		o, ok := e.manifests[key]
		return o, ok, nil
	}
	folder, ok := e.folders[key]
	if !ok {
		return object{}, false, nil
	}
	objects, _, err := s.list(ctx, folder, "/", 0)
	if err != nil {
		return object{}, false, err
	}
	want := folder + exportName + "-Manifest.json"
	i := slices.IndexFunc(objects, func(o object) bool { return o.Key == want })
	if i < 0 {
		return object{}, false, nil
	}
	return objects[i], true, nil
}

// format is the format of the files of a month (section 5.12.5, "Format").
type format struct {
	name    string // for texts, for example "a FOCUS export"
	profile string // the built-in profile of section 5.12.1
	// noEffectiveCost is true for the CUR formats. Their effective cost equals the billed cost.
	noEffectiveCost bool
}

var (
	formatFOCUS  = format{name: "a FOCUS export", profile: mappings.IDGeneric}
	formatCUR2   = format{name: "a CUR 2.0 export", profile: mappings.IDAWSCUR2, noEffectiveCost: true}
	formatLegacy = format{name: "a Cost and Usage Report", profile: mappings.IDAWSCUR, noEffectiveCost: true}
)

// manifestFile holds the fields of a manifest that the connector reads.
type manifestFile struct {
	// Data Exports
	DataFiles []string `json:"dataFiles"`
	// Legacy report
	ReportKeys  []string `json:"reportKeys"`
	Compression string   `json:"compression"`
	Columns     []column `json:"columns"`
}

// column is a column of a manifest. Only a legacy report has a category, for example lineItem.
type column struct {
	Category string `json:"category"`
	Name     string `json:"name"`
}

// monthFiles is the parsed manifest of a month.
type monthFiles struct {
	format format
	keys   []string // the keys of the data files
}

// Errors of the format checks (section 5.12.5, test step 5).
// FixFOCUS is the fix of an export that the tool cannot read. The CLI changes it into a command (section 9).
const FixFOCUS = "Create a FOCUS export. Select How to create the export, then do the steps."

func errZIP() error {
	return domain.Errorf(domain.KindInvalid, FixFOCUS, "The Cost and Usage Report uses ZIP files.")
}

func errAthena() error {
	return domain.Errorf(domain.KindInvalid, FixFOCUS, "The Cost and Usage Report uses the Parquet form for Athena.")
}

func errUnknownFormat() error {
	return domain.Errorf(domain.KindInvalid, FixFOCUS, "The files are not a FOCUS export or a Cost and Usage Report.")
}

func errCreateNew() error {
	return domain.Errorf(domain.KindInvalid, "Edit the export and select Overwrite existing data export file.", "The export makes new files at each update.")
}

// parseManifest reads a manifest and checks its format and its data files.
func (s *store) parseManifest(raw []byte, legacy bool, month time.Time) (monthFiles, error) {
	var m manifestFile
	if err := json.Unmarshal(raw, &m); err != nil {
		return monthFiles{}, domain.Errorf(domain.KindUpstream, "Report this problem.", "The manifest of %s is not valid JSON.", billing.MonthName(month))
	}
	var out monthFiles
	switch {
	case legacy:
		if !slices.Contains(m.Columns, column{Category: "lineItem", Name: "UnblendedCost"}) {
			return monthFiles{}, errUnknownFormat()
		}
		switch strings.ToUpper(m.Compression) {
		case "GZIP":
		case "ZIP":
			return monthFiles{}, errZIP()
		case "PARQUET":
			return monthFiles{}, errAthena()
		default:
			return monthFiles{}, errUnknownFormat()
		}
		out.format, out.keys = formatLegacy, m.ReportKeys
	default:
		names := make([]string, 0, len(m.Columns))
		for _, c := range m.Columns {
			names = append(names, c.Name)
		}
		switch {
		case slices.Contains(names, "BilledCost"):
			out.format = formatFOCUS
		case slices.Contains(names, "line_item_unblended_cost"):
			out.format = formatCUR2
		default:
			return monthFiles{}, errUnknownFormat()
		}
		for _, f := range m.DataFiles {
			key, ok := strings.CutPrefix(f, "s3://"+s.bucket+"/")
			if !ok {
				return monthFiles{}, errOutside(month)
			}
			out.keys = append(out.keys, key)
		}
	}
	names := map[string]bool{}
	for _, key := range out.keys {
		base := path.Base(key)
		valid := strings.HasSuffix(base, ".csv.gz") || (!legacy && strings.HasSuffix(base, ".parquet"))
		if !strings.HasPrefix(key, s.path) || path.Clean(key) != key || !valid || names[base] {
			return monthFiles{}, errOutside(month)
		}
		names[base] = true
	}
	return out, nil
}

func errOutside(month time.Time) error {
	return domain.Errorf(domain.KindUpstream, "Report this problem.", "The manifest of %s names a file outside the export.", billing.MonthName(month))
}
