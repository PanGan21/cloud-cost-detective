package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
)

// aiError gives an error the exit code 4: the AI assistant gave no answer (section 9).
func aiError(err error) error { return &exitError{code: exitAI, err: err} }

// isConsentRequired reports whether an API error asks for consent for the endpoint.
func isConsentRequired(err error) bool {
	var e *apiError
	return errors.As(err, &e) && e.problem.Type == ai.ProblemConsentRequired
}

// confirm asks "Send? [y/N]" in a terminal. With no terminal, it fails with exit code 4.
func confirm(cmd *cobra.Command, lines []string) error {
	if !isTerminal(cmd.InOrStdin()) {
		return aiError(errors.New("This needs your consent to send data to the AI provider. Run it in a terminal or add --yes"))
	}
	out := cmd.ErrOrStderr()
	for _, l := range lines {
		fmt.Fprintln(out, l)
	}
	fmt.Fprint(out, "Send? [y/N] ")
	answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return aiError(errors.New("Nothing was sent"))
	}
	return nil
}

func newAskCommand() *cobra.Command {
	var yes bool
	var conversation string
	cmd := &cobra.Command{
		Use:   "ask QUESTION",
		Short: "Ask the AI assistant a question about your costs",
		Long: "Ask the AI assistant. The command prints the four answer sections and then the evidence list.\n" +
			"Each call starts a new conversation, unless --conversation gives one.\n" +
			"A hosted endpoint needs consent: a terminal shows what the question sends and asks \"Send? [y/N]\". --yes gives the consent.\n" +
			"The command stops with exit code 4 when the assistant gives no answer, and with exit code 2 when the workspace has no cost data.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cmd, func(c *client) error { return ask(cmd, c, args[0], conversation, yes) })
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "accept to send the question and its evidence to a hosted endpoint")
	cmd.Flags().StringVar(&conversation, "conversation", "", "ask in this conversation, so that the question can use the earlier answers")
	return cmd
}

func ask(cmd *cobra.Command, c *client, question, conversation string, yes bool) error {
	ctx := cmd.Context()
	var cov api.Coverage
	if err := c.do(ctx, http.MethodGet, "/coverage", nil, &cov); err != nil {
		return err
	}
	if cov.Empty {
		return dataError(errors.New("The workspace has no cost data to ask about. Import a billing file or run \"ccd sample\" first"))
	}
	if conversation == "" {
		var conv api.Conversation
		if err := c.do(ctx, http.MethodPost, "/ai/conversations", struct{}{}, &conv); err != nil {
			return aiExit(ctx, c, err)
		}
		conversation = conv.ID
	}
	req := api.AskRequest{Question: question, AcceptProvider: yes}
	var accepted api.JobAccepted
	err := c.do(ctx, http.MethodPost, "/ai/conversations/"+conversation+"/ask", req, &accepted)
	if isConsentRequired(err) {
		var preview api.QuestionPreview
		if err := c.do(ctx, http.MethodPost, "/ai/preview", api.QuestionPreviewRequest{Question: question}, &preview); err != nil {
			return aiExit(ctx, c, err)
		}
		if err := confirm(cmd, previewLines(preview)); err != nil {
			return err
		}
		req.AcceptProvider = true
		err = c.do(ctx, http.MethodPost, "/ai/conversations/"+conversation+"/ask", req, &accepted)
	}
	if err != nil {
		return aiExit(ctx, c, err)
	}
	job, err := c.wait(cmd, accepted.Job)
	res := job.AIAnswer
	if res == nil {
		if err == nil {
			err = errors.New("The job has no answer")
		}
		return aiError(err)
	}
	if flagJSON(cmd) {
		if perr := printJSON(cmd, res); perr != nil {
			return perr
		}
	} else {
		printAnswer(cmd.OutOrStdout(), *res)
	}
	// The error says why there is no answer, once, on standard error.
	if err != nil {
		return aiError(err)
	}
	if res.Status != ai.AnswerAnswered {
		return aiError(errors.New(redact.Clean(strings.TrimSpace(res.Error + " " + res.Fix))))
	}
	return nil
}

// aiExit gives the AI errors of the API the exit code 4, with the CLI step. Other errors keep their code.
func aiExit(ctx context.Context, c *client, err error) error {
	var e *apiError
	if errors.As(err, &e) && (e.problem.Type == ai.ProblemNotReady || e.problem.Type == ai.ProblemConsentRequired || e.problem.Status == http.StatusBadGateway) {
		return aiError(withCLIHint(ctx, c, err))
	}
	return err
}

// cliHints are the CLI steps for the reasons of the API, which name no command.
var cliHints = []struct{ reason, hint string }{
	{"The stored API key is for", ` Run "ccd ai set-key" to store the key for this AI provider`},
	{"The AI settings have no model name", ` Run "ccd ai set model NAME", then "ccd ai test"`},
	{"The model is not tested", ` Run "ccd ai test"`},
	{"You can enable the assistant only after", ` Run "ccd ai test" first`},
}

// offReason starts the reason of an assistant that is off. Its CLI step depends on the state of the settings.
const offReason = "The AI assistant is off"

// cliHint returns the CLI step for a reason of the API, or an empty string.
// status gives the state of the assistant, for the steps that depend on it.
func cliHint(reason string, status func() (api.AssistantStatus, error)) string {
	if strings.HasPrefix(reason, offReason) {
		s, err := status()
		if err != nil {
			return ""
		}
		return offHint(s)
	}
	for _, h := range cliHints {
		if strings.HasPrefix(reason, h.reason) {
			return h.hint
		}
	}
	return ""
}

// offHint gives the steps that enable the assistant from its current state.
func offHint(s api.AssistantStatus) string {
	switch {
	case s.Model == "":
		return ` Run "ccd ai set model NAME", then "ccd ai test", then "ccd ai set enabled true"`
	case s.Mode != ai.ModeTool && s.Mode != ai.ModeGuided:
		return ` Run "ccd ai test", then "ccd ai set enabled true"`
	}
	return ` Run "ccd ai set enabled true"`
}

// withCLIHint replaces the fix of an API error that names only the UI with the CLI step. The assistant is then not
// ready, so the error has the exit code 4.
func withCLIHint(ctx context.Context, c *client, err error) error {
	var e *apiError
	if !errors.As(err, &e) {
		return err
	}
	hint := cliHint(e.problem.Detail, func() (api.AssistantStatus, error) {
		var s api.AssistantStatus
		return s, c.do(ctx, http.MethodGet, "/ai/status", nil, &s)
	})
	if hint == "" {
		return err
	}
	return aiError(errors.New(e.problem.Detail + hint))
}

// previewLines are the lines of the consent sheet in the terminal (section 13.5.7).
func previewLines(p api.QuestionPreview) []string {
	lines := []string{"This question sends the following to " + p.EndpointHost + ":", "  Question: " + strconv.Quote(p.Question)}
	for _, s := range p.Sends[1:] {
		lines = append(lines, "  "+s)
	}
	if len(p.Tools) > 0 {
		lines = append(lines, "The model can ask for this data:")
	}
	for _, t := range p.Tools {
		lines = append(lines, "  "+t.Sends)
	}
	lines = append(lines, "Not sent: "+strings.Join(p.NotSent, ", "))
	if p.Evidence != "" {
		lines = append(lines, "The exact evidence:", p.Evidence)
	}
	return lines
}

func ids(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return "  [" + strings.Join(list, "] [") + "]"
}

// periodsText says which periods the evidence covers, with the dates of the app, for example "September 2026 compared
// with August 2026".
func periodsText(list []ai.DataPeriod) string {
	parts := make([]string, len(list))
	for i, p := range list {
		parts[i] = reports.PeriodText(p.Period)
		if c := p.ComparedWith; c != nil {
			parts[i] += " compared with " + reports.PeriodText(*c)
		}
	}
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + ", and " + parts[len(parts)-1]
}

// printAnswer prints the periods of the data, the four sections, and then the evidence list.
// A question with no answer prints no error here, because the error of the command says why.
func printAnswer(out io.Writer, r api.AnswerResult) {
	w := safeWriter{out}
	if len(r.Periods) > 0 {
		fmt.Fprintf(w, "Data used: %s.\n\n", periodsText(r.Periods))
	}
	if r.Status == ai.AnswerAnswered && r.Answer != nil {
		a := r.Answer
		if len(a.Facts) > 0 {
			fmt.Fprintln(w, "From your data")
			for _, f := range a.Facts {
				fmt.Fprintf(w, "- %s%s\n", f.Plain(), ids(f.Evidence))
			}
		}
		if len(a.PossibleCauses) > 0 {
			fmt.Fprintln(w, "\nPossible causes")
			for _, c := range a.PossibleCauses {
				fmt.Fprintf(w, "- %s%s\n", c.Plain(), ids(c.Evidence))
				if c.Test.Text != "" {
					fmt.Fprintf(w, "  Test it: %s\n", c.Test.Plain())
				}
			}
		}
		for _, s := range []struct {
			title string
			list  []ai.AnswerText
		}{{"Not known", a.Unknowns}, {"Next steps", a.NextSteps}} {
			if len(s.list) == 0 {
				continue
			}
			fmt.Fprintln(w, "\n"+s.title)
			for _, t := range s.list {
				fmt.Fprintf(w, "- %s\n", t.Plain())
			}
		}
		if r.LeftOut > 0 {
			if r.LeftOut == 1 {
				fmt.Fprintln(w, "\nThe tool removed 1 statement. It did not cite valid evidence.")
			} else {
				fmt.Fprintf(w, "\nThe tool removed %d statements. They did not cite valid evidence.\n", r.LeftOut)
			}
		}
	}
	if len(r.Evidence) == 0 {
		return
	}
	fmt.Fprintln(w, "\nEvidence")
	// Each item has a short label. --json shows the query of each item.
	t := newTable(w)
	for _, e := range r.Evidence {
		fmt.Fprintf(t, "%s\t%s\t%s\n", e.ID, e.Label, grouped(e.Value))
	}
	_ = t.Flush()
	fmt.Fprintf(w, "\nConversation %s, question %d.\n", r.ConversationID, r.Turn)
}

// decimalNumber is a number with a decimal part, for example an amount. A number with no decimal part can be a year, so it stays.
var decimalNumber = regexp.MustCompile(`[0-9]+\.[0-9]+`)

// grouped puts a comma between the groups of thousands of each decimal number of an evidence value, as in the UI:
// "5447.45 USD" becomes "5,447.45 USD". A number inside a word, a name, or a version, such as "1.2.3", stays.
func grouped(value string) string {
	var b strings.Builder
	last := 0
	for _, loc := range decimalNumber.FindAllStringIndex(value, -1) {
		start, end := loc[0], loc[1]
		sign := start > 0 && value[start-1] == '-' && (start == 1 || strings.IndexByte(" (", value[start-2]) >= 0)
		if (start > 0 && !sign && joined(value[start-1])) || (end < len(value) && joined(value[end])) {
			continue
		}
		b.WriteString(value[last:start] + domain.Grouped(value[start:end], "-"))
		last = end
	}
	return b.String() + value[last:]
}

// joined reports whether a character next to a number makes the number part of a longer token.
func joined(c byte) bool {
	return strings.IndexByte(".,-_:/=", c) >= 0 || ('a' <= c|0x20 && c|0x20 <= 'z')
}

// safeWriter deletes the control and format characters except line breaks and
// tabs. Answer texts and real names from the billing data can hold escape
// sequences, which must not change the terminal.
type safeWriter struct{ w io.Writer }

func (s safeWriter) Write(p []byte) (int, error) {
	text := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if redact.Clean(string(r)) == "" {
			return -1
		}
		return r
	}, string(p))
	if _, err := io.WriteString(s.w, text); err != nil {
		return 0, err
	}
	return len(p), nil
}

func newAICommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ai",
		Short: "Show or change the AI settings, test the model, and manage the API key and the AI log",
		Args:  cobra.NoArgs,
		RunE:  aiStatus,
	}
	cmd.AddCommand(&cobra.Command{
		Use: "status", Short: "Show whether the AI assistant is ready and where questions go", Args: cobra.NoArgs, RunE: aiStatus,
	}, &cobra.Command{
		Use: "test", Short: "Test the model and store the mode", Args: cobra.NoArgs, RunE: aiTest,
		Long: "Test the model and store the mode. The command prints the mode and the result of each test prompt.\n" +
			"When the mode is not_available, the command stops with exit code 4.",
	}, &cobra.Command{
		Use: "set KEY VALUE", Short: "Change one AI setting, for example \"ccd ai set model llama3.1:8b\"", Args: cobra.ExactArgs(2), RunE: aiSet,
	}, &cobra.Command{
		Use: "set-key", Short: "Store the API key, read from standard input", Args: cobra.NoArgs, RunE: aiSetKey,
	}, &cobra.Command{
		Use: "delete-key", Short: "Delete the stored API key", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withClient(cmd, func(c *client) error {
				var out api.AssistantSettingsResponse
				if err := c.do(cmd.Context(), http.MethodDelete, "/ai/key", nil, &out); err != nil {
					return err
				}
				return report(cmd, out, "Deleted the API key.\n")
			})
		},
	}, &cobra.Command{
		Use: "log", Short: "List the AI log, newest first", Args: cobra.NoArgs, RunE: aiLog,
	}, &cobra.Command{
		Use: "delete-log", Short: "Delete the AI log and all conversations permanently. The stand-in names stay", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withClient(cmd, func(c *client) error {
				if err := c.do(cmd.Context(), http.MethodDelete, "/ai/log?permanent=true", nil, nil); err != nil {
					return err
				}
				return report(cmd, struct{}{}, "Deleted the AI log.\n")
			})
		},
	})
	return cmd
}

func aiStatus(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var s api.AssistantStatus
		if err := c.do(cmd.Context(), http.MethodGet, "/ai/status", nil, &s); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, s)
		}
		where := "hosted"
		if s.Local {
			where = "on this computer"
		}
		t := newTable(cmd.OutOrStdout())
		fmt.Fprintf(t, "Ready\t%s\n", yesNo(s.Ready))
		fmt.Fprintf(t, "On\t%s\n", yesNo(s.Enabled))
		fmt.Fprintf(t, "Endpoint\t%s (%s)\n", s.EndpointHost, where)
		fmt.Fprintf(t, "Model\t%s\n", s.Model)
		fmt.Fprintf(t, "Mode\t%s\n", s.Mode)
		if s.TestedAt != nil {
			zone, err := reportingZone(cmd.Context(), c)
			if err != nil {
				return err
			}
			fmt.Fprintf(t, "Tested\t%s\n", localTime(*s.TestedAt, zone))
		}
		fmt.Fprintf(t, "API key\t%s\n", s.APIKeyStore)
		fmt.Fprintf(t, "Consent needed\t%s\n", yesNo(s.ConsentNeeded))
		if err := t.Flush(); err != nil {
			return err
		}
		if !s.Ready {
			text := s.Reason + " " + s.Fix
			if hint := cliHint(s.Reason, func() (api.AssistantStatus, error) { return s, nil }); hint != "" {
				text += hint + "."
			}
			fmt.Fprintln(cmd.OutOrStdout(), text)
		}
		return nil
	})
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func aiTest(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var r api.ModelTest
		if err := c.do(cmd.Context(), http.MethodPost, "/ai/provider/test", nil, &r); err != nil {
			return withCLIHint(cmd.Context(), c, err)
		}
		if flagJSON(cmd) {
			if err := printJSON(cmd, r); err != nil {
				return err
			}
			return modeError(r.Mode)
		}
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Mode: %s.\n", r.Mode)
		for _, s := range []struct {
			name string
			step ai.ModelTestStep
		}{{"JSON test", r.JSONTest}, {"Tool test", r.ToolTest}} {
			if s.step.Passed {
				fmt.Fprintf(out, "%s: passed.\n", s.name)
			} else {
				fmt.Fprintln(out, strings.TrimSpace(fmt.Sprintf("%s: failed. %s %s", s.name, s.step.Reason, s.step.Fix)))
			}
		}
		if r.Mode != ai.ModeTool && r.Mode != ai.ModeGuided {
			return modeError(r.Mode)
		}
		var s api.AssistantStatus
		if err := c.do(cmd.Context(), http.MethodGet, "/ai/status", nil, &s); err != nil {
			return err
		}
		if !s.Enabled {
			fmt.Fprintln(out, "Run \"ccd ai set enabled true\" to turn on the assistant.")
		}
		return nil
	})
}

// modeError gives a model that the assistant cannot use the exit code 4.
func modeError(mode ai.AssistantMode) error {
	if mode != ai.ModeNotAvailable {
		return nil
	}
	return aiError(errors.New(`The assistant cannot use this model. Use a model that supports JSON output, then run "ccd ai test" again`))
}

// aiSet changes one AI setting. The value has the type of the setting: true
// or false, a whole number, a list separated by commas, or text.
func aiSet(cmd *cobra.Command, args []string) error {
	key, text := args[0], args[1]
	return withClient(cmd, func(c *client) error {
		var cur api.AssistantSettingsResponse
		if err := c.do(cmd.Context(), http.MethodGet, "/ai/settings", nil, &cur); err != nil {
			return err
		}
		data, err := json.Marshal(cur.AssistantSettings)
		if err != nil {
			return err
		}
		var values map[string]any
		if err := json.Unmarshal(data, &values); err != nil {
			return err
		}
		old, ok := values[key]
		if !ok {
			return unknownSetting(key, values)
		}
		switch old.(type) {
		case bool:
			b, err := strconv.ParseBool(text)
			if err != nil {
				return fmt.Errorf("%s needs true or false, not %q", key, text)
			}
			values[key] = b
		case float64:
			n, err := strconv.Atoi(text)
			if err != nil {
				return fmt.Errorf("%s needs a whole number, not %q", key, text)
			}
			values[key] = n
		case []any, nil:
			list := []string{}
			for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' }) {
				if p := strings.TrimSpace(part); p != "" {
					list = append(list, p)
				}
			}
			values[key] = list
		default:
			if strings.TrimSpace(text) == "" {
				return fmt.Errorf("%s needs a value, for example: ccd ai set %s %s", key, key, settingExample(key))
			}
			values[key] = text
		}
		var out api.AssistantSettingsResponse
		if err := c.do(cmd.Context(), http.MethodPut, "/ai/settings", values, &out); err != nil {
			return withCLIHint(cmd.Context(), c, err)
		}
		return report(cmd, out, "Changed %s to %s.\n", key, text)
	})
}

// settingExample is an example value of a text setting.
func settingExample(key string) string {
	if key == "endpoint" {
		return "http://127.0.0.1:11434/v1"
	}
	return "llama3.1:8b"
}

// readKey reads the API key from standard input. In a terminal, the key does not show as the user types it.
func readKey(cmd *cobra.Command) (string, error) {
	return readSecret(cmd, "Paste the API key and press Enter: ", "the API key")
}

// readSecret reads a secret from standard input. In a terminal, it shows the prompt, and the secret does not show
// as the user types it. what names the secret in an error, for example "the API key".
func readSecret(cmd *cobra.Command, prompt, what string) (string, error) {
	in := cmd.InOrStdin()
	if f, ok := in.(*os.File); ok && isTerminal(f) {
		fmt.Fprint(cmd.ErrOrStderr(), prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", fmt.Errorf("read %s from the terminal: %w", what, err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read %s from standard input: %w", what, err)
	}
	return strings.TrimSpace(line), nil
}

func aiSetKey(cmd *cobra.Command, _ []string) error {
	key, err := readKey(cmd)
	if err != nil {
		return err
	}
	if key == "" {
		return errors.New("Standard input has no API key. Give it on standard input, for example: ccd ai set-key < key.txt")
	}
	return withClient(cmd, func(c *client) error {
		var out api.AssistantSettingsResponse
		if err := c.do(cmd.Context(), http.MethodPut, "/ai/key", api.APIKeyRequest{Key: key}, &out); err != nil {
			return err
		}
		return report(cmd, out, "Stored the API key in the %s store. Run \"ccd ai test\" to test the model with it.\n", out.APIKeyStore)
	})
}

func aiLog(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var l api.LogList
		if err := c.do(cmd.Context(), http.MethodGet, "/ai/log?limit=1000", nil, &l); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, l)
		}
		out := cmd.OutOrStdout()
		if l.Count == 0 {
			fmt.Fprintln(out, "The AI log is empty. Questions and AI report paragraphs appear here.")
			return nil
		}
		zone, err := reportingZone(cmd.Context(), c)
		if err != nil {
			return err
		}
		t := newTable(safeWriter{out})
		fmt.Fprintln(t, "ID\tAT\tSOURCE\tSTATUS\tQUESTION")
		for _, e := range l.Entries {
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", e.ID, localTime(e.At, zone), e.Source, e.Status, e.Question)
		}
		if err := t.Flush(); err != nil {
			return err
		}
		fmt.Fprintf(out, "%d rows, %d bytes.\n", l.Count, l.SizeBytes)
		return nil
	})
}

// reportingZone returns the reporting time zone of the workspace settings, in which the CLI shows instants.
func reportingZone(ctx context.Context, c *client) (*time.Location, error) {
	var set api.Settings
	if err := c.do(ctx, http.MethodGet, "/settings", nil, &set); err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(set.ReportingTimeZone)
	if err != nil {
		return nil, fmt.Errorf("The reporting time zone %q is not known. Change it with \"ccd settings set reporting_time_zone ZONE\": %w", set.ReportingTimeZone, err)
	}
	return zone, nil
}

// localTime shows an instant in a time zone, with the zone, for example "2026-10-01 14:03 CEST".
func localTime(t time.Time, zone *time.Location) string {
	return t.In(zone).Format("2006-01-02 15:04 MST")
}
