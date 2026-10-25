package ingest

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"path/filepath"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// table reads all files of an import as one table. Its columns are the
// union of the file columns in order of first use. A file without a column
// gives empty values for it.
type table struct {
	db      *sql.DB
	dir     string
	files   []storage.SourceFile
	columns []string
	// commaFree is true when a CSV file of the table has a delimiter other
	// than a comma. Then its amounts can have a decimal comma without quotes.
	commaFree bool
}

// sourceRow is one data row of a file.
type sourceRow struct {
	file string
	row  int64
	// values has one value for each table column.
	values []string
	// extra is the number of values beyond the header of the file.
	extra int
}

func openTable(ctx context.Context, db *sql.DB, dir string, files []storage.SourceFile) (*table, error) {
	t := &table{db: db, dir: dir, files: files}
	seen := map[string]bool{}
	for _, f := range files {
		r, err := t.open(ctx, f)
		if err != nil {
			return nil, err
		}
		if c, ok := r.(*csvReader); ok && c.commaFree {
			t.commaFree = true
		}
		for _, c := range r.Header() {
			if !seen[c] {
				seen[c] = true
				t.columns = append(t.columns, c)
			}
		}
		if err := r.Close(); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func (t *table) open(ctx context.Context, f storage.SourceFile) (rowReader, error) {
	ft, ok := formatOf(f.Stored)
	if !ok {
		return nil, errUnsupported(f.Name)
	}
	return openReader(ctx, t.db, filepath.Join(t.dir, f.Stored), f.Name, ft)
}

// each calls fn for each data row of each file, in file order. done is the
// part of the table that it read, from 0 to 1.
func (t *table) each(ctx context.Context, fn func(r sourceRow, done float64) error) error {
	index := make(map[string]int, len(t.columns))
	for i, c := range t.columns {
		index[c] = i
	}
	for fi, f := range t.files {
		if err := t.eachOfFile(ctx, f, index, func(r sourceRow, fileDone float64) error {
			return fn(r, (float64(fi)+fileDone)/float64(len(t.files)))
		}); err != nil {
			return err
		}
	}
	return nil
}

func (t *table) eachOfFile(ctx context.Context, f storage.SourceFile, index map[string]int, fn func(sourceRow, float64) error) (err error) {
	r, err := t.open(ctx, f)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	header := r.Header()
	for n := 0; ; n++ {
		if n%1000 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		values, row, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		// A row with no values, for example ",,," at the end of a spreadsheet export, holds no data.
		if nonEmpty(values) == 0 {
			continue
		}
		out := sourceRow{file: f.Name, row: row, values: make([]string, len(t.columns))}
		for i, v := range values {
			if i >= len(header) {
				out.extra = len(values) - len(header)
				break
			}
			out.values[index[header[i]]] = v
		}
		if err := fn(out, r.Done()); err != nil {
			return err
		}
	}
}
