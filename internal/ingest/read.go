package ingest

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// format is a supported source file format (section 5.1.1).
type format string

const (
	formatCSV     format = ".csv"
	formatCSVGzip format = ".csv.gz"
	formatParquet format = ".parquet"
)

// formatOf returns the format of a file name, or false for other files.
func formatOf(name string) (format, bool) {
	lower := strings.ToLower(name)
	for _, f := range []format{formatCSVGzip, formatCSV, formatParquet} {
		if strings.HasSuffix(lower, string(f)) {
			return f, true
		}
	}
	return "", false
}

func errUnsupported(name string) error {
	return domain.Errorf(domain.KindUnsupported, "Use a CSV (.csv), compressed CSV (.csv.gz), or Parquet (.parquet) file.",
		"The file %q has a format that the tool cannot read.", name)
}

// rowReader reads the data rows of one source file.
type rowReader interface {
	// Header returns the column names.
	Header() []string
	// Next returns the values of the next row and its row number in the file.
	// It returns io.EOF after the last row.
	Next() (values []string, row int64, err error)
	// Done returns the part of the file that is read, from 0 to 1.
	Done() float64
	Close() error
}

func openReader(ctx context.Context, db *sql.DB, path string, f format) (rowReader, error) {
	if f == formatParquet {
		return openParquet(ctx, db, path)
	}
	return openCSV(path, f == formatCSVGzip)
}

// countingReader counts the bytes read from the file, for progress.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

type csvReader struct {
	file   *os.File
	size   int64
	count  *countingReader
	gz     *gzip.Reader
	r      *csv.Reader
	header []string
	// pending holds the rows that header detection read after the header.
	pending []csvRecord
}

type csvRecord struct {
	values []string
	line   int64
}

// headerScanRows is the number of rows near the top of a file in which the reader looks for the header row.
const headerScanRows = 10

func openCSV(path string, gz bool) (*csvReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open source file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("open source file: %w", err)
	}
	c := &csvReader{file: f, size: info.Size(), count: &countingReader{r: f}}
	var src io.Reader = c.count
	if gz {
		if c.gz, err = gzip.NewReader(src); err != nil {
			_ = f.Close()
			return nil, domain.Errorf(domain.KindInvalid, "Check that the file is a gzip-compressed CSV file.", "The file is not valid gzip data: %v.", err)
		}
		src = c.gz
	}
	text, delimiter, err := decodeText(bufio.NewReaderSize(src, 64*1024))
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	c.r = csv.NewReader(text)
	c.r.Comma = delimiter
	c.r.FieldsPerRecord = -1
	c.r.LazyQuotes = true
	if err := c.findHeader(); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// decodeText detects the encoding and the delimiter. UTF-8 is the default.
// A byte order mark selects UTF-16. Text that is not valid UTF-8 is read as
// ISO 8859-1.
func decodeText(br *bufio.Reader) (io.Reader, rune, error) {
	const peek = 64 * 1024
	head, err := br.Peek(peek)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, 0, fmt.Errorf("read source file: %w", err)
	}
	var text io.Reader = br
	switch {
	case bytes.HasPrefix(head, []byte{0xEF, 0xBB, 0xBF}):
		_, _ = br.Discard(3)
		head = head[3:]
	case bytes.HasPrefix(head, []byte{0xFF, 0xFE}), bytes.HasPrefix(head, []byte{0xFE, 0xFF}):
		bigEndian := head[0] == 0xFE
		_, _ = br.Discard(2)
		text = &utf16Reader{r: br, bigEndian: bigEndian}
		return text, delimiterOf(firstLine(decodeUTF16(head[2:], bigEndian))), nil
	case !validUTF8Prefix(head, len(head) == peek):
		text = &latin1Reader{r: br}
		return text, delimiterOf(firstLine(latin1(head))), nil
	}
	return text, delimiterOf(firstLine(string(head))), nil
}

// validUTF8Prefix reports whether b is valid UTF-8. When b fills the whole
// read buffer, a rune at its end can be cut, so an incomplete last rune is allowed.
func validUTF8Prefix(b []byte, full bool) bool {
	if full {
		for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
			if utf8.RuneStart(b[i]) {
				if !utf8.FullRune(b[i:]) {
					b = b[:i]
				}
				break
			}
		}
	}
	return utf8.Valid(b)
}

func firstLine(s string) string {
	s = strings.TrimLeft(s, "\r\n")
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// delimiterOf returns the most frequent of comma, semicolon, tab, and bar
// outside quotes in the line. Comma wins a tie.
func delimiterOf(line string) rune {
	counts := map[rune]int{}
	quoted := false
	for _, r := range line {
		switch {
		case r == '"':
			quoted = !quoted
		case !quoted && strings.ContainsRune(",;\t|", r):
			counts[r]++
		}
	}
	best := ','
	for _, r := range []rune{';', '\t', '|'} {
		if counts[r] > counts[best] {
			best = r
		}
	}
	return best
}

// findHeader takes the first row with two or more values whose number of
// fields is at least 80 % of the largest number of fields near the top of the
// file. Rows before it, for example a title, are skipped.
func (c *csvReader) findHeader() error {
	var rows []csvRecord
	for len(rows) < headerScanRows {
		rec, err := c.read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		rows = append(rows, rec)
	}
	if len(rows) == 0 {
		return domain.Errorf(domain.KindInvalid, "Choose a file with a header row and data rows.", "The file is empty.")
	}
	most := 0
	for _, r := range rows {
		most = max(most, len(r.values))
	}
	at := 0
	for i, r := range rows {
		if nonEmpty(r.values) >= 2 && len(r.values)*5 >= most*4 {
			at = i
			break
		}
	}
	c.header = uniqueNames(rows[at].values)
	c.pending = rows[at+1:]
	return nil
}

func (c *csvReader) read() (csvRecord, error) {
	values, err := c.r.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return csvRecord{}, io.EOF
		}
		return csvRecord{}, domain.Errorf(domain.KindInvalid, "Check that the file is a valid CSV file.", "The CSV text is not valid: %v.", err)
	}
	line, _ := c.r.FieldPos(0)
	return csvRecord{values: values, line: int64(line)}, nil
}

func nonEmpty(values []string) int {
	n := 0
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

// uniqueNames trims the column names, names empty columns, and makes
// repeated names unique, for example "cost (2)".
func uniqueNames(names []string) []string {
	out := make([]string, len(names))
	seen := map[string]int{}
	for i, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			n = fmt.Sprintf("Column %d", i+1)
		}
		seen[n]++
		if seen[n] > 1 {
			n = fmt.Sprintf("%s (%d)", n, seen[n])
		}
		out[i] = n
	}
	return out
}

func (c *csvReader) Header() []string { return c.header }

func (c *csvReader) Next() ([]string, int64, error) {
	if len(c.pending) > 0 {
		rec := c.pending[0]
		c.pending = c.pending[1:]
		return rec.values, rec.line, nil
	}
	rec, err := c.read()
	if err != nil {
		return nil, 0, err
	}
	return rec.values, rec.line, nil
}

func (c *csvReader) Done() float64 {
	if c.size == 0 {
		return 1
	}
	return float64(c.count.n) / float64(c.size)
}

func (c *csvReader) Close() error {
	var err error
	if c.gz != nil {
		err = c.gz.Close()
	}
	return errors.Join(err, c.file.Close())
}

type utf16Reader struct {
	r         *bufio.Reader
	bigEndian bool
	buf       []byte
}

func (u *utf16Reader) Read(p []byte) (int, error) {
	for len(u.buf) == 0 {
		var units []uint16
		for len(units) < 2048 {
			b0, err := u.r.ReadByte()
			if err != nil {
				if len(units) == 0 {
					return 0, err
				}
				break
			}
			b1, err := u.r.ReadByte()
			if err != nil {
				return 0, domain.Errorf(domain.KindInvalid, "Save the file again as UTF-8 or UTF-16.", "The UTF-16 text ends in the middle of a character.")
			}
			units = append(units, unit(b0, b1, u.bigEndian))
		}
		// A surrogate pair must not be split between two reads.
		if n := len(units); n > 0 && utf16.IsSurrogate(rune(units[n-1])) && units[n-1] < 0xDC00 {
			if b0, err := u.r.ReadByte(); err == nil {
				if b1, err := u.r.ReadByte(); err == nil {
					units = append(units, unit(b0, b1, u.bigEndian))
				}
			}
		}
		u.buf = []byte(string(utf16.Decode(units)))
	}
	n := copy(p, u.buf)
	u.buf = u.buf[n:]
	return n, nil
}

func unit(b0, b1 byte, bigEndian bool) uint16 {
	if bigEndian {
		return uint16(b0)<<8 | uint16(b1)
	}
	return uint16(b1)<<8 | uint16(b0)
}

func decodeUTF16(b []byte, bigEndian bool) string {
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		units = append(units, unit(b[i], b[i+1], bigEndian))
	}
	return string(utf16.Decode(units))
}

type latin1Reader struct {
	r   *bufio.Reader
	buf []byte
}

func (l *latin1Reader) Read(p []byte) (int, error) {
	if len(l.buf) == 0 {
		chunk := make([]byte, 4096)
		n, err := l.r.Read(chunk)
		if n == 0 {
			return 0, err
		}
		l.buf = []byte(latin1(chunk[:n]))
	}
	n := copy(p, l.buf)
	l.buf = l.buf[n:]
	return n, nil
}

func latin1(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

type parquetReader struct {
	rows   *sql.Rows
	header []string
	total  int64
	row    int64
}

// openParquet reads a Parquet file with DuckDB. All values become text:
// nested values as JSON, and instants with a time zone as UTC.
func openParquet(ctx context.Context, db *sql.DB, path string) (*parquetReader, error) {
	file := "read_parquet(" + sqlString(path) + ")"
	cols, err := db.QueryContext(ctx, "SELECT column_name, column_type FROM (DESCRIBE SELECT * FROM "+file+")")
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Check that the file is a valid Parquet file.", "The Parquet file cannot be read: %v.", err)
	}
	var names, exprs []string
	for cols.Next() {
		var name, typ string
		if err := cols.Scan(&name, &typ); err != nil {
			_ = cols.Close()
			return nil, fmt.Errorf("read Parquet columns: %w", err)
		}
		quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
		expr := "CAST(" + quoted + " AS VARCHAR)"
		if strings.ContainsAny(typ, "[(") && !strings.HasPrefix(typ, "DECIMAL") {
			expr = "CAST(to_json(" + quoted + ") AS VARCHAR)"
		}
		names = append(names, name)
		exprs = append(exprs, expr)
	}
	if err := errors.Join(cols.Err(), cols.Close()); err != nil {
		return nil, fmt.Errorf("read Parquet columns: %w", err)
	}
	if len(names) == 0 {
		return nil, domain.Errorf(domain.KindInvalid, "Choose a Parquet file with columns.", "The Parquet file has no columns.")
	}
	p := &parquetReader{header: uniqueNames(names)}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+file).Scan(&p.total); err != nil {
		return nil, fmt.Errorf("count Parquet rows: %w", err)
	}
	p.rows, err = db.QueryContext(ctx, "SELECT "+strings.Join(exprs, ", ")+" FROM "+file)
	if err != nil {
		return nil, fmt.Errorf("read Parquet rows: %w", err)
	}
	return p, nil
}

func (p *parquetReader) Header() []string { return p.header }

func (p *parquetReader) Next() ([]string, int64, error) {
	if !p.rows.Next() {
		if err := p.rows.Err(); err != nil {
			return nil, 0, fmt.Errorf("read Parquet rows: %w", err)
		}
		return nil, 0, io.EOF
	}
	raw := make([]sql.NullString, len(p.header))
	dest := make([]any, len(raw))
	for i := range raw {
		dest[i] = &raw[i]
	}
	if err := p.rows.Scan(dest...); err != nil {
		return nil, 0, fmt.Errorf("read Parquet rows: %w", err)
	}
	values := make([]string, len(raw))
	for i, v := range raw {
		values[i] = v.String
	}
	p.row++
	return values, p.row, nil
}

func (p *parquetReader) Done() float64 {
	if p.total == 0 {
		return 1
	}
	return float64(p.row) / float64(p.total)
}

func (p *parquetReader) Close() error { return p.rows.Close() }

// sqlString quotes s as an SQL string literal.
func sqlString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
