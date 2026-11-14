package azureexport

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// focusType is the exportConfig.type of an export with the template "Cost and usage (FOCUS)".
const focusType = "FocusCost"

// manifestName is the end of the name of a run manifest: <YYYYMMDD-YYYYMMDD>/<run ID>/manifest.json.
var manifestName = regexp.MustCompile(`^([0-9]{8})-([0-9]{8})/([^/]+)/manifest\.json$`)

// candidate is a manifest blob of a date folder that holds a whole month.
type candidate struct {
	blob  blob
	month time.Time
}

// manifest holds the fields of a run manifest that the connector reads (section 5.12.6, layout step 3).
type manifest struct {
	ExportConfig struct {
		Type       string `json:"type"`
		ResourceID string `json:"resourceId"`
	} `json:"exportConfig"`
	RunInfo struct {
		SubmittedTime time.Time `json:"submittedTime"`
	} `json:"runInfo"`
	DeliveryConfig struct {
		FileFormat string `json:"fileFormat"`
	} `json:"deliveryConfig"`
	Blobs []struct {
		BlobName  string `json:"blobName"`
		ByteCount int64  `json:"byteCount"`
	} `json:"blobs"`

	blob  blob // the manifest blob
	month time.Time
}

// listing of the export: all blobs under the export path, and the manifests of whole months.
type exportList struct {
	blobs      map[string]blob
	candidates []candidate
}

// scan lists the blobs under the export path, all pages. current is the first day of the current month.
func (c *client) scan(ctx context.Context, current time.Time) (exportList, error) {
	all, err := c.list(ctx, c.cfg.ExportPath(), pageSize, true)
	if err != nil {
		return exportList{}, err
	}
	out := exportList{blobs: map[string]blob{}}
	for _, b := range all {
		out.blobs[b.Name] = b
		rest, ok := strings.CutPrefix(b.Name, c.cfg.ExportPath())
		if !ok {
			continue
		}
		if month, ok := monthOf(rest, current); ok {
			out.candidates = append(out.candidates, candidate{blob: b, month: month})
		}
	}
	return out, nil
}

// monthOf reads the month of a manifest name under the export path (section 5.12.6, layout step 2). The first date
// is the first day of a month and the last date is the last day of that month. For the current month, the last date
// can be earlier.
func monthOf(rest string, current time.Time) (time.Time, bool) {
	m := manifestName.FindStringSubmatch(rest)
	if m == nil {
		return time.Time{}, false
	}
	first, err1 := time.Parse("20060102", m[1])
	last, err2 := time.Parse("20060102", m[2])
	if err1 != nil || err2 != nil || first.Day() != 1 {
		return time.Time{}, false
	}
	end := first.AddDate(0, 1, -1)
	switch {
	case last.Equal(end):
		return first, true
	case first.Equal(current) && !last.Before(first) && last.Before(end):
		return first, true
	}
	return time.Time{}, false
}

// manifests reads the manifests of the months in want, or of all months when want is nil. It returns the newest
// FOCUS manifest of each month (section 5.12.6, layout steps 4 and 5). otherTypes is true when a manifest has
// another type.
func (c *client) manifests(ctx context.Context, cands []candidate, want map[time.Time]bool) (newest map[time.Time]*manifest, otherTypes bool, err error) {
	newest = map[time.Time]*manifest{}
	for _, cand := range cands {
		if want != nil && !want[cand.month] {
			continue
		}
		m, err := c.readManifest(ctx, cand)
		if err != nil {
			return nil, false, err
		}
		if m.ExportConfig.Type != focusType {
			otherTypes = true
			continue
		}
		if old, ok := newest[cand.month]; !ok || newer(m, old) {
			newest[cand.month] = m
		}
	}
	return newest, otherTypes, nil
}

// newer reports whether a has a later submittedTime than b, or the same time and a later Last-Modified.
func newer(a, b *manifest) bool {
	if !a.RunInfo.SubmittedTime.Equal(b.RunInfo.SubmittedTime) {
		return a.RunInfo.SubmittedTime.After(b.RunInfo.SubmittedTime)
	}
	return a.blob.LastModified.After(b.blob.LastModified)
}

func (c *client) readManifest(ctx context.Context, cand candidate) (*manifest, error) {
	body, err := c.read(ctx, cand.blob.Name)
	if err != nil {
		return nil, err
	}
	var m manifest
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&m); err != nil {
		return nil, domain.Errorf(domain.KindUpstream, "Report this problem.", "The manifest of %s is not a manifest of Cost Management.", billing.MonthName(cand.month))
	}
	m.blob, m.month = cand.blob, cand.month
	return &m, nil
}

// dataFiles returns the data files of a FOCUS manifest with the sizes of the list (section 5.12.6, layout step 6).
// A file that the list does not have, or has with another size, gives errChanged.
func (c *client) dataFiles(m *manifest, blobs map[string]blob) ([]blob, error) {
	var out []blob
	names := map[string]bool{}
	for _, f := range m.Blobs {
		rest, ok := strings.CutPrefix(f.BlobName, c.cfg.ExportPath())
		if !ok || badPath(rest) || strings.HasSuffix(rest, "/") {
			return nil, domain.Errorf(domain.KindUpstream, "Report this problem.", "The manifest of %s names a file outside the export.", billing.MonthName(m.month))
		}
		if !dataFile(f.BlobName) {
			return nil, domain.Errorf(domain.KindUpstream, "Use the format Parquet or CSV for the export.", "The manifest of %s names a file that is not Parquet or CSV.", billing.MonthName(m.month))
		}
		base := baseName(f.BlobName)
		if names[base] {
			return nil, domain.Errorf(domain.KindUpstream, "Report this problem.", "The manifest of %s names two files with the same name.", billing.MonthName(m.month))
		}
		names[base] = true
		b, ok := blobs[f.BlobName]
		if !ok || b.Size != f.ByteCount {
			return nil, errChanged
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func dataFile(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".parquet") || strings.HasSuffix(n, ".csv.gz") || strings.HasSuffix(n, ".csv")
}

func baseName(name string) string { return name[strings.LastIndex(name, "/")+1:] }

// size is the sum of the sizes of the files.
func size(files []blob) int64 {
	var n int64
	for _, f := range files {
		n += f.Size
	}
	return n
}

// exportSuffix is the end of the resource ID of an export: /providers/Microsoft.CostManagement/exports/<name>.
var exportSuffix = regexp.MustCompile(`(?i)/providers/Microsoft\.CostManagement/exports/[^/]+$`)

// scope is the resource ID of the export without its end (section 5.12.6, "Scope").
func scope(resourceID string) string {
	return exportSuffix.ReplaceAllString(resourceID, "")
}

var (
	billingScope = regexp.MustCompile(`(?i)^/providers/Microsoft\.Billing/billingAccounts/[^/]+(/billingProfiles/[^/]+)?$`)
	scopeKinds   = []struct {
		pattern *regexp.Regexp
		words   string
	}{
		{regexp.MustCompile(`(?i)/resourceGroups/[^/]+$`), "a resource group"},
		{regexp.MustCompile(`(?i)^/subscriptions/[^/]+$`), "a subscription"},
		{regexp.MustCompile(`(?i)/managementGroups/[^/]+$`), "a management group"},
		{regexp.MustCompile(`(?i)/invoiceSections/[^/]+$`), "an invoice section"},
		{regexp.MustCompile(`(?i)/departments/[^/]+$`), "a department"},
		{regexp.MustCompile(`(?i)/enrollmentAccounts/[^/]+$`), "an enrollment account"},
		{regexp.MustCompile(`(?i)/customers/[^/]+$`), "a customer"},
	}
)

// scopeWords names a scope that is not a billing account or a billing profile, for example "a subscription".
// It is "" for a billing account or a billing profile.
func scopeWords(s string) string {
	if billingScope.MatchString(s) {
		return ""
	}
	for _, k := range scopeKinds {
		if k.pattern.MatchString(s) {
			return k.words
		}
	}
	return "an unknown type"
}
