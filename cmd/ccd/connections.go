package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
)

func newConnectionsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "connections",
		Short: "Show and change the connections to Prometheus, OpenCost, Kubernetes, and Docker",
		Args:  cobra.NoArgs,
		RunE:  listConnections,
	}
	var name string
	add := &cobra.Command{
		Use:   "add CONNECTOR",
		Short: "Add a connection with the default fields and test it",
		Args:  exactArgs(1, `Name a connector, for example "ccd connections add prometheus".`),
		RunE: func(cmd *cobra.Command, args []string) error {
			var namePtr *string
			if cmd.Flags().Changed("name") {
				namePtr = &name
			}
			return addConnection(cmd, args[0], namePtr)
		},
	}
	add.Flags().StringVar(&name, "name", "", "the name of the connection. The default is the connector name")
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the connections",
		Args:  cobra.NoArgs,
		RunE:  listConnections,
	}, &cobra.Command{
		Use:   "show NAME",
		Short: "Show a connection with its fields and the environment variable of its secret",
		Args:  exactArgs(1, `Name a connection, for example "ccd connections show Prometheus". Run "ccd connections" to see the names.`),
		RunE:  showConnection,
	}, add, &cobra.Command{
		Use:   "set NAME FIELD VALUE",
		Short: "Change one field of a connection, for example \"ccd connections set Prometheus url https://prom.example.com\"",
		Args:  exactArgs(3, `Name a connection, a field, and a value, for example "ccd connections set Prometheus url https://prom.example.com".`),
		RunE:  setConnectionField,
	}, &cobra.Command{
		Use:   "set-secret NAME",
		Short: "Store the password or the token of a connection, read from standard input",
		Args:  exactArgs(1, `Name a connection, for example "ccd connections set-secret Prometheus < token.txt".`),
		RunE:  setConnectionSecret,
	}, &cobra.Command{
		Use:   "test NAME",
		Short: "Test a connection and print each check with its fix",
		Args:  exactArgs(1, `Name a connection, for example "ccd connections test Prometheus". Run "ccd connections" to see the names.`),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cmd, func(c *client) error {
				conn, err := findConnection(cmd, c, args[0])
				if err != nil {
					return err
				}
				return testConnection(cmd, c, conn)
			})
		},
	}, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a connection and its secret permanently. Its imports stay",
		Args:  exactArgs(1, `Name a connection, for example "ccd connections delete Prometheus". Run "ccd connections" to see the names.`),
		RunE:  deleteConnection,
	})
	return cmd
}

func newFetchCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "fetch [NAME...]",
		Short: "Fetch from connections. With no name, fetch from each ready connection",
		RunE:  fetchConnections,
	}
}

// connectionFailed gives an error the exit code of a failed test or fetch (section 9).
func connectionFailed(err error) error { return &exitError{code: exitConnection, err: err} }

// usernameFix gives a missing user name the fix of the CLI. The command changes one field, so the user name must come first.
func usernameFix(err error, name string) error {
	var e *apiError
	if errors.As(err, &e) && e.problem.Type == connectors.ProblemInvalid && len(e.problem.Errors) == 1 &&
		e.problem.Errors[0].Location == "body.config.username" {
		e.problem.Fix = fmt.Sprintf("Add the user name, for example \"ccd connections set %s username USER\".", name)
	}
	return err
}

// valueError makes a field that is not valid a usage error, because the value of the command is not valid.
func valueError(err error) error {
	var e *apiError
	if errors.As(err, &e) && e.problem.Type == connectors.ProblemInvalid {
		return &exitError{code: exitUsage, err: err}
	}
	return err
}

func listConnections(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var list api.ConnectionList
		if err := c.do(cmd.Context(), http.MethodGet, "/connections", nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		out := cmd.OutOrStdout()
		if len(list.Connections) == 0 {
			fmt.Fprintln(out, `No connections yet. Add one, for example "ccd connections add prometheus".`)
			return nil
		}
		zone, err := reportingZone(cmd.Context(), c)
		if err != nil {
			return err
		}
		t := newTable(safeWriter{out})
		fmt.Fprintln(t, "NAME\tCONNECTOR\tTARGET\tREADY\tLAST FETCH\tNEXT FETCH")
		for _, conn := range list.Connections {
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", conn.Name, conn.Connector, conn.Target, readyText(conn), lastFetchText(conn, zone), nextFetchText(conn, zone))
		}
		return t.Flush()
	})
}

func readyText(conn api.Connection) string {
	switch {
	case !conn.Available:
		return conn.Reason
	case conn.Ready:
		return "yes"
	case conn.TestedAt == nil:
		return "not tested"
	}
	return "no"
}

func lastFetchText(conn api.Connection, zone *time.Location) string {
	if conn.LastFetch == nil {
		return "-"
	}
	return fmt.Sprintf("%s, %s", localTime(conn.LastFetch.StartedAt, zone), conn.LastFetch.Status)
}

func nextFetchText(conn api.Connection, zone *time.Location) string {
	switch {
	case conn.IntervalHours == 0:
		return "only when you run it"
	case conn.NextFetchAt == nil:
		return "-"
	}
	return localTime(*conn.NextFetchAt, zone)
}

// findConnection returns the connection with the name, or with the ID. The name ignores case.
func findConnection(cmd *cobra.Command, c *client, name string) (api.Connection, error) {
	var list api.ConnectionList
	if err := c.do(cmd.Context(), http.MethodGet, "/connections", nil, &list); err != nil {
		return api.Connection{}, err
	}
	for _, conn := range list.Connections {
		if strings.EqualFold(conn.Name, name) || conn.ID == name {
			return conn, nil
		}
	}
	return api.Connection{}, fmt.Errorf(`No connection has the name %q. Run "ccd connections" to see the names`, name)
}

func showConnection(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		conn, err := findConnection(cmd, c, args[0])
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, conn)
		}
		zone, err := reportingZone(cmd.Context(), c)
		if err != nil {
			return err
		}
		t := newTable(safeWriter{cmd.OutOrStdout()})
		fmt.Fprintf(t, "Name\t%s\n", conn.Name)
		fmt.Fprintf(t, "ID\t%s\n", conn.ID)
		fmt.Fprintf(t, "Connector\t%s\n", conn.Connector)
		fmt.Fprintf(t, "Target\t%s\n", conn.Target)
		keys := make([]string, 0, len(conn.Config))
		for k := range conn.Config {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(t, "%s\t%s\n", k, configText(conn.Config[k]))
		}
		if conn.HasSecret {
			fmt.Fprintf(t, "Secret\t%s\n", secretText(conn))
			fmt.Fprintf(t, "Secret variable\t%s\n", conn.SecretEnv)
		}
		fmt.Fprintf(t, "Interval\t%s\n", intervalText(conn.IntervalHours))
		fmt.Fprintf(t, "Ready\t%s\n", readyText(conn))
		if conn.TestedAt != nil {
			fmt.Fprintf(t, "Tested\t%s\n", localTime(*conn.TestedAt, zone))
		}
		fmt.Fprintf(t, "Last fetch\t%s\n", lastFetchText(conn, zone))
		fmt.Fprintf(t, "Next fetch\t%s\n", nextFetchText(conn, zone))
		if err := t.Flush(); err != nil {
			return err
		}
		if conn.LastFetch != nil && conn.LastFetch.Error != nil {
			fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace("The last fetch failed: "+conn.LastFetch.Error.Detail+" "+conn.LastFetch.Error.Fix))
		}
		return nil
	})
}

// configText shows a value of the config: a text, a list separated by commas, or the number of queries.
func configText(v any) string {
	switch x := v.(type) {
	case string:
		if x == "" {
			return "-"
		}
		return x
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return fmt.Sprintf("%d items", len(x))
			}
			parts = append(parts, s)
		}
		if len(parts) == 0 {
			return "-"
		}
		return strings.Join(parts, ", ")
	}
	return fmt.Sprint(v)
}

func secretText(conn api.Connection) string {
	if !conn.SecretSet {
		return "not set"
	}
	return "set, in the " + string(conn.SecretStore) + " store"
}

func intervalText(hours int) string {
	switch hours {
	case 0:
		return "only when you run it"
	case 1:
		return "each hour"
	}
	return fmt.Sprintf("each %d hours", hours)
}

func addConnection(cmd *cobra.Command, connector string, name *string) error {
	return withClient(cmd, func(c *client) error {
		var conn api.Connection
		body := api.ConnectionCreate{Connector: connector, Name: name}
		if err := c.do(cmd.Context(), http.MethodPost, "/connections", body, &conn); err != nil {
			return valueError(err)
		}
		if !flagJSON(cmd) {
			fmt.Fprintf(cmd.OutOrStdout(), "Added the connection %s.\n", conn.Name)
		}
		return testConnection(cmd, c, conn)
	})
}

// testConnection runs the test and prints each check. A failed check gives the exit code 5.
func testConnection(cmd *cobra.Command, c *client, conn api.Connection) error {
	var result api.ConnectionTest
	if err := c.do(cmd.Context(), http.MethodPost, "/connections/"+conn.ID+"/test", nil, &result); err != nil {
		return err
	}
	if flagJSON(cmd) {
		if err := printJSON(cmd, result); err != nil {
			return err
		}
	} else {
		w := safeWriter{cmd.OutOrStdout()}
		for _, check := range result.Checks {
			fmt.Fprintln(w, strings.TrimSpace(fmt.Sprintf("%s: %s %s", checkWord[check.State], check.Text, check.Fix)))
		}
	}
	if !result.Ready {
		return connectionFailed(fmt.Errorf("The test of %s has a failed check. Correct it, then run \"ccd connections test %s\"", conn.Name, conn.Name))
	}
	return nil
}

var checkWord = map[connectors.TestState]string{
	connectors.TestPassed:  "Passed",
	connectors.TestWarning: "Warning",
	connectors.TestFailed:  "Failed",
}

// setConnectionField changes one field. name and interval_hours are common fields. A list field takes values
// separated by commas, and the field queries takes @FILE with a YAML list.
func setConnectionField(cmd *cobra.Command, args []string) error {
	name, field, value := args[0], args[1], args[2]
	return withClient(cmd, func(c *client) error {
		conn, err := findConnection(cmd, c, name)
		if err != nil {
			return err
		}
		body := api.ConnectionChange{Config: conn.Config}
		switch field {
		case "name":
			body.Name = &value
		case "interval_hours":
			n, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("interval_hours needs a whole number, not %q", value)
			}
			body.IntervalHours = &n
		default:
			f, err := connectorField(cmd, c, conn, field)
			if err != nil {
				return err
			}
			v, err := fieldValue(f, value)
			if err != nil {
				return err
			}
			body.Config[field] = v
		}
		var out api.Connection
		if err := c.do(cmd.Context(), http.MethodPut, "/connections/"+conn.ID, body, &out); err != nil {
			return valueError(usernameFix(err, conn.Name))
		}
		if flagJSON(cmd) {
			return printJSON(cmd, out)
		}
		w := cmd.OutOrStdout()
		fmt.Fprintf(w, "Changed %s of %s.\n", field, out.Name)
		if out.SecretRemoved {
			fmt.Fprintf(w, "The address or the sign-in type changed, so the tool deleted the stored secret. Run \"ccd connections set-secret %s\".\n", out.Name)
		}
		if out.TestResult == nil && conn.TestResult != nil {
			fmt.Fprintf(w, "Run \"ccd connections test %s\" to test the changed connection.\n", out.Name)
		}
		return nil
	})
}

// connectorField returns the field of the connector of a connection.
func connectorField(cmd *cobra.Command, c *client, conn api.Connection, name string) (api.ConnectorField, error) {
	var list api.ConnectorList
	if err := c.do(cmd.Context(), http.MethodGet, "/connectors", nil, &list); err != nil {
		return api.ConnectorField{}, err
	}
	i := slices.IndexFunc(list.Connectors, func(x api.Connector) bool { return x.ID == conn.Connector })
	if i < 0 {
		return api.ConnectorField{}, fmt.Errorf("This version of ccd has no %s connector", conn.Connector)
	}
	names := []string{"name", "interval_hours"}
	for _, f := range list.Connectors[i].Fields {
		if f.Type == connectors.FieldSecret {
			continue
		}
		if f.Name == name {
			return f, nil
		}
		names = append(names, f.Name)
	}
	if slices.ContainsFunc(list.Connectors[i].Fields, func(f api.ConnectorField) bool { return f.Name == name && f.Type == connectors.FieldSecret }) {
		return api.ConnectorField{}, fmt.Errorf(`Store the secret with "ccd connections set-secret %s"`, conn.Name)
	}
	return api.ConnectorField{}, fmt.Errorf("A %s connection has no field %q. The fields are: %s", list.Connectors[i].Name, name, strings.Join(names, ", "))
}

// fieldValue changes the text of the command into the value of the field.
func fieldValue(f api.ConnectorField, value string) (any, error) {
	switch f.Type {
	case connectors.FieldList:
		list := []string{}
		for _, part := range strings.Split(value, ",") {
			if p := strings.TrimSpace(part); p != "" {
				list = append(list, p)
			}
		}
		return list, nil
	case connectors.FieldQueries:
		path, ok := strings.CutPrefix(value, "@")
		if !ok || path == "" {
			return nil, fmt.Errorf("%s takes @FILE, a YAML file with the list of queries, for example @queries.yaml", f.Name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("Cannot read %s: %w", path, err)
		}
		var list []any
		if err := yaml.Unmarshal(data, &list); err != nil {
			return nil, fmt.Errorf("The file %s is not a YAML list of queries", path)
		}
		return list, nil
	}
	return value, nil
}

func setConnectionSecret(cmd *cobra.Command, args []string) error {
	secret, err := readSecret(cmd, "Paste the password or the token and press Enter: ", "the secret")
	if err != nil {
		return err
	}
	if secret == "" {
		return errors.New("Standard input has no secret. Give it on standard input, for example: ccd connections set-secret NAME < token.txt")
	}
	return withClient(cmd, func(c *client) error {
		conn, err := findConnection(cmd, c, args[0])
		if err != nil {
			return err
		}
		var out api.Connection
		if err := c.do(cmd.Context(), http.MethodPut, "/connections/"+conn.ID+"/secret", api.ConnectionSecret{Secret: secret}, &out); err != nil {
			return err
		}
		return report(cmd, out, "Stored the secret of %s in the %s store. Run \"ccd connections test %s\" to test it.\n", out.Name, out.SecretStore, out.Name)
	})
}

func deleteConnection(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		conn, err := findConnection(cmd, c, args[0])
		if err != nil {
			return err
		}
		if err := c.do(cmd.Context(), http.MethodDelete, "/connections/"+conn.ID+"?permanent=true", nil, nil); err != nil {
			return err
		}
		return report(cmd, struct{}{}, "Deleted the connection %s and its secret. Its imports stay.\n", conn.Name)
	})
}

// fetchResult is the result of the fetch of one connection, for --json.
type fetchResult struct {
	Connection string        `json:"connection"`
	Fetch      *api.FetchRun `json:"fetch,omitempty"`
	Error      *api.JobError `json:"error,omitempty"`
}

// fetchConnections fetches from the named connections, or from each ready connection. A failed fetch prints its
// error and fix, and the command continues with the next connection. Then it exits with the code 5.
func fetchConnections(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		var list api.ConnectionList
		if err := c.do(cmd.Context(), http.MethodGet, "/connections", nil, &list); err != nil {
			return err
		}
		targets, err := fetchTargets(list.Connections, args)
		if err != nil {
			return err
		}
		if len(targets) == 0 {
			text := `No connection is ready. Run "ccd connections test NAME" to see what to fix.`
			if len(list.Connections) == 0 {
				text = `No connections yet. Add one, for example "ccd connections add prometheus".`
			}
			return report(cmd, []fetchResult{}, "%s\n", text)
		}
		zone, err := reportingZone(cmd.Context(), c)
		if err != nil {
			return err
		}
		results := make([]fetchResult, 0, len(targets))
		failed, imported := 0, false
		for _, conn := range targets {
			r, err := fetchOne(cmd, c, conn)
			if err != nil {
				return err
			}
			results = append(results, r)
			if r.Error != nil {
				failed++
			}
			imported = imported || r.Fetch != nil && len(r.Fetch.Imports) > 0
			if !flagJSON(cmd) {
				printFetch(cmd, r, zone)
			}
		}
		// The fetches of ccd fetch start no analysis run, so the command starts one after the last fetch (section 5.9.3).
		// Without a server, the end of the command stops the job queue, so the analysis run must end first.
		if imported {
			if err := analyzeAndWait(cmd, c); err != nil {
				return err
			}
		}
		if flagJSON(cmd) {
			if err := printJSON(cmd, results); err != nil {
				return err
			}
		}
		if failed > 0 {
			return connectionFailed(fmt.Errorf("%d of %d fetches failed", failed, len(targets)))
		}
		return nil
	})
}

// analyzeAndWait starts an analysis run, or joins the run that waits, and waits for it. A workspace with no cost data
// gets no run, because the rules have nothing to analyze.
func analyzeAndWait(cmd *cobra.Command, c *client) error {
	var accepted api.JobAccepted
	if err := c.do(cmd.Context(), http.MethodPost, "/analysis-runs", nil, &accepted); err != nil {
		var e *apiError
		if errors.As(err, &e) && e.problem.Status == http.StatusConflict {
			return nil
		}
		return err
	}
	_, err := c.wait(cmd, accepted.Job)
	return err
}

// fetchTargets returns the named connections, or with no name each ready connection.
func fetchTargets(all []api.Connection, names []string) ([]api.Connection, error) {
	if len(names) == 0 {
		var ready []api.Connection
		for _, conn := range all {
			if conn.Ready && conn.Available {
				ready = append(ready, conn)
			}
		}
		return ready, nil
	}
	out := make([]api.Connection, 0, len(names))
	for _, name := range names {
		i := slices.IndexFunc(all, func(conn api.Connection) bool { return strings.EqualFold(conn.Name, name) || conn.ID == name })
		if i < 0 {
			return nil, fmt.Errorf(`No connection has the name %q. Run "ccd connections" to see the names`, name)
		}
		out = append(out, all[i])
	}
	return out, nil
}

// fetchOne fetches from one connection and waits for the fetch. A failed fetch is a result, not an error.
func fetchOne(cmd *cobra.Command, c *client, conn api.Connection) (fetchResult, error) {
	r := fetchResult{Connection: conn.Name}
	var accepted api.JobAccepted
	if err := c.do(cmd.Context(), http.MethodPost, "/connections/"+conn.ID+"/fetch?trigger=cli", nil, &accepted); err != nil {
		var e *apiError
		if !errors.As(err, &e) {
			return r, err
		}
		r.Error = &api.JobError{Title: jobs.FetchFailed, Detail: e.problem.Detail, Fix: e.problem.Fix}
		return r, nil
	}
	job, err := c.wait(cmd, accepted.Job)
	if job.Status != domain.JobFailed && err != nil {
		return r, err
	}
	if job.FetchRunID != "" {
		var list api.FetchList
		if err := c.do(cmd.Context(), http.MethodGet, "/connections/"+conn.ID+"/fetches?limit=500", nil, &list); err != nil {
			return r, err
		}
		if i := slices.IndexFunc(list.Fetches, func(f api.FetchRun) bool { return f.ID == job.FetchRunID }); i >= 0 {
			r.Fetch = &list.Fetches[i]
		}
	}
	if job.Status == domain.JobFailed {
		r.Error = job.Error
		if r.Error == nil {
			r.Error = &api.JobError{Title: jobs.FetchFailed, Detail: "The fetch failed."}
		}
	}
	return r, nil
}

// printFetch prints the summary of a fetch, for example
// "Prometheus: 86,400 samples from Nov 6, 10:00 to Nov 7, 09:50." A failed fetch prints its error and fix.
func printFetch(cmd *cobra.Command, r fetchResult, zone *time.Location) {
	out := safeWriter{cmd.OutOrStdout()}
	if r.Error != nil {
		fmt.Fprintln(safeWriter{cmd.ErrOrStderr()}, strings.TrimSpace(fmt.Sprintf("%s: %s %s", r.Connection, r.Error.Detail, r.Error.Fix)))
		return
	}
	if r.Fetch == nil {
		fmt.Fprintf(out, "%s: done.\n", r.Connection)
		return
	}
	f := r.Fetch
	notes := slices.DeleteFunc(slices.Clone(f.Notes), func(n string) bool { return n == connectors.NoNewData })
	counts := rowCounts(f.Rows)
	if counts == "" {
		fmt.Fprintf(out, "%s: %s\n", r.Connection, connectors.NoNewData)
	} else {
		line := r.Connection + ": " + counts
		if f.PeriodFrom != nil && f.PeriodTo != nil {
			line += " from " + shortTime(*f.PeriodFrom, zone) + " to " + shortTime(*f.PeriodTo, zone)
		}
		fmt.Fprintln(out, line+".")
	}
	for _, n := range notes {
		fmt.Fprintln(out, "  "+n)
	}
}

// kindWords are the words of the rows of each kind, as in "ccd imports show".
var kindWords = []struct {
	kind domain.ImportKind
	word string
}{
	{domain.KindMetrics, "sample"},
	{domain.KindInventory, "record"},
	{domain.KindBilling, "cost record"},
}

// rowCounts names the new rows of each kind, for example "86,400 samples and 120 cost records". It is empty with no rows.
func rowCounts(rows map[string]int64) string {
	var parts []string
	for _, k := range kindWords {
		if n := rows[string(k.kind)]; n > 0 {
			parts = append(parts, countOf(n, k.word))
		}
	}
	return strings.Join(parts, " and ")
}

// shortTime shows an instant without the year, for example "Nov 6, 10:00".
func shortTime(t time.Time, zone *time.Location) string {
	return t.In(zone).Format("Jan 2, 15:04")
}
