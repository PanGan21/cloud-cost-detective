package yamlrule

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/plugins/pluginrule"
)

// childArg is the only argument of the rule process (section 5.11.4, "Rule process"). The check is in init, so each
// executable that links this package can be the rule process: ccd and the test executables.
const childArg = "__yamlrule"

func init() {
	if len(os.Args) == 2 && os.Args[1] == childArg {
		os.Exit(serve(os.Stdin, os.Stdout))
	}
}

// The operations of the rule process.
const (
	// opCheck validates a rule in a sandbox with the empty rule tables.
	opCheck = "check"
	// opOpen makes the sandbox of a run with the Parquet files in Dir.
	opOpen = "open"
	// opRun runs the query of a rule in the sandbox of the run.
	opRun = "run"
)

// request is one request to the rule process. Rule is the YAML of the rule key of the manifest.
type request struct {
	Op   string            `json:"op"`
	Rule string            `json:"rule,omitempty"`
	Dir  string            `json:"dir,omitempty"`
	Args map[string]string `json:"args,omitempty"`
}

// response is the answer to a request. Failure is a failure of the rule. Error is an error of the host.
type response struct {
	Failure *wireFailure   `json:"failure,omitempty"`
	Error   string         `json:"error,omitempty"`
	TagKeys map[int]string `json:"tag_keys,omitempty"`
	Columns []string       `json:"columns,omitempty"`
	Rows    [][]wireValue  `json:"rows,omitempty"`
}

type wireFailure struct {
	Reason string `json:"reason"`
	Text   string `json:"text,omitempty"`
	Fix    string `json:"fix,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// maxTransfer is the largest response of the rule process. A result of 1,000 rows with texts of 500 characters
// stays below it, unless the query has a very large number of columns.
const maxTransfer = 16 << 20

var failLarge = invalid("the result is larger than 16 MB")

// wireValue is a value of a result row. Kind is null, text, date, bool, number, or other. A number is the decimal
// text of decimalOf. A date is RFC 3339 text. Other is the text of a value of another type, for example a list.
type wireValue struct {
	Kind string `json:"k"`
	Text string `json:"v,omitempty"`
}

// serve answers the requests of in until in ends. Each request and each response is one JSON value.
func serve(in io.Reader, out io.Writer) int {
	dec, enc := json.NewDecoder(in), json.NewEncoder(out)
	var box *sandbox
	defer func() {
		if box != nil {
			_ = box.close()
		}
	}()
	for {
		var req request
		if err := dec.Decode(&req); errors.Is(err, io.EOF) {
			return 0
		} else if err != nil {
			return 1
		}
		resp := handle(&box, req)
		if err := enc.Encode(resp); err != nil {
			return 1
		}
	}
}

func handle(box **sandbox, req request) response {
	switch req.Op {
	case opCheck:
		d, err := decodeRule(req.Rule)
		if err != nil {
			return errorResponse(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
		defer cancel()
		return errorResponse(validate(ctx, d))
	case opOpen:
		if *box != nil {
			return errorResponse(errors.New("the sandbox is already open"))
		}
		b, err := openFiles(context.Background(), req.Dir)
		if err != nil {
			return errorResponse(err)
		}
		keys, err := b.tagKeys(context.Background())
		if err != nil {
			return errorResponse(errors.Join(err, b.close()))
		}
		*box = b
		return response{TagKeys: keys}
	case opRun:
		if *box == nil {
			return errorResponse(errors.New("the sandbox is not open"))
		}
		return runRule(*box, req)
	}
	return errorResponse(fmt.Errorf("unknown operation %q", req.Op))
}

func runRule(box *sandbox, req request) response {
	d, err := decodeRule(req.Rule)
	if err != nil {
		return errorResponse(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
	defer cancel()
	compiled, err := box.compile(ctx, d)
	if err = classify(ctx, err); err != nil {
		return errorResponse(err)
	}
	cols, rows, err := box.run(ctx, compiled, req.Args)
	if err == nil {
		err = checkColumns(d, cols)
	}
	if err != nil {
		return errorResponse(err)
	}
	resp := response{Columns: make([]string, len(cols)), Rows: make([][]wireValue, len(rows))}
	for i, c := range cols {
		resp.Columns[i] = c.name
	}
	for i, r := range rows {
		resp.Rows[i] = make([]wireValue, len(r))
		for j, v := range r {
			resp.Rows[i][j] = toWire(v)
			if pluginrule.TooLong(resp.Rows[i][j].Text) {
				return errorResponse(invalid("the column " + cols[j].name + " has a text longer than 500 characters"))
			}
		}
	}
	if b, err := json.Marshal(resp); err != nil || len(b) > maxTransfer {
		return errorResponse(failLarge)
	}
	return resp
}

// decodeRule reads the YAML of a rule key that the host decoded before.
func decodeRule(text string) (Definition, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil || len(doc.Content) != 1 {
		return Definition{}, errors.New("read the rule: the YAML is not valid")
	}
	d, problems := Decode(doc.Content[0])
	if len(problems) > 0 {
		return Definition{}, errors.New("read the rule: " + problems[0].Text)
	}
	return d, nil
}

func errorResponse(err error) response {
	var f *failure
	switch {
	case err == nil:
		return response{}
	case errors.As(err, &f):
		return response{Failure: &wireFailure{Reason: f.reason, Text: f.problem.Text, Fix: f.problem.Fix, Detail: f.detail}}
	}
	return response{Error: err.Error()}
}

func toWire(v driver.Value) wireValue {
	switch v := v.(type) {
	case nil:
		return wireValue{Kind: "null"}
	case string:
		return wireValue{Kind: "text", Text: v}
	case time.Time:
		return wireValue{Kind: "date", Text: v.Format(time.RFC3339Nano)}
	case bool:
		return wireValue{Kind: "bool", Text: fmt.Sprint(v)}
	}
	if d, ok := decimalOf(v); ok {
		return wireValue{Kind: "number", Text: d.String()}
	}
	return wireValue{Kind: "other", Text: fmt.Sprint(v)}
}
