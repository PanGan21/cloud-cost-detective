package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// noPlugins is the text of a plugin folder with no plugin (section 9).
const noPlugins = "No plugins yet. Put a plugin folder in ~/.cloud-cost-detective/plugins, or run ccd plugins install PATH."

// typeWords are the words of the plugin types in the CLI and the UI (section 9).
var typeWords = map[api.PluginType]string{
	api.PluginMapping:  "Mapping profile",
	api.PluginYAMLRule: "YAML rule",
	api.PluginWASMRule: "WASM rule",
	api.PluginProgram:  "Connection program",
}

// stateWords are the words of the plugin states in the CLI and the UI (section 9).
var stateWords = map[api.PluginState]string{
	api.PluginOn:      "On",
	api.PluginOff:     "Off",
	api.PluginChanged: "Off: the files changed",
	api.PluginInvalid: "Not valid",
}

// fingerprintLength is the number of characters of the hash that the enable shows.
const fingerprintLength = 12

// pluginScreenFixes are the fixes of the plugin texts that name the Plugins screen of the UI, with the commands of
// the CLI. %s is the plugin name.
var pluginScreenFixes = map[string]string{
	"Enable it in Settings > Plugins.":                  "Run ccd plugins enable %s.",
	"Enable it again in Settings > Plugins.":            "Run ccd plugins enable %s.",
	"Enable the plugin again in Settings > Plugins.":    "Run ccd plugins enable %s.",
	"Install it, then enable it in Settings > Plugins.": "Run ccd plugins install PATH, then ccd plugins enable %s.",
}

// pluginFix changes a fix at the end of text that names the Plugins screen into the command for the plugin name
// (section 9).
func pluginFix(text, name string) string {
	if name == "" {
		return text
	}
	for screen, command := range pluginScreenFixes {
		if rest, ok := strings.CutSuffix(text, screen); ok {
			return rest + fmt.Sprintf(command, name)
		}
	}
	return text
}

// pluginHost returns the host of the plugin folder in ~/.cloud-cost-detective. All workspaces share it.
func pluginHost() (*plugins.Host, error) {
	root, err := storage.DefaultRoot()
	if err != nil {
		return nil, err
	}
	return plugins.New(root, pluginChecks()), nil
}

func newPluginsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugins",
		Short: "Show, install, enable, disable, or remove plugins",
		Long: "Show and change the plugins in ~/.cloud-cost-detective/plugins.\n" +
			"A rule or a program is off in each workspace until you enable it.\n" +
			"Errors exit with code 2 for an unknown plugin or a conflict, for example changed files or a plugin with the same name.\n" +
			"Errors exit with code 1 for the other problems.",
		Args: cobra.NoArgs,
		RunE: listPlugins,
	}
	var replace, yes bool
	install := &cobra.Command{
		Use:   "install PATH",
		Short: "Copy a plugin folder or a plugin.yaml file into the plugin folder",
		Long:  "Copy a plugin into the plugin folder. PATH is a plugin folder, or the plugin.yaml file of a mapping profile or a YAML rule. The command needs no server and runs no plugin code.",
		Args:  exactArgs(1, `Give the path of a plugin folder or of a plugin.yaml file, for example "ccd plugins install ./nat_gateway_cost".`),
		RunE: func(cmd *cobra.Command, args []string) error {
			return installPlugin(cmd, args[0], replace)
		},
	}
	install.Flags().BoolVar(&replace, "replace", false, "replace an installed plugin with the same name")
	enable := &cobra.Command{
		Use:   "enable NAME",
		Short: "Trust a plugin in this workspace and let it run",
		Long:  "Show the details of the plugin and ask \"Enable? [y/N]\". With no terminal, the command needs --yes.",
		Args:  pluginNameArg("enable"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return enablePlugin(cmd, args[0], yes)
		},
	}
	enable.Flags().BoolVar(&yes, "yes", false, "enable the plugin with no question")
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the plugins and their states",
		Args:  cobra.NoArgs,
		RunE:  listPlugins,
	}, &cobra.Command{
		Use:   "show NAME",
		Short: "Show one plugin with its problems",
		Args:  pluginNameArg("show"),
		RunE:  showPlugin,
	}, install, enable, &cobra.Command{
		Use:   "disable NAME",
		Short: "Stop a plugin in this workspace",
		Args:  pluginNameArg("disable"),
		RunE:  disablePlugin,
	}, &cobra.Command{
		Use:   "remove NAME",
		Short: "Delete the plugin folder",
		Long: "Delete the plugin folder and the trust of the plugin in this workspace. The findings of a rule stay in the list.\n" +
			"For a program, the command also deletes its connections in this workspace. Their imports stay.",
		Args: pluginNameArg("remove"),
		RunE: removePlugin,
	})
	return cmd
}

// pluginNamePattern is the pattern of a plugin name (section 5.11.1).
var pluginNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// pluginNameArg accepts one plugin name. A name that cannot be a plugin name is a usage error, so it never becomes a
// part of an API path.
func pluginNameArg(command string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) != 1 {
			return fmt.Errorf("Name a plugin, for example \"ccd plugins %s nat_gateway_cost\". Run \"ccd plugins list\" to see the names.", command)
		}
		if !pluginNamePattern.MatchString(args[0]) {
			return errors.New(`A plugin name has 1 to 48 lowercase letters, digits, or "_", and starts with a letter. Run "ccd plugins list" to see the names.`)
		}
		return nil
	}
}

// pluginExit gives an API error of a plugin command its exit code (section 9). 404 and 409 give 2. 422 and 403 give 1.
func pluginExit(err error) error {
	var e *apiError
	if !errors.As(err, &e) {
		return err
	}
	switch e.problem.Status {
	case http.StatusNotFound:
		e.problem.Fix = `Run "ccd plugins list" to see the names.`
		return dataError(e)
	case http.StatusConflict:
		return dataError(e)
	}
	return &exitError{code: exitUsage, err: e}
}

func getPlugin(cmd *cobra.Command, c *client, name string) (api.PluginDetail, error) {
	var p api.PluginDetail
	err := c.do(cmd.Context(), http.MethodGet, "/plugins/"+name, nil, &p)
	return p, pluginExit(err)
}

func listPlugins(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		var list api.PluginList
		if err := c.do(cmd.Context(), http.MethodGet, "/plugins", nil, &list); err != nil {
			return pluginExit(err)
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		out := safeWriter{cmd.OutOrStdout()}
		if len(list.Plugins) == 0 {
			fmt.Fprintln(out, noPlugins)
		} else if err := printPluginTable(out, list.Plugins); err != nil {
			return err
		}
		for _, p := range list.Problems {
			fmt.Fprintf(out, "%s %s\n", p.Text, p.Fix)
		}
		return nil
	})
}

// printPluginTable prints the table, and the reason of a plugin on the line under its row. The reason is not a
// cell, so a long reason does not make the NAME column wide.
func printPluginTable(w io.Writer, list []api.Plugin) error {
	var b bytes.Buffer
	t := newTable(&b)
	fmt.Fprintln(t, "NAME\tTYPE\tVERSION\tSTATE")
	for _, p := range list {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", p.Name, typeWords[p.Type], p.Version, stateWords[p.State])
	}
	if err := t.Flush(); err != nil {
		return err
	}
	rows := strings.SplitAfter(b.String(), "\n")
	if _, err := io.WriteString(w, rows[0]); err != nil {
		return err
	}
	for i, p := range list {
		line := rows[i+1]
		if p.Reason != "" {
			line += "  " + p.Reason + "\n"
		}
		if _, err := io.WriteString(w, line); err != nil {
			return err
		}
	}
	return nil
}

func fingerprint(hash string) string {
	if len(hash) > fingerprintLength {
		return hash[:fingerprintLength]
	}
	return hash
}

func showPlugin(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		p, err := getPlugin(cmd, c, args[0])
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, p)
		}
		out := safeWriter{cmd.OutOrStdout()}
		fmt.Fprintf(out, "Name: %s\n", p.Name)
		if words, ok := typeWords[p.Type]; ok {
			fmt.Fprintf(out, "Type: %s\n", words)
		}
		if p.Version != "" {
			fmt.Fprintf(out, "Version: %s\n", p.Version)
		}
		fmt.Fprintf(out, "State: %s\n", stateWords[p.State])
		if p.Description != "" {
			fmt.Fprintf(out, "Description: %s\n", p.Description)
		}
		if p.SHA256 != "" {
			fmt.Fprintf(out, "Fingerprint: %s\n", fingerprint(p.SHA256))
		}
		if p.EnabledAt != nil {
			zone, err := reportingZone(cmd.Context(), c)
			if err != nil {
				return err
			}
			label := "Enabled"
			if p.State != api.PluginOn {
				label = "Last enabled"
			}
			fmt.Fprintf(out, "%s: %s\n", label, localTime(*p.EnabledAt, zone))
		}
		if p.Reason != "" && p.State == api.PluginChanged {
			fmt.Fprintf(out, "Reason: %s\n", pluginFix(p.Reason, p.Name))
		}
		printPluginIDs(out, p.Plugin)
		for _, param := range p.Params {
			fmt.Fprintf(out, "Limit: %s: %s (default %s)\n", param.Label, paramText(param.Value, param.Unit), paramText(param.Default, param.Unit))
		}
		if p.TrustText != "" {
			fmt.Fprintln(out, p.TrustText)
		}
		if len(p.Problems) > 0 {
			fmt.Fprintln(out, "Problems:")
			printProblems(out, p.Problems)
		}
		if p.Query != "" {
			fmt.Fprintf(out, "Query:\n%s\n", indent(strings.TrimRight(p.Query, "\n")))
		}
		return nil
	})
}

// printPluginIDs prints the rule, the connection type, or the profile of a plugin, and what a program reads.
func printPluginIDs(w io.Writer, p api.Plugin) {
	switch {
	case p.RuleID != "":
		fmt.Fprintf(w, "Rule: %s\n", p.RuleID)
	case p.ConnectorID != "":
		fmt.Fprintf(w, "Connection type: %s\n", p.ConnectorID)
		fmt.Fprintf(w, "Produces: %s\n", strings.Join(kindNames(p.Produces), ", "))
	case p.ProfileID != "":
		fmt.Fprintf(w, "Mapping profile: %s (%s)\n", p.ProfileName, p.ProfileID)
	}
	printPermissions(w, p)
}

func kindNames(kinds []domain.ImportKind) []string {
	out := make([]string, len(kinds))
	for i, k := range kinds {
		out[i] = string(k)
	}
	return out
}

func printPermissions(w io.Writer, p api.Plugin) {
	if len(p.Permissions) == 0 {
		return
	}
	fmt.Fprintln(w, "The program says it reads:")
	for _, line := range p.Permissions {
		fmt.Fprintf(w, "  - %s\n", line)
	}
}

func printProblems(w io.Writer, problems []api.PluginProblem) {
	for _, p := range problems {
		fmt.Fprintf(w, "  %s %s\n", p.Text, p.Fix)
	}
}

// paramUnitWords are the words of the units of a rule limit.
var paramUnitWords = map[domain.ParamUnit]string{
	domain.ParamPercent:       " %",
	domain.ParamTimes:         " times",
	domain.ParamCurrencyUnits: " in the currency of the data",
	domain.ParamDays:          " days",
	domain.ParamWeeks:         " weeks",
}

// paramText is a value of a rule limit with its unit, for example "20 %".
func paramText(v domain.Decimal, unit domain.ParamUnit) string {
	return v.String() + paramUnitWords[unit]
}

func indent(text string) string {
	return "  " + strings.ReplaceAll(text, "\n", "\n  ")
}

// installPlugin copies a plugin into the plugin folder with no server (section 5.11.1).
func installPlugin(cmd *cobra.Command, path string, replace bool) error {
	host, err := pluginHost()
	if err != nil {
		return err
	}
	var before plugins.Folder
	if replace {
		if before, err = host.Scan(); err != nil {
			return err
		}
	}
	p, err := host.Install(path, replace)
	var problems *plugins.ProblemsError
	switch {
	case errors.As(err, &problems):
		return installProblems(problems.Problems)
	case err != nil:
		return installError(err)
	}
	st := plugins.Status{Plugin: p, State: plugins.StateOff}
	if p.Manifest.Type == plugins.TypeMapping {
		st.State = plugins.StateOn
	}
	if flagJSON(cmd) {
		return printJSON(cmd, api.PluginOf(st))
	}
	out := safeWriter{cmd.OutOrStdout()}
	fmt.Fprintf(out, "Installed %s %s (%s).", p.Name, p.Manifest.Version, typeWords[api.PluginType(p.Manifest.Type)])
	if p.Manifest.Type == plugins.TypeMapping {
		fmt.Fprintf(out, " Imports can use the profile %s now.\n", p.Profile.Name)
		return nil
	}
	if sameFiles(before, p) {
		fmt.Fprintln(out, " The files did not change, so the plugin keeps its state in each workspace.")
		return nil
	}
	fmt.Fprintf(out, " Enable it with: ccd plugins enable %s\n", p.Name)
	return nil
}

// sameFiles reports whether the folder had the plugin with the same hash before the install.
func sameFiles(before plugins.Folder, p plugins.Plugin) bool {
	for _, old := range before.Plugins {
		if old.Name == p.Name && old.Hash != "" && old.Hash == p.Hash {
			return true
		}
	}
	return false
}

// installProblems gives the error with each problem of the plugin and its fix. The exit code is 1.
func installProblems(problems []plugins.Problem) error {
	var b strings.Builder
	b.WriteString("Cannot install the plugin:")
	for _, p := range problems {
		fmt.Fprintf(safeWriter{&b}, "\n  %s %s", p.Text, p.Fix)
	}
	return &exitError{code: exitUsage, err: errors.New(b.String())}
}

// installError gives an error of the install its text and fix. A plugin with the same name is a conflict, exit code 2.
func installError(err error) error {
	e, ok := domain.AsError(err)
	if !ok {
		return err
	}
	text := errors.New(e.Detail + " " + e.Fix)
	if e.Kind == domain.KindConflict {
		return dataError(text)
	}
	return &exitError{code: exitUsage, err: text}
}

func enablePlugin(cmd *cobra.Command, name string, yes bool) error {
	return withClient(cmd, func(c *client) error {
		p, err := getPlugin(cmd, c, name)
		if err != nil {
			return err
		}
		if p.State == api.PluginOn && p.Type != api.PluginMapping {
			if flagJSON(cmd) {
				return printJSON(cmd, api.PluginUpdate{Plugin: p})
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s is already on.\n", name)
			return err
		}
		// A mapping or an invalid plugin cannot be on, so the API gives its error with no question.
		if p.State != api.PluginInvalid && p.Type != api.PluginMapping {
			ok, err := confirmEnable(cmd, p, yes)
			if err != nil || !ok {
				return err
			}
		}
		var res api.PluginUpdate
		if err := c.do(cmd.Context(), http.MethodPut, "/plugins/"+name, api.PluginChange{Enabled: true, SHA256: p.SHA256}, &res); err != nil {
			return pluginExit(err)
		}
		started, err := waitPluginJob(cmd, c, res.Job)
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, res)
		}
		if p.Type == api.PluginProgram {
			return printProgramEnabled(cmd, c, name, p.ConnectorID)
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Enabled %s.%s\n", name, started)
		return err
	})
}

// printProgramEnabled says to add a connection only when the program has none (section 13.5.10).
func printProgramEnabled(cmd *cobra.Command, c *client, name, connector string) error {
	var list api.ConnectionList
	if err := c.do(cmd.Context(), http.MethodGet, "/connections", nil, &list); err != nil {
		return err
	}
	for _, conn := range list.Connections {
		if conn.Connector == connector {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Enabled %s.\n", name)
			return err
		}
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Enabled %s. Add a connection with: ccd connections add %s\n", name, connector)
	return err
}

// confirmEnable prints the details of the enable dialog (sections 10.6 and 13.5.10) and asks "Enable? [y/N]".
// It is false when the user does not say yes. With no terminal and no --yes, it fails with exit code 1.
func confirmEnable(cmd *cobra.Command, p api.PluginDetail, yes bool) (bool, error) {
	if !yes && !isTerminal(cmd.InOrStdin()) {
		return false, errors.New("Enabling a plugin needs your answer. Run it in a terminal or add --yes")
	}
	w := cmd.OutOrStdout()
	if flagJSON(cmd) {
		w = cmd.ErrOrStderr()
	}
	out := safeWriter{w}
	// The dialog of a program shows the full hash (section 10.6, item 3).
	hash := fingerprint(p.SHA256)
	if p.Type == api.PluginProgram {
		hash = p.SHA256
	}
	fmt.Fprintf(out, "Enable %s?\nType: %s\nVersion: %s\nFingerprint: %s\n", p.Name, typeWords[p.Type], p.Version, hash)
	printPermissions(out, p.Plugin)
	fmt.Fprintln(out, p.TrustText)
	if yes {
		return true, nil
	}
	fmt.Fprint(out, "Enable? [y/N] ")
	answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		fmt.Fprintln(out, "The plugin stays off.")
		return false, nil
	}
	return true, nil
}

// waitPluginJob waits for the analysis run that a change of a rule plugin started. It returns the sentence of the result.
func waitPluginJob(cmd *cobra.Command, c *client, job *api.Job) (string, error) {
	if job == nil {
		return "", nil
	}
	if _, err := c.wait(cmd, *job); err != nil {
		return "", err
	}
	return " An analysis run starts now.", nil
}

func disablePlugin(cmd *cobra.Command, args []string) error {
	name := args[0]
	return withClient(cmd, func(c *client) error {
		var res api.PluginUpdate
		if err := c.do(cmd.Context(), http.MethodPut, "/plugins/"+name, api.PluginChange{Enabled: false}, &res); err != nil {
			return pluginExit(err)
		}
		if _, err := waitPluginJob(cmd, c, res.Job); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, res)
		}
		text := "Disabled %s. Its findings stay in the list.\n"
		if res.Plugin.Type == api.PluginProgram {
			text = "Disabled %s. Its connections do not fetch until you enable it again.\n"
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), text, name)
		return err
	})
}

func removePlugin(cmd *cobra.Command, args []string) error {
	name := args[0]
	return withClient(cmd, func(c *client) error {
		p, err := getPlugin(cmd, c, name)
		if err != nil {
			return err
		}
		var res api.PluginRemoval
		if err := c.do(cmd.Context(), http.MethodDelete, "/plugins/"+name, nil, &res); err != nil {
			return pluginExit(err)
		}
		if _, err := waitPluginJob(cmd, c, res.Job); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, res)
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), removedText(p.Plugin, res.DeletedConnections))
		return err
	})
}

// removedText is the result of a removal (section 9).
func removedText(p api.Plugin, deleted int) string {
	text := "Removed " + p.Name + "."
	switch {
	case p.Type == api.PluginYAMLRule || p.Type == api.PluginWASMRule:
		text += " Its findings stay in the list."
	case deleted == 1:
		text += " Deleted 1 connection. Its imports stay."
	case deleted > 1:
		text += fmt.Sprintf(" Deleted %d connections. Their imports stay.", deleted)
	}
	return text
}
