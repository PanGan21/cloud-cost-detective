package ingest

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// table reads all files of an import as one table. Its columns are the
// union of the file columns in order of first use. A column of a later file
// that differs from a table column only in letter case is the same column,
// because exports of one source can change the case. A file without a column
// gives empty values for it.
type table struct {
	db      *sql.DB
	dir     string
	files   []storage.SourceFile
	columns []string
	// positions holds, for each file by name, the table column of each column of the file.
	positions map[string][]int
	// commaFree is true when a CSV file of the table has a delimiter other
	// than a comma. Then its amounts can have a decimal comma without quotes.
	commaFree bool
	// nullRows counts the rows of CSV files with the value NULL, which the table reads as empty.
	nullRows int64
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
	t := &table{db: db, dir: dir, files: files, positions: map[string][]int{}}
	for _, f := range files {
		r, err := t.open(ctx, f)
		if err != nil {
			return nil, err
		}
		if c, ok := r.(*csvReader); ok && c.commaFree {
			t.commaFree = true
		}
		t.positions[f.Name] = t.addColumns(r.Header())
		if err := r.Close(); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// addColumns adds the columns of one file to the table and returns the table column of each. A name of the file
// matches a table column with the same name, or else a column of an earlier file that differs only in letter case.
func (t *table) addColumns(header []string) []int {
	known := len(t.columns)
	out := make([]int, len(header))
	for i, c := range header {
		at := slices.Index(t.columns, c)
		if at < 0 {
			at = slices.IndexFunc(t.columns[:known], func(k string) bool { return strings.EqualFold(k, c) })
		}
		if at < 0 {
			at = len(t.columns)
			t.columns = append(t.columns, c)
		}
		out[i] = at
	}
	return out
}

// missingColumns returns, for each file, the columns of the required fields of the mapping that the file does not have.
// The columns of a folder import come from all its files, so one file can miss columns that the mapping uses.
func (t *table) missingColumns(m domain.Mapping) map[string][]string {
	out := map[string][]string{}
	kind := m.ImportKind()
	for _, f := range t.files {
		has := func(c string) bool {
			return slices.ContainsFunc(t.positions[f.Name], func(at int) bool { return t.columns[at] == c })
		}
		for _, fm := range m.Fields {
			if !fm.Field.RequiredIn(kind) {
				continue
			}
			for _, c := range fm.Columns {
				if !has(c) && !slices.Contains(out[f.Name], c) {
					out[f.Name] = append(out[f.Name], c)
				}
			}
		}
	}
	return out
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
	for fi, f := range t.files {
		if err := t.eachOfFile(ctx, f, func(r sourceRow, fileDone float64) error {
			return fn(r, (float64(fi)+fileDone)/float64(len(t.files)))
		}); err != nil {
			return err
		}
	}
	return nil
}

func (t *table) eachOfFile(ctx context.Context, f storage.SourceFile, fn func(sourceRow, float64) error) (err error) {
	r, err := t.open(ctx, f)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	header, positions := r.Header(), t.positions[f.Name]
	for n := 0; ; n++ {
		if n%1000 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		values, row, err := r.Next()
		if errors.Is(err, io.EOF) {
			if c, ok := r.(*csvReader); ok {
				t.nullRows += c.nullRows
			}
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
			out.values[positions[i]] = v
		}
		if err := fn(out, r.Done()); err != nil {
			return err
		}
	}
}
