package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenAPICommandPrintsTheDocument(t *testing.T) {
	var out bytes.Buffer
	cmd := newRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"openapi"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI string         `json:"openapi"`
		Paths   map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" || len(doc.Paths) == 0 {
		t.Fatalf("got version %q and %d paths", doc.OpenAPI, len(doc.Paths))
	}
}

func TestOpenAPICommandIsHidden(t *testing.T) {
	cmd, _, err := newRootCommand().Find([]string{"openapi"})
	if err != nil {
		t.Fatal(err)
	}
	if !cmd.Hidden {
		t.Fatal("the openapi command is visible in the help")
	}
}

func TestCommittedOpenAPIDocumentIsCurrent(t *testing.T) {
	committed, err := os.ReadFile(filepath.Join("..", "..", "web", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	var current bytes.Buffer
	if err := writeOpenAPI(&current); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, current.Bytes()) {
		t.Fatal("web/openapi.json is out of date: run \"make openapi\"")
	}
}
