// Package sourcefile writes the gzip CSV files of a fetch (section 5.9.1).
package sourcefile

import (
	"compress/gzip"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Writer writes one file of a fetch.
type Writer struct {
	f    *os.File
	gz   *gzip.Writer
	csv  *csv.Writer
	file connectors.SourceFile
}

// Name is the file name of section 5.9.1, for example prometheus-20261107T1000Z.metrics.csv.gz.
func Name(connector string, start time.Time, kind domain.ImportKind) string {
	return fmt.Sprintf("%s-%s.%s.csv.gz", connector, start.UTC().Format("20060102T1504Z"), kind)
}

// Create makes the file in dir and writes the header row.
func Create(dir, connector string, start time.Time, kind domain.ImportKind, header []string) (*Writer, error) {
	p := filepath.Join(dir, Name(connector, start, kind))
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create the %s file of the fetch: %w", kind, err)
	}
	gz := gzip.NewWriter(f)
	w := &Writer{f: f, gz: gz, csv: csv.NewWriter(gz), file: connectors.SourceFile{Kind: kind, Path: p}}
	if err := w.csv.Write(header); err != nil {
		w.Discard()
		return nil, err
	}
	return w, nil
}

// Write adds rows.
func (w *Writer) Write(rows [][]string) error {
	if err := w.csv.WriteAll(rows); err != nil {
		return fmt.Errorf("write the %s file of the fetch: %w", w.file.Kind, err)
	}
	w.file.Rows += len(rows)
	return nil
}

// Close ends the file. A file with no rows is deleted, and ok is false, because a fetch with no rows makes no import.
func (w *Writer) Close() (file connectors.SourceFile, ok bool, err error) {
	w.csv.Flush()
	err = errors.Join(w.csv.Error(), w.gz.Close(), w.f.Close())
	if err != nil || w.file.Rows == 0 {
		return connectors.SourceFile{}, false, errors.Join(err, os.Remove(w.file.Path))
	}
	return w.file, true, nil
}

// Discard closes and deletes the file. It ignores the errors, because it runs only after another error.
func (w *Writer) Discard() {
	_ = w.gz.Close()
	_ = w.f.Close()
	_ = os.Remove(w.file.Path)
}
