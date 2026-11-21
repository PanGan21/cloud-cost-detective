// Command static_inventory is an example connector program (section 5.11.8). It reads a JSON file with a list of
// resources and writes an inventory file in the generic format (section 5.1.9).
//
// The JSON file is a list of objects, for example:
//
//	[{"id": "vol-1", "type": "volume", "state": "available", "attached_to": "", "size_gb": 100}]
package main

import (
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/sdk/connector"
)

type config struct {
	Path string `json:"path"`
}

type resource struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"`
	State        string   `json:"state"`
	AttachedTo   string   `json:"attached_to"`
	SizeGB       *float64 `json:"size_gb"`
	InstanceType string   `json:"instance_type"`
}

type staticInventory struct{}

func (staticInventory) Info(context.Context) (connector.Info, error) {
	return connector.Info{
		Name:        "Static inventory",
		Description: "Resources from a JSON file on this computer",
		Fields: []connector.Field{{
			Name: "path", Label: "File", Type: "path", Default: "", Required: false,
			Help: "The JSON file with the list of resources.",
		}},
		TargetField:          "path",
		DefaultIntervalHours: 24,
	}, nil
}

func (staticInventory) Test(_ context.Context, req connector.TestRequest) (connector.TestResult, error) {
	list, err := read(req.Config)
	if err != nil {
		return connector.TestResult{Lines: []connector.TestLine{{
			State: "failed", Text: err.Error(), Fix: "Check the path and the content of the file.", Field: "path",
		}}}, nil
	}
	return connector.TestResult{Lines: []connector.TestLine{{
		State: "passed", Text: fmt.Sprintf("The file has %d resources.", len(list)),
	}}}, nil
}

func (staticInventory) Fetch(_ context.Context, req connector.FetchRequest) (connector.FetchResult, error) {
	list, err := read(req.Config)
	if err != nil {
		return connector.FetchResult{}, err
	}
	if len(list) == 0 {
		return connector.FetchResult{}, nil
	}
	const name = "inventory.csv.gz"
	if err := write(filepath.Join(req.Dir, name), list, req.To); err != nil {
		return connector.FetchResult{}, err
	}
	return connector.FetchResult{Files: []connector.SourceFile{{Kind: "inventory", Path: name, Rows: int64(len(list))}}}, nil
}

// read reads the resources of the file in the config.
func read(raw json.RawMessage) ([]resource, error) {
	var c config
	if err := json.Unmarshal(raw, &c); err != nil || c.Path == "" {
		return nil, errors.New("The settings have no file.")
	}
	b, err := os.ReadFile(c.Path)
	if err != nil {
		return nil, errors.New("The file cannot be read.")
	}
	var list []resource
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, errors.New("The file is not a JSON list of resources.")
	}
	for i, r := range list {
		if r.ID == "" || r.Type == "" {
			return nil, fmt.Errorf("The resource %d has no id or no type.", i+1)
		}
	}
	return list, nil
}

// write writes the resources as a gzip CSV file in the generic inventory format.
func write(path string, list []resource, observed time.Time) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	defer func() { err = errors.Join(err, gz.Close(), f.Close()) }()
	w := csv.NewWriter(gz)
	rows := [][]string{{"ResourceId", "ResourceType", "ObservedAt", "State", "AttachedTo", "Size", "SizeUnit", "InstanceType"}}
	at := observed.UTC().Format(time.RFC3339)
	for _, r := range list {
		size, unit := "", ""
		if r.SizeGB != nil {
			size, unit = strconv.FormatFloat(*r.SizeGB, 'f', -1, 64), "GB"
		}
		rows = append(rows, []string{r.ID, r.Type, at, r.State, r.AttachedTo, size, unit, r.InstanceType})
	}
	if err := w.WriteAll(rows); err != nil {
		return err
	}
	return w.Error()
}

func main() { connector.Serve(staticInventory{}) }
