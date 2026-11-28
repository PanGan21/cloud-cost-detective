package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
)

func newSettingsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Show or change the workspace settings",
		Args:  cobra.NoArgs,
		RunE:  getSettings,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "get [KEY]",
		Short: "Show all settings, or the value of one setting",
		Args:  cobra.MaximumNArgs(1),
		RunE:  getSettings,
	}, &cobra.Command{
		Use:   "set KEY VALUE",
		Short: "Change one setting",
		// The command parses its flags itself, so that a negative value such as -1 is a value, not a flag.
		DisableFlagParsing: true,
		RunE:               setSetting,
	}, &cobra.Command{
		Use:   "export FILE",
		Short: "Write the settings to a YAML file",
		Args:  cobra.ExactArgs(1),
		RunE:  exportSettings,
	}, &cobra.Command{
		Use:   "import FILE",
		Short: "Change the settings that a YAML file has",
		Args:  cobra.ExactArgs(1),
		RunE:  importSettings,
	})
	return cmd
}

// settingValues returns the settings by their API keys. All number settings
// are whole numbers, so numbers become int64 values.
func settingValues(s api.Settings) (map[string]any, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("read the settings: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("read the settings: %w", err)
	}
	for k, v := range out {
		if n, ok := v.(json.Number); ok {
			if out[k], err = n.Int64(); err != nil {
				return nil, fmt.Errorf("read the setting %s: %w", k, err)
			}
		}
	}
	return out, nil
}

// withValues returns the settings with the changed values. It fails on a
// key that is not a setting or a value of the wrong type.
func withValues(s api.Settings, changed map[string]any) (api.Settings, error) {
	values, err := settingValues(s)
	if err != nil {
		return api.Settings{}, err
	}
	for k, v := range changed {
		if _, ok := values[k]; !ok {
			return api.Settings{}, unknownSetting(k, values)
		}
		values[k] = v
	}
	data, err := json.Marshal(values)
	if err != nil {
		return api.Settings{}, fmt.Errorf("write the settings: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var out api.Settings
	if err := dec.Decode(&out); err != nil {
		return api.Settings{}, fmt.Errorf("A setting has a value of the wrong type: %w", err)
	}
	return out, nil
}

func unknownSetting(key string, values map[string]any) error {
	return fmt.Errorf("%q is not a setting: use one of %s", key, strings.Join(slices.Sorted(maps.Keys(values)), ", "))
}

func fetchSettings(cmd *cobra.Command, c *client) (api.Settings, error) {
	var s api.Settings
	err := c.do(cmd.Context(), http.MethodGet, "/settings", nil, &s)
	return s, err
}

// putSettings saves the settings and waits for the analysis run that a new settle or lookback window starts.
func putSettings(cmd *cobra.Command, c *client, s api.Settings) (api.Settings, error) {
	var out api.SettingsUpdate
	if err := c.do(cmd.Context(), http.MethodPut, "/settings", s, &out); err != nil {
		return api.Settings{}, err
	}
	if out.Job != nil {
		if _, err := c.wait(cmd, *out.Job); err != nil {
			return api.Settings{}, err
		}
	}
	return out.Settings, nil
}

func getSettings(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		s, err := fetchSettings(cmd, c)
		if err != nil {
			return err
		}
		values, err := settingValues(s)
		if err != nil {
			return err
		}
		if len(args) == 0 {
			if flagJSON(cmd) {
				return printJSON(cmd, s)
			}
			return printSettings(cmd.OutOrStdout(), values)
		}
		v, ok := values[args[0]]
		if !ok {
			return unknownSetting(args[0], values)
		}
		if flagJSON(cmd) {
			return printJSON(cmd, v)
		}
		fmt.Fprintln(cmd.OutOrStdout(), v)
		return nil
	})
}

func printSettings(w io.Writer, values map[string]any) error {
	t := newTable(w)
	fmt.Fprintln(t, "KEY\tVALUE")
	for _, k := range slices.Sorted(maps.Keys(values)) {
		fmt.Fprintf(t, "%s\t%v\n", k, values[k])
	}
	return t.Flush()
}

func setSetting(cmd *cobra.Command, raw []string) error {
	args, err := setArgs(cmd, raw, 2, `Name a setting and a value, for example "ccd settings set theme dark".`)
	if err != nil || args == nil {
		return err
	}
	key, text := args[0], args[1]
	return withClient(cmd, func(c *client) error {
		s, err := fetchSettings(cmd, c)
		if err != nil {
			return err
		}
		values, err := settingValues(s)
		if err != nil {
			return err
		}
		current, ok := values[key]
		if !ok {
			return unknownSetting(key, values)
		}
		var v any = text
		if _, number := current.(int64); number {
			n, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return fmt.Errorf("%s needs a whole number, not %q", key, text)
			}
			v = n
		}
		changed, err := withValues(s, map[string]any{key: v})
		if err != nil {
			return err
		}
		saved, err := putSettings(cmd, c, changed)
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, saved)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Changed %s to %s.\n", key, text)
		return nil
	})
}

func exportSettings(cmd *cobra.Command, args []string) error {
	return withClient(cmd, func(c *client) error {
		s, err := fetchSettings(cmd, c)
		if err != nil {
			return err
		}
		values, err := settingValues(s)
		if err != nil {
			return err
		}
		data, err := yaml.Marshal(values)
		if err != nil {
			return fmt.Errorf("write the settings: %w", err)
		}
		if err := os.WriteFile(args[0], data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", args[0], err)
		}
		if flagJSON(cmd) {
			return printJSON(cmd, s)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Wrote the settings to %s.\n", args[0])
		return nil
	})
}

func importSettings(cmd *cobra.Command, args []string) error {
	data, err := os.ReadFile(args[0])
	if err != nil {
		return dataError(fmt.Errorf("read %s: %w", args[0], err))
	}
	var changed map[string]any
	if err := yaml.Unmarshal(data, &changed); err != nil {
		return dataError(fmt.Errorf("read %s: %w", args[0], err))
	}
	if len(changed) == 0 {
		return dataError(errors.New(args[0] + " has no settings: export the settings to see the form"))
	}
	return withClient(cmd, func(c *client) error {
		s, err := fetchSettings(cmd, c)
		if err != nil {
			return err
		}
		s, err = withValues(s, changed)
		if err != nil {
			return dataError(fmt.Errorf("%s: %w", args[0], err))
		}
		saved, err := putSettings(cmd, c, s)
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, saved)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Changed %d settings from %s.\n", len(changed), args[0])
		return nil
	})
}
