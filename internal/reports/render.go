package reports

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"strconv"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// render makes the file of a report in a format.
func render(s Snapshot, f domain.ReportFormat) ([]byte, error) {
	if err := printable(&s); err != nil {
		return nil, err
	}
	switch f {
	case domain.ReportHTML:
		return renderHTML(s, false)
	case domain.ReportMarkdown:
		return renderMarkdown(s), nil
	case domain.ReportCSV:
		return renderCSV(s)
	case domain.ReportJSON:
		b, err := json.MarshalIndent(s, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("write the JSON report: %w", err)
		}
		return append(b, '\n'), nil
	}
	return nil, fmt.Errorf("report format %q is not known", f)
}

// printable deletes the control and format characters of the texts of a snapshot, also of a snapshot that an
// earlier version stored. Such a character, for example ESC or a change of the text direction, can change the output
// of a terminal or the order of the text (section 10.1, item 7).
func printable(s *Snapshot) error {
	for i := range s.Findings {
		s.Findings[i].RuleName = redact.Printable(s.Findings[i].RuleName)
	}
	for i := range s.RulesNotRun {
		s.RulesNotRun[i].Name = redact.Printable(s.RulesNotRun[i].Name)
	}
	return walkText(s, redact.Printable)
}

//go:embed report.css
var css string

//go:embed report.html.tmpl
var htmlText string

var htmlTemplate = template.Must(template.New("report").Parse(htmlText))

// csp allows only the style element of the report: no scripts, no requests, no forms.
var csp = func() string {
	sum := sha256.Sum256([]byte(css))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; base-uri 'none'; form-action 'none'"
}()

type htmlData struct {
	view
	CSP         string
	CSS         template.CSS
	Preview     bool
	PreviewNote string
}

// renderHTML makes one self-contained HTML file. html/template escapes each
// value for its context. With preview, it stops after the spend summary.
func renderHTML(s Snapshot, preview bool) ([]byte, error) {
	data := htmlData{
		view: viewOf(s, preview), CSP: csp, CSS: template.CSS(css), Preview: preview,
		PreviewNote: "The report continues with the daily cost, the top changes, " + plural(len(s.Findings), "finding") +
			", the rules that did not run, and the method.",
	}
	var b bytes.Buffer
	if err := htmlTemplate.Execute(&b, data); err != nil {
		return nil, fmt.Errorf("write the HTML report: %w", err)
	}
	return b.Bytes(), nil
}

// mdEscaper puts a backslash before each character that Markdown can read as
// markup. It changes line breaks into spaces, so that a data string stays one
// line of text. It also escapes the ":" of "://", the "." of "www.", and "@".
// Thus GitHub does not make a link of an address or an email address.
var mdEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`,
	"&", `\&`, "|", `\|`, "~", `\~`, "#", `\#`, "!", `\!`, "\r\n", " ", "\n", " ", "\r", " ",
	"://", `\://`, "www.", `www\.`, "WWW.", `WWW\.`, "@", `\@`,
)

func md(s string) string { return mdEscaper.Replace(s) }

// renderMarkdown makes the Markdown report. Each value goes through md, also
// the texts that the tool writes, so that no data string can add markup.
func renderMarkdown(s Snapshot) []byte {
	v := viewOf(s, false)
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("# %s\n\n%s", md(v.Title), md(v.Subtitle))
	for _, a := range v.Answers {
		line("\n%s", md(a.Text))
		if a.AI != nil {
			line("\n*%s:* %s", md(a.AI.Label), md(a.AI.Text+a.AI.LeftOut))
		}
	}
	for _, n := range v.AnswerNotes {
		line("\n%s", md(n))
	}
	for _, n := range v.Notes {
		line("\n%s", md(n))
	}
	writeFocusMarkdown(line, v.Focus)
	line("\n## Spend summary")
	for _, g := range v.Spend {
		line("\n### %s\n", md(g.Name))
		line("| | Period | Compared with | Change |\n|---|---:|---:|---:|")
		for _, r := range g.Rows {
			line("| %s | %s | %s | %s |", md(r.Label), md(r.Period), md(r.Compare), md(withNote(r.Change, r.Percent)))
		}
		line("\n%s", md(strings.TrimSpace(g.Note+" "+g.Parts)))
	}
	line("\n## About this report\n")
	for _, f := range v.Facts {
		line("- **%s:** %s", md(f.Label), md(f.Value))
	}
	line("\n## Daily cost")
	if v.DataEnd != "" {
		line("\n%s", md(v.DataEnd))
	}
	for _, d := range v.Daily {
		line("\n### %s\n\n| Day | Cost |\n|---|---:|", md(d.Name))
		for _, r := range d.Rows {
			line("| %s | %s |", md(r.Label), md(r.Value))
		}
	}
	line("\n## Top changes by %s", md(v.ChangeBy))
	if v.NoChanges != "" {
		line("\n%s", md(v.NoChanges))
	}
	for _, c := range v.Changes {
		line("\n### %s", md(c.Name))
		if c.Note != "" {
			line("\n%s", md("The amounts are totals. "+c.Note))
		}
		for _, n := range c.TotalsNotes {
			line("\n%s", md(n))
		}
		line("\n| %s | Before | After | Change | Usage and price |\n|---|---:|---:|---:|---|", md(v.ChangeByLabel))
		for _, r := range c.Rows {
			line("| %s | %s | %s | %s | %s |", md(r.Label), md(r.Before), md(r.After), md(r.Change), md(r.Split))
		}
	}
	line("\n## Findings")
	if len(v.Findings) == 0 {
		line("\n%s", md(v.NoFindings))
	}
	for _, f := range v.Findings {
		writeFindingMarkdown(line, f)
	}
	if v.ShowSavings {
		writeSavingsMarkdown(line, v)
	}
	line("\n## Rules that did not run\n")
	if len(v.Rules) == 0 {
		line("All rules ran on all data.")
	}
	for _, r := range v.Rules {
		line("- **%s:** %s", md(r.Name), md(r.Text))
	}
	if len(v.Keys) > 0 {
		line("\n## Finding keys\n")
		for _, k := range v.Keys {
			line("- %s: %s", md(k.Label), md(k.Value))
		}
	}
	line("\n## Method\n")
	for _, m := range v.Method {
		line("%s\n", md(m))
	}
	return []byte(b.String())
}

func writeFocusMarkdown(line func(format string, args ...any), f focusView) {
	if len(f.Drivers) == 0 && f.NoDriver == "" && len(f.Findings) == 0 {
		return
	}
	line("\n## What to check next")
	for _, d := range f.Drivers {
		line("\n%s", md(d))
	}
	if f.NoDriver != "" {
		line("\n%s", md(f.NoDriver))
	}
	if len(f.Findings) > 0 {
		line("\n| # | Finding | Impact | Confidence | Status |\n|---:|---|---|---|---|")
		for _, r := range f.Findings {
			line("| %d | %s | %s | %s | %s |", r.Rank, md(r.Title), md(withNote(r.Impact, r.Share)), md(r.Confidence), md(r.Status))
		}
	}
	if f.More != "" {
		line("\n%s", md(f.More))
	}
}

func writeFindingMarkdown(line func(format string, args ...any), f findingView) {
	list := func(title string, items []string, ordered bool) {
		if len(items) == 0 {
			return
		}
		line("\n%s\n", title)
		for i, item := range items {
			if ordered {
				line("%d. %s", i+1, md(item))
			} else {
				line("- %s", md(item))
			}
		}
	}
	line("\n### %d. %s\n\n%s\n", f.Rank, md(f.Title), md(f.Summary))
	for _, m := range f.Meta {
		line("- **%s:** %s", md(m.Label), md(m.Value))
	}
	line("\n**What we saw:** %s Method: %s\n\n**Why it matters:** %s", md(f.Saw), md(f.Method), md(f.Why))
	if len(f.Evidence) > 0 {
		line("\n| Mark | Evidence | Value |\n|---|---|---:|")
		for _, e := range f.Evidence {
			line("| %s | %s | %s |", md(e.ID), md(e.Label), md(e.Value))
		}
	}
	list("**Confidence**", f.Confidence, false)
	list("**Risk**", f.Risk, false)
	list("**Missing data**", f.MissingData, false)
	generic := ""
	if f.Generic {
		generic = " (generic steps)"
	}
	list("**Investigate"+generic+"**", f.Investigate, true)
	list("**Change"+generic+"**", f.Change, true)
}

func writeSavingsMarkdown(line func(format string, args ...any), v view) {
	line("\n## Savings\n\n%s", md(v.SavingsNote))
	for _, p := range v.Savings {
		line("\n### %s\n\n%s", md(p.Name), md(p.Total))
		for _, r := range p.Rows {
			line("\n#### %s\n\n%s. %s.\n\n"+codeFence+"text\n%s\n"+codeFence+"\n", md(r.Title), md(r.Range), md(r.Price), fenced(strings.Join(r.Formula, "\n")))
			for _, a := range r.Assumptions {
				line("- %s", md(a))
			}
			if r.Measured != "" {
				line("\n%s", md(r.Measured))
			}
		}
	}
}

// codeFence starts and ends a code block in Markdown.
const codeFence = "```"

// fenced makes a text safe inside a code block: no line of it can end the block.
func fenced(s string) string { return strings.ReplaceAll(s, codeFence, "'''") }

// withNote adds a note in brackets to a value, for example "−10.58 EUR (−2.8 %)", so that the two do not run together.
func withNote(value, note string) string {
	if note == "" {
		return value
	}
	return value + " (" + note + ")"
}

// csvColumns are the columns of the CSV report. rank, impact, priority, and the savings amounts are numbers.
var csvColumns = []string{
	"rank", "title", "rule", "status", "detection_state", "review", "period_from", "period_to", "currency", "impact",
	"impact_label", "priority", "confidence", "risk", "event_start", "event_end", "first_seen", "where", "what_we_saw",
	"why_it_matters", "evidence", "missing_data", "investigate_steps", "change_steps", "key",
	"savings_low", "savings_expected", "savings_high", "price_source", "measured_savings", "measured_status",
}

// utf8BOM starts the CSV file, so that a spreadsheet such as Excel reads it as UTF-8.
const utf8BOM = "\ufeff"

// renderCSV makes one row for each finding. A text cell that a spreadsheet
// could run as a formula gets a leading apostrophe. Number columns stay as they are.
// The byte order mark comes before the header row, so it never sits before a data cell.
func renderCSV(s Snapshot) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(utf8BOM)
	w := csv.NewWriter(&b)
	if err := w.Write(csvColumns); err != nil {
		return nil, err
	}
	for _, f := range s.Findings {
		evidence := make([]string, len(f.Evidence))
		for i, e := range f.Evidence {
			evidence[i] = e.ID + " " + e.Label + ": " + evidenceText(e)
		}
		row := []string{
			strconv.Itoa(f.Rank), cell(f.Title), cell(f.RuleName), string(f.Status), string(f.DetectionState), cell(reviewText(f)),
			s.Period.From.String(), s.Period.To.String(), string(f.Impact.Currency), savings.Plain(f.Impact.Amount),
			string(f.ImpactLabel), savings.Plain(f.Priority), string(f.Confidence), string(f.Risk), dateCell(f.EventStart),
			dateCell(f.EventEnd), f.FirstSeenAt.Format("2006-01-02"), cell(scopeText(f.Scope)), cell(f.Observation.Summary),
			cell(f.WhyItMatters), cell(strings.Join(evidence, "; ")), cell(strings.Join(f.MissingData, "; ")),
			cell(strings.Join(f.NextSteps.Investigate, "; ")), cell(strings.Join(f.NextSteps.Change, "; ")), cell(f.Key),
		}
		row = append(row, savingsCells(f)...)
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

// cell guards a text cell against formula injection. It guards a cell that starts
// with a tab or a line break. It also guards a cell whose first character after
// spaces and line breaks is "=", "+", "-", or "@".
// It also changes the no-break spaces of the amounts into spaces.
func cell(s string) string {
	s = strings.ReplaceAll(s, nbsp, " ")
	if s == "" {
		return s
	}
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if strings.ContainsRune("\t\r\n", rune(s[0])) || (trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		return "'" + s
	}
	return s
}

func dateCell(d *domain.Date) string {
	if d == nil {
		return ""
	}
	return d.String()
}

// mediaType is the media type of a report file.
func mediaType(f domain.ReportFormat) string {
	switch f {
	case domain.ReportMarkdown:
		return "text/markdown; charset=utf-8"
	case domain.ReportCSV:
		return "text/csv; charset=utf-8"
	case domain.ReportJSON:
		return "application/json"
	}
	return "text/html; charset=utf-8"
}

func sign(d domain.Decimal) int { return d.CmpTo(domain.DecimalOf(0)) }
