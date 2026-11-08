package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/kubernetes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

func newConnectionsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "connections",
		Short: "Show and change the connections to Prometheus, OpenCost, Kubernetes, and Docker",
		Args:  cobra.NoArgs,
		RunE:  listConnections,
	}
	types := strings.Join(connectionTypes(), ", ")
	var name string
	add := &cobra.Command{
		Use:   "add TYPE",
		Short: "Add a connection with the default fields and test it",
		Long:  "Add a connection with the default fields and test it.\n\nThe types are: " + types + ".",
		Args:  exactArgs(1, `Name a connection type, for example "ccd connections add prometheus". The types are: `+types+"."),
		RunE: func(cmd *cobra.Command, args []string) error {
			var namePtr *string
			if cmd.Flags().Changed("name") {
				namePtr = &name
			}
			return addConnection(cmd, args[0], namePtr)
		},
	}
	add.Flags().StringVar(&name, "name", "", "the name of the connection, by default the name of the type, for example Prometheus")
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
		Short: "Change one field of a connection",
		Long:  setHelp(),
		Args:  exactArgs(3, `Name a connection, a field, and a value, for example "ccd connections set Prometheus url https://prom.example.com".`),
		RunE:  setConnectionField,
	}, &cobra.Command{
		Use:   "set-secret NAME",
		Short: "Store the password or the token of a connection, from standard input",
		Long: "Store the password or the token of a connection. The command reads it from standard input, for example " +
			"\"ccd connections set-secret Prometheus < token.txt\". In a terminal, it asks for the secret and does not show it.",
		Args: exactArgs(1, `Name a connection, for example "ccd connections set-secret Prometheus < token.txt".`),
		RunE: setConnectionSecret,
	}, &cobra.Command{
		Use:   "test NAME",
		Short: "Test a connection and print each check with its fix",
		Args:  exactArgs(1, `Name a connection, for example "ccd connections test Prometheus". Run "ccd connections" to see the names.`),
		RunE:  testConnectionCommand,
	}, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a connection and its secret permanently",
		Long:  "Delete a connection and its secret permanently. Its imports stay.",
		Args:  exactArgs(1, `Name a connection, for example "ccd connections delete Prometheus". Run "ccd connections" to see the names.`),
		RunE:  deleteConnection,
	})
	return cmd
}

func newFetchCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "fetch [NAME...]",
		Short: "Fetch new data from connections",
		Long: `Fetch new data from connections. With no name, the command fetches from each ready connection.

The command waits for each fetch and prints its summary. After the last fetch, it starts one analysis run if a fetch
imported data, and waits for it.

A scheduler such as cron can run the command, for example each hour:

  0 * * * * ccd fetch

Exit code 5 means that a fetch failed or that Ctrl+C stopped it.`,
		RunE: fetchConnections,
	}
}

// connectionTypes are the IDs of the built-in connectors, for example "prometheus".
func connectionTypes() []string {
	var ids []string
	for _, c := range builtInConnectors(slog.Default()) {
		ids = append(ids, c.ID())
	}
	return ids
}

// setHelp is the help of "ccd connections set" with the fields of each connection type.
func setHelp() string {
	var b strings.Builder
	b.WriteString(`Change one field of a connection, for example "ccd connections set Prometheus url https://prom.example.com".

Each connection has the fields name and interval_hours. A list field takes values separated by commas. The field
queries takes @FILE, a YAML file with the list of queries. "ccd connections set-secret NAME" stores the password or
the token.

The fields of each type:
`)
	for _, c := range builtInConnectors(slog.Default()) {
		var names []string
		for _, f := range c.(connectors.Configurable).Describe().Fields {
			if f.Type != connectors.FieldSecret {
				names = append(names, f.Name)
			}
		}
		fmt.Fprintf(&b, "  %s: %s\n", c.ID(), strings.Join(names, ", "))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// shellArg is a connection name for a command in a hint. It quotes a name that a shell splits or changes, for example 'Prom main'.
func shellArg(name string) string {
	if name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.,:/@+=", r)
	}) {
		return name
	}
	return "'" + strings.ReplaceAll(name, "'", `'\''`) + "'"
}

// connectionFailed gives an error the exit code of a failed test or fetch (section 9).
func connectionFailed(err error) error { return &exitError{code: exitConnection, err: err} }

// usernameFix gives a missing user name the fix of the CLI. The command changes one field, so the user name must come first.
func usernameFix(err error, name string) error {
	var e *apiError
	if errors.As(err, &e) && e.problem.Type == connectors.ProblemInvalid && len(e.problem.Errors) == 1 &&
		e.problem.Errors[0].Location == "body.config.username" {
		e.problem.Fix = fmt.Sprintf("Add the user name, for example \"ccd connections set %s username USER\".", shellArg(name))
	}
	return err
}

// valueError makes a field that is not valid a usage error, because the value of the command is not valid. A connection
// that needs a server on 127.0.0.1 is also a usage error: the command cannot work with this server (section 9).
func valueError(err error) error {
	var e *apiError
	if errors.As(err, &e) && (e.problem.Type == connectors.ProblemInvalid || e.problem.Type == connectors.ProblemLocalFilesOff) {
		return &exitError{code: exitUsage, err: err}
	}
	return err
}

// cliFix changes a fix of a test or a fetch into the command that fixes the problem.
func cliFix(conn api.Connection, fix string) string {
	secret := fix == httpclient.FixAddSecret || fix == httpclient.FixStorePassword || fix == httpclient.FixStoreToken
	switch {
	case secret && conn.Config["auth"] == "none":
		return fmt.Sprintf(`Set the sign-in type first, for example "ccd connections set %s auth bearer". Then run "ccd connections set-secret %s".`, shellArg(conn.Name), shellArg(conn.Name))
	case secret:
		return fmt.Sprintf(`Run "ccd connections set-secret %s", then test again.`, shellArg(conn.Name))
	case fix == kubernetes.FixNoKubeconfig:
		return fmt.Sprintf(`Run "ccd connections set %s kubeconfig PATH" with the path of your kubeconfig file.`, shellArg(conn.Name))
	case fix == kubernetes.FixNoAccess:
		return "Give this user a ClusterRole that permits the verb list on nodes and persistentvolumes."
	}
	return fix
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
		fmt.Fprintln(t, "NAME\tTYPE\tTARGET\tREADY\tLAST FETCH\tNEXT FETCH")
		for _, conn := range list.Connections {
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", conn.Name, conn.Connector, conn.Target, readyText(conn), lastFetchText(conn, zone), nextFetchText(conn, zone))
		}
		return t.Flush()
	})
}

func readyText(conn api.Connection) string {
	switch {
	case !conn.Available && conn.Reason != "":
		// A table cell has no sentence, so the reason has no capital and no full stop.
		return "no, " + strings.ToLower(conn.Reason[:1]) + strings.TrimSuffix(conn.Reason[1:], ".")
	case !conn.Available:
		return "no"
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

// connectorOf returns the connection type of a connection, with its name and its fields.
func connectorOf(cmd *cobra.Command, c *client, conn api.Connection) (api.Connector, error) {
	var list api.ConnectorList
	if err := c.do(cmd.Context(), http.MethodGet, "/connectors", nil, &list); err != nil {
		return api.Connector{}, err
	}
	i := slices.IndexFunc(list.Connectors, func(x api.Connector) bool { return x.ID == conn.Connector })
	if i < 0 {
		return api.Connector{}, fmt.Errorf("This version of ccd does not know the connection type %s", conn.Connector)
	}
	return list.Connectors[i], nil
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
		connector, err := connectorOf(cmd, c, conn)
		if err != nil {
			return err
		}
		zone, err := reportingZone(cmd.Context(), c)
		if err != nil {
			return err
		}
		t := newTable(safeWriter{cmd.OutOrStdout()})
		fmt.Fprintf(t, "Name\t%s\n", conn.Name)
		fmt.Fprintf(t, "ID\t%s\n", conn.ID)
		fmt.Fprintf(t, "Type\t%s\n", connector.Name)
		fmt.Fprintf(t, "Target\t%s\n", conn.Target)
		for _, f := range connector.Fields {
			if f.Type == connectors.FieldSecret {
				continue
			}
			fmt.Fprintf(t, "%s\t%s\n", f.Label, configText(f.Name, conn.Config[f.Name]))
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
			fmt.Fprintln(safeWriter{cmd.OutOrStdout()}, strings.TrimSpace("The last fetch failed: "+conn.LastFetch.Error.Detail+" "+cliFix(conn, conn.LastFetch.Error.Fix)))
		}
		return nil
	})
}

// emptyTexts say what an empty field uses.
var emptyTexts = map[string]string{
	"kubeconfig": "$KUBECONFIG or ~/.kube/config",
	"context":    "the current context",
	"socket":     "/var/run/docker.sock or ~/.docker/run/docker.sock",
}

// configText shows a value of the config: a text, a list separated by commas, or the number of queries.
func configText(field string, v any) string {
	switch x := v.(type) {
	case nil:
		return "-"
	case string:
		if x != "" {
			return x
		}
		if text, ok := emptyTexts[field]; ok {
			return text
		}
		return "-"
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				if len(x) == 1 {
					return "1 query"
				}
				return fmt.Sprintf("%d queries", len(x))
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
	return "set, " + storeText(conn.SecretStore)
}

// storeText names the place of a secret, for example "in the keychain".
func storeText(store api.KeyStore) string {
	switch store {
	case secrets.StoreEnv:
		return "from the environment variable"
	case secrets.StoreKeychain:
		return "in the keychain"
	case secrets.StoreFile:
		return "in secrets.yaml"
	}
	return "in the " + string(store) + " store"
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

// addResult is the result of "ccd connections add" for --json.
type addResult struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Connector string          `json:"connector"`
	Ready     bool            `json:"ready"`
	Checks    []api.TestCheck `json:"checks"`
}

func addConnection(cmd *cobra.Command, connector string, name *string) error {
	return withClient(cmd, func(c *client) error {
		var conn api.Connection
		body := api.ConnectionCreate{Connector: connector, Name: name}
		if err := c.do(cmd.Context(), http.MethodPost, "/connections", body, &conn); err != nil {
			return valueError(err)
		}
		if !flagJSON(cmd) {
			fmt.Fprintf(safeWriter{cmd.OutOrStdout()}, "Added the connection %s.\n", conn.Name)
		}
		result, err := runTest(cmd, c, conn)
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			err = printJSON(cmd, addResult{ID: conn.ID, Name: conn.Name, Connector: conn.Connector, Ready: result.Ready, Checks: result.Checks})
		} else {
			printChecks(cmd, conn, result)
		}
		return errors.Join(err, testFailed(conn, result))
	})
}

func testConnectionCommand(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		conn, err := findConnection(cmd, c, args[0])
		if err != nil {
			return err
		}
		result, err := runTest(cmd, c, conn)
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			err = printJSON(cmd, result)
		} else {
			printChecks(cmd, conn, result)
		}
		return errors.Join(err, testFailed(conn, result))
	})
}

// runTest runs the test of a connection. A connection that needs a server on 127.0.0.1 fails the test (exit code 5).
func runTest(cmd *cobra.Command, c *client, conn api.Connection) (api.ConnectionTest, error) {
	var result api.ConnectionTest
	if err := c.do(cmd.Context(), http.MethodPost, "/connections/"+conn.ID+"/test", nil, &result); err != nil {
		var e *apiError
		if errors.As(err, &e) && e.problem.Type == connectors.ProblemLocalFilesOff {
			return result, connectionFailed(err)
		}
		return result, err
	}
	return result, nil
}

func printChecks(cmd *cobra.Command, conn api.Connection, result api.ConnectionTest) {
	w := safeWriter{cmd.OutOrStdout()}
	for _, check := range result.Checks {
		fmt.Fprintln(w, strings.TrimSpace(fmt.Sprintf("%s: %s %s", checkWord[check.State], check.Text, cliFix(conn, check.Fix))))
	}
}

// testFailed gives a test with a failed check the exit code 5.
func testFailed(conn api.Connection, result api.ConnectionTest) error {
	if result.Ready {
		return nil
	}
	return connectionFailed(fmt.Errorf("The test of %s has a failed check. Correct it, then run \"ccd connections test %s\"", conn.Name, shellArg(conn.Name)))
}

var checkWord = map[connectors.TestState]string{
	connectors.TestPassed:  "Passed",
	connectors.TestWarning: "Warning",
	connectors.TestFailed:  "Failed",
}

// dockerCronHint is the help of a Docker connection with the interval 0 (section 5.9.4).
const dockerCronHint = "Run ccd fetch each hour, for example from cron. A CPU sample needs a fetch at most 2 hours after the previous fetch."

// setConnectionField changes one field. name and interval_hours are common fields. A list field takes values
// separated by commas, and the field queries takes @FILE with a YAML list.
func setConnectionField(cmd *cobra.Command, args []string) error {
	name, field, value := args[0], args[1], args[2]
	return withClient(cmd, func(c *client) error {
		conn, err := findConnection(cmd, c, name)
		if err != nil {
			return err
		}
		body, same, err := connectionChange(cmd, c, conn, field, value)
		if err != nil {
			return err
		}
		w := safeWriter{cmd.OutOrStdout()}
		if same {
			if flagJSON(cmd) {
				return printJSON(cmd, conn)
			}
			fmt.Fprintf(w, "No change. %s of %s already has this value.\n", field, conn.Name)
			return nil
		}
		var out api.Connection
		if err := c.do(cmd.Context(), http.MethodPut, "/connections/"+conn.ID, body, &out); err != nil {
			return valueError(usernameFix(err, conn.Name))
		}
		if flagJSON(cmd) {
			return printJSON(cmd, out)
		}
		fmt.Fprintf(w, "Changed %s of %s.\n", field, out.Name)
		if out.SecretRemoved {
			fmt.Fprintf(w, "The address or the sign-in type changed, so the tool deleted the stored secret. Run \"ccd connections set-secret %s\".\n", shellArg(out.Name))
		}
		if out.Connector == "docker" && out.IntervalHours == 0 {
			fmt.Fprintln(w, dockerCronHint)
		}
		if out.TestResult == nil {
			fmt.Fprintf(w, "Run \"ccd connections test %s\" to test the changed connection.\n", shellArg(out.Name))
		}
		return nil
	})
}

// connectionChange makes the body that sets one field. same is true when the field already has the value.
func connectionChange(cmd *cobra.Command, c *client, conn api.Connection, field, value string) (body api.ConnectionChange, same bool, err error) {
	switch field {
	case "name":
		return api.ConnectionChange{Name: &value}, value == conn.Name, nil
	case "interval_hours":
		n, err := strconv.Atoi(value)
		if err != nil {
			return body, false, fmt.Errorf("interval_hours must be a whole number, for example 24")
		}
		return api.ConnectionChange{IntervalHours: &n}, n == conn.IntervalHours, nil
	}
	f, err := connectorField(cmd, c, conn, field)
	if err != nil {
		return body, false, err
	}
	v, err := fieldValue(f, value)
	if err != nil {
		return body, false, err
	}
	config := make(map[string]any, len(conn.Config)+1)
	for k, x := range conn.Config {
		config[k] = x
	}
	config[field] = v
	return api.ConnectionChange{Config: config}, sameJSON(v, conn.Config[field]), nil
}

// sameJSON reports whether two values have the same JSON form.
func sameJSON(a, b any) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(x) == string(y)
}

// connectorField returns the field of the connection type of a connection.
func connectorField(cmd *cobra.Command, c *client, conn api.Connection, name string) (api.ConnectorField, error) {
	connector, err := connectorOf(cmd, c, conn)
	if err != nil {
		return api.ConnectorField{}, err
	}
	names := []string{"name", "interval_hours"}
	for _, f := range connector.Fields {
		if f.Name == name && f.Type == connectors.FieldSecret {
			return api.ConnectorField{}, fmt.Errorf(`Store the secret with "ccd connections set-secret %s"`, shellArg(conn.Name))
		}
		if f.Name == name {
			return f, nil
		}
		if f.Type != connectors.FieldSecret {
			names = append(names, f.Name)
		}
	}
	return api.ConnectorField{}, fmt.Errorf("%s connection has no field %q. The fields are: %s", withArticle(connector.Name), name, strings.Join(names, ", "))
}

// withArticle puts "A" or "An" before a name, for example "An OpenCost".
func withArticle(name string) string {
	if name != "" && strings.ContainsRune("AEIOU", rune(name[0])) {
		return "An " + name
	}
	return "A " + name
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
		return readQueries(path, queryKeys(f.Default))
	}
	// A currency code has capitals (ISO 4217), so "usd" is USD.
	if f.Name == "currency" {
		return strings.ToUpper(value), nil
	}
	return value, nil
}

// queryKeys are the keys of a query, from the default queries of the field.
func queryKeys(def any) []string {
	list, _ := def.([]any)
	if len(list) == 0 {
		return nil
	}
	q, _ := list[0].(map[string]any)
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

var yamlLine = regexp.MustCompile(`line (\d+)`)

// readQueries reads a YAML list of queries and checks that each query has exactly the keys.
func readQueries(path string, keys []string) ([]any, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("The file %s does not exist. Check the path", path)
	}
	if err != nil {
		return nil, fmt.Errorf("Cannot read the file %s. Check that you can read it", path)
	}
	example := "Each query has the fields " + strings.Join(keys, ", ") + "."
	var list []any
	if err := yaml.Unmarshal(data, &list); err != nil {
		where := ""
		if m := yamlLine.FindStringSubmatch(err.Error()); m != nil {
			where = " Look at line " + m[1] + "."
		}
		return nil, fmt.Errorf("The file %s is not a YAML list of queries.%s %s", path, where, example)
	}
	for i, item := range list {
		q, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("Query %d in %s is not a list of fields. %s", i+1, path, example)
		}
		for k := range q {
			if !slices.Contains(keys, k) {
				return nil, fmt.Errorf("Query %d in %s has the field %q, which is not known. %s", i+1, path, k, example)
			}
		}
		for _, k := range keys {
			if _, ok := q[k]; !ok {
				return nil, fmt.Errorf("Query %d in %s has no field %s. %s", i+1, path, k, example)
			}
		}
	}
	return list, nil
}

func setConnectionSecret(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		conn, err := findConnection(cmd, c, args[0])
		if err != nil {
			return err
		}
		if !conn.HasSecret {
			connector, err := connectorOf(cmd, c, conn)
			if err != nil {
				return err
			}
			return fmt.Errorf("%s connection has no secret", withArticle(connector.Name))
		}
		secret, err := readSecret(cmd, "Paste the password or the token and press Enter: ", "the secret")
		if err != nil {
			return err
		}
		if secret == "" {
			return fmt.Errorf("Standard input has no secret. Give it on standard input, for example: ccd connections set-secret %s < token.txt", shellArg(conn.Name))
		}
		var out api.Connection
		if err := c.do(cmd.Context(), http.MethodPut, "/connections/"+conn.ID+"/secret", api.ConnectionSecret{Secret: secret}, &out); err != nil {
			return valueError(err)
		}
		if out.Config["auth"] == "none" {
			fmt.Fprintf(safeWriter{cmd.ErrOrStderr()}, "Warning: %s uses no sign-in, so the tool does not send this secret. Set auth to basic or bearer, for example \"ccd connections set %s auth bearer\".\n", out.Name, shellArg(out.Name))
		}
		return report(cmd, out, "Stored the secret of %s %s. Run \"ccd connections test %s\" to test it.\n", out.Name, storeText(out.SecretStore), shellArg(out.Name))
	})
}

// deleteResult is the result of "ccd connections delete" for --json.
type deleteResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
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
		return report(cmd, deleteResult{ID: conn.ID, Name: conn.Name, Deleted: true}, "Deleted the connection %s and its secret. Its imports stay.\n", conn.Name)
	})
}

// fetchResult is the result of the fetch of one connection, for --json.
type fetchResult struct {
	Connection string `json:"connection"`
	// Skipped says why the command did not fetch from a ready connection, for example "Needs a server on 127.0.0.1."
	Skipped string        `json:"skipped,omitempty"`
	Fetch   *api.FetchRun `json:"fetch,omitempty"`
	Error   *api.JobError `json:"error,omitempty"`
}

// fetchOutput is the result of "ccd fetch" for --json. It is an object with a list, the same as "ccd connections list".
type fetchOutput struct {
	Fetches []fetchResult `json:"fetches"`
}

// fetchConnections fetches from the named connections, or from each ready connection. A failed fetch prints its
// error and fix, and the command continues with the next connection. Then it exits with the code 5.
// Ctrl+C or SIGTERM cancels the fetch that runs, so that the fetch deletes its temporary files.
func fetchConnections(cmd *cobra.Command, args []string) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, a second Ctrl+C stops the command at once. The next start removes the files.
	context.AfterFunc(ctx, stop)
	cmd.SetContext(ctx)
	err := withClient(cmd, func(c *client) error { return fetchAll(cmd, c, args) })
	var exit *exitError
	if err != nil && ctx.Err() != nil && !errors.As(err, &exit) {
		return connectionFailed(errors.New("Stopped the command"))
	}
	return err
}

func fetchAll(cmd *cobra.Command, c *client, args []string) error {
	var list api.ConnectionList
	if err := c.do(cmd.Context(), http.MethodGet, "/connections", nil, &list); err != nil {
		return err
	}
	targets, skipped, err := fetchTargets(list.Connections, args)
	if err != nil {
		return err
	}
	out := safeWriter{cmd.OutOrStdout()}
	results := make([]fetchResult, 0, len(targets)+len(skipped))
	for _, conn := range skipped {
		results = append(results, fetchResult{Connection: conn.Name, Skipped: conn.Reason})
		if !flagJSON(cmd) {
			fmt.Fprintf(out, "%s: skipped. %s\n", conn.Name, conn.Reason)
		}
	}
	if len(targets) == 0 {
		text := `No connection is ready. Run "ccd connections test NAME" to see what to fix.`
		switch {
		case len(list.Connections) == 0:
			text = `No connections yet. Add one, for example "ccd connections add prometheus".`
		case len(skipped) > 0:
			text = "No connection can fetch on this server."
		}
		return report(cmd, fetchOutput{Fetches: results}, "%s\n", text)
	}
	zone, err := reportingZone(cmd.Context(), c)
	if err != nil {
		return err
	}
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
			printFetch(cmd, conn, r, zone)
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
		if err := printJSON(cmd, fetchOutput{Fetches: results}); err != nil {
			return err
		}
	}
	if failed > 0 {
		return connectionFailed(fmt.Errorf("%d of %d fetches failed", failed, len(targets)))
	}
	return nil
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

// fetchTargets returns the named connections, each one time, or with no name each ready connection. skipped are the
// ready connections that this server cannot use, for example a Docker connection on a server that does not bind to 127.0.0.1.
func fetchTargets(all []api.Connection, names []string) (targets, skipped []api.Connection, err error) {
	if len(names) == 0 {
		for _, conn := range all {
			switch {
			case conn.Ready && conn.Available:
				targets = append(targets, conn)
			case conn.Ready:
				skipped = append(skipped, conn)
			}
		}
		return targets, skipped, nil
	}
	for _, name := range names {
		i := slices.IndexFunc(all, func(conn api.Connection) bool { return strings.EqualFold(conn.Name, name) || conn.ID == name })
		if i < 0 {
			return nil, nil, fmt.Errorf(`No connection has the name %q. Run "ccd connections" to see the names`, name)
		}
		if !slices.ContainsFunc(targets, func(conn api.Connection) bool { return conn.ID == all[i].ID }) {
			targets = append(targets, all[i])
		}
	}
	return targets, nil, nil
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
	if cmd.Context().Err() != nil {
		return r, cancelFetch(c, conn, accepted.Job.ID)
	}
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

// cancelFetch cancels the fetch job after Ctrl+C or SIGTERM. Without a server, the end of the command also stops the
// job queue, and the fetch deletes its files.
func cancelFetch(c *client, conn api.Connection, jobID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := c.do(ctx, http.MethodPost, "/jobs/"+jobID+"/cancel", nil, nil)
	var e *apiError
	switch {
	case errors.As(err, &e) && e.problem.Status == http.StatusConflict:
		return connectionFailed(fmt.Errorf("Stopped the command. The fetch of %s ended before the stop", conn.Name))
	case err != nil && c.host != directHost:
		return connectionFailed(fmt.Errorf(`The fetch of %s continues on the server. Run "ccd jobs cancel %s" to stop it`, conn.Name, jobID))
	}
	return connectionFailed(fmt.Errorf("Cancelled the fetch of %s. The fetch writes no data", conn.Name))
}

// printFetch prints the summary of a fetch, for example
// "Prometheus: 86,400 samples from Nov 6, 10:00 to Nov 7, 09:50.", then its notes and the problem lines of its
// imports. A failed fetch prints its error and fix.
func printFetch(cmd *cobra.Command, conn api.Connection, r fetchResult, zone *time.Location) {
	out := safeWriter{cmd.OutOrStdout()}
	if r.Error != nil {
		out = safeWriter{cmd.ErrOrStderr()}
		fmt.Fprintln(out, strings.TrimSpace(fmt.Sprintf("%s: %s %s", r.Connection, r.Error.Detail, cliFix(conn, r.Error.Fix))))
	}
	if r.Fetch == nil {
		if r.Error == nil {
			fmt.Fprintf(out, "%s: done.\n", r.Connection)
		}
		return
	}
	f := r.Fetch
	if r.Error == nil {
		counts := rowCounts(f.Rows)
		if counts == "" {
			fmt.Fprintf(out, "%s: %s\n", r.Connection, connectors.NoNewData)
		} else {
			line := r.Connection + ": " + counts
			if f.PeriodFrom != nil && f.PeriodTo != nil {
				line += periodText(*f.PeriodFrom, *f.PeriodTo, zone)
			}
			fmt.Fprintln(out, line+".")
		}
	}
	for _, n := range f.Notes {
		if n != connectors.NoNewData {
			fmt.Fprintln(out, "  "+n)
		}
	}
	for _, imp := range f.Imports {
		for _, p := range imp.Problems {
			fmt.Fprintln(out, "  "+p)
		}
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

// periodText shows the period of a fetch. A period of whole UTC days shows its days, for example " from Sep 9 to
// Nov 7", because the data has days. Another period shows its start and its end in the reporting time zone.
func periodText(from, to time.Time, zone *time.Location) string {
	from, to = from.UTC(), to.UTC()
	if from.Equal(from.Truncate(24*time.Hour)) && to.Equal(to.Truncate(24*time.Hour)) && to.After(from) {
		last := to.AddDate(0, 0, -1)
		if last.Equal(from) {
			return " on " + from.Format("Jan 2")
		}
		return " from " + from.Format("Jan 2") + " to " + last.Format("Jan 2")
	}
	return " from " + shortTime(from, zone) + " to " + shortTime(to, zone)
}

// shortTime shows an instant without the year, for example "Nov 6, 10:00".
func shortTime(t time.Time, zone *time.Location) string {
	return t.In(zone).Format("Jan 2, 15:04")
}
