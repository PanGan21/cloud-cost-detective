package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Problem is an error in the Problem Details format (RFC 9457) with the extra field "fix".
type Problem struct {
	Type     string              `json:"type" format:"uri-reference" doc:"A URI reference that names the problem type. It is about:blank when the HTTP status says enough."`
	Title    string              `json:"title" doc:"A short summary of the problem type."`
	Status   int                 `json:"status" doc:"The HTTP status code."`
	Detail   string              `json:"detail" doc:"What happened in this case."`
	Fix      string              `json:"fix,omitempty" doc:"One sentence that tells the user how to fix the problem."`
	Instance string              `json:"instance,omitempty" format:"uri-reference" doc:"A URI reference to this occurrence of the problem."`
	Errors   []*huma.ErrorDetail `json:"errors,omitempty" doc:"The individual errors, for example one for each request field that is not valid."`
}

func (p *Problem) Error() string { return p.Detail }

// GetStatus gives huma the HTTP status of the response.
func (p *Problem) GetStatus() int { return p.Status }

// ContentType makes huma send application/problem+json, as RFC 9457 requires.
func (p *Problem) ContentType(ct string) string {
	if ct == "application/json" {
		return "application/problem+json"
	}
	return ct
}

// NewProblem makes a problem with a detail and a fix for the user.
func NewProblem(status int, detail, fix string) *Problem {
	return &Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Detail: detail, Fix: fix}
}

// ProblemRequestInvalid is the type of a request that the schema rejects, for example a missing field or a wrong type (section 8.1).
const ProblemRequestInvalid = "request-invalid"

// newHumaError makes huma report its own errors, for example a request that
// is not valid, as a Problem.
func newHumaError(status int, msg string, errs ...error) huma.StatusError {
	p := NewProblem(status, msg, fixFor(status))
	if msg == noBody {
		p.Detail, p.Fix = "The request has no body.", "Send the request with a JSON body."
	}
	for _, err := range errs {
		if err == nil {
			continue
		}
		if d, ok := err.(huma.ErrorDetailer); ok {
			detail := d.ErrorDetail()
			// An error never repeats a value of the request, because a request can hold a secret, for example the API key.
			// The name of an unknown field and a JSON parse message are also from the request.
			detail.Value = nil
			if detail.Message == unknownField {
				detail.Location = parentLocation(detail.Location)
			}
			detail.Message = plainError(detail)
			p.Errors = append(p.Errors, detail)
			continue
		}
		p.Errors = append(p.Errors, &huma.ErrorDetail{Message: err.Error()})
	}
	if status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		p.Type = ProblemRequestInvalid
	}
	// The generic message of huma names no field, so the detail says what is wrong with each field in plain words.
	if msg == "validation failed" {
		p.Detail = "The request is not valid."
		if len(p.Errors) > 0 {
			p.Detail = PlainErrors(p.Errors)
		}
	}
	return p
}

// PlainErrors joins the plain sentences of the fields, for example "request_timeout_seconds must be 5 or more."
func PlainErrors(errs []*huma.ErrorDetail) string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Message)
	}
	return strings.Join(out, " ")
}

// plainMessages change the validation messages of huma into plain words. %[1]s is the field and %[2]s the limit.
var plainMessages = []struct {
	re   *regexp.Regexp
	text string
}{
	{regexp.MustCompile(`^expected number >= (.+)$`), "%[1]s must be %[2]s or more."},
	{regexp.MustCompile(`^expected number > (.+)$`), "%[1]s must be more than %[2]s."},
	{regexp.MustCompile(`^expected number <= (.+)$`), "%[1]s must be %[2]s or less."},
	{regexp.MustCompile(`^expected number < (.+)$`), "%[1]s must be less than %[2]s."},
	{regexp.MustCompile(`^expected length >= 1$`), "%[1]s must not be empty."},
	{regexp.MustCompile(`^expected length >= (\d+)$`), "%[1]s must have %[2]s characters or more."},
	{regexp.MustCompile(`^expected length <= (\d+)$`), "%[1]s must have %[2]s characters or fewer."},
	{regexp.MustCompile(`^expected array length >= (\d+)$`), "%[1]s must have %[2]s items or more."},
	{regexp.MustCompile(`^expected array length <= (\d+)$`), "%[1]s must have %[2]s items or fewer."},
	{regexp.MustCompile(`^expected boolean$`), "%[1]s must be true or false."},
	{regexp.MustCompile(`^expected integer$`), "%[1]s must be a whole number."},
	{regexp.MustCompile(`^expected number$`), "%[1]s must be a number."},
	{regexp.MustCompile(`^expected string$`), "%[1]s must be text."},
	{regexp.MustCompile(`^expected array$`), "%[1]s must be a list."},
}

// noBody is the message of huma for a request with no body where the operation needs one.
const noBody = "request body is required"

// unknownField is the message of huma for a field that the schema does not have. Its location holds the field name.
const unknownField = "unexpected property"

var (
	requiredProperty = regexp.MustCompile(`^expected required property (\S+) to be present$`)
	oneOf            = regexp.MustCompile(`^expected value to be one of "(.+)"$`)
	pattern          = regexp.MustCompile(`^expected string to match pattern (.+)$`)
)

// patternWords say the patterns of the schema in plain words.
var patternWords = map[string]string{
	`^[a-z][a-z0-9_]{0,47}$`: "1 to 48 characters: a lowercase letter, then lowercase letters, digits, or _",
}

// plainError says the problem of one field in plain words. A message that is not a fixed message of the schema,
// for example a JSON parse error, can quote the request, so the plain text never repeats it.
func plainError(e *huma.ErrorDetail) string {
	field := fieldName(e.Location)
	switch {
	case e.Message == unknownField && field == "":
		return "The request has a field that is not known."
	case e.Message == unknownField:
		return field + " has a field that is not known."
	case field == "" && e.Message == "expected object":
		return "The request body must be a JSON object."
	}
	// The name of a required field is from the schema, not from the request.
	if m := requiredProperty.FindStringSubmatch(e.Message); m != nil {
		return "Add the field " + strings.TrimPrefix(field+"."+m[1], ".") + "."
	}
	name := field
	if name == "" {
		name = "The value"
	}
	if m := pattern.FindStringSubmatch(e.Message); m != nil && patternWords[m[1]] != "" {
		return name + " must have " + patternWords[m[1]] + "."
	}
	if m := oneOf.FindStringSubmatch(e.Message); m != nil {
		return name + " must be " + orList(strings.Split(m[1], ", ")) + "."
	}
	for _, pm := range plainMessages {
		if m := pm.re.FindStringSubmatch(e.Message); m != nil {
			limit := ""
			if len(m) > 1 {
				limit = plainNumber(m[1])
			}
			return fmt.Sprintf(pm.text, name, limit)
		}
	}
	if field == "" {
		return notJSON
	}
	return name + " is not valid."
}

// plainNumber writes a limit of the schema with groups of thousands, for example "1,048,576" for "1.048576e+06".
func plainNumber(limit string) string {
	f, err := strconv.ParseFloat(limit, 64)
	if err != nil {
		return limit
	}
	return domain.Grouped(strconv.FormatFloat(f, 'f', -1, 64), "-")
}

// fieldName is the location of an error without the part of the request, for example "interval_hours" for
// "body.interval_hours". It is empty for the body itself.
func fieldName(location string) string {
	for _, prefix := range []string{"body", "query", "path", "header"} {
		if location == prefix {
			return ""
		}
		location = strings.TrimPrefix(location, prefix+".")
	}
	return location
}

// parentLocation removes the last part of a location, for example the name of an unknown field.
func parentLocation(location string) string {
	if i := strings.LastIndex(location, "."); i >= 0 {
		return location[:i]
	}
	return ""
}

// orList joins values with commas and "or", for example "manual or cli" or "md, html, or csv".
func orList(values []string) string {
	if len(values) < 3 {
		return strings.Join(values, " or ")
	}
	return strings.Join(values[:len(values)-1], ", ") + ", or " + values[len(values)-1]
}

const notJSON = "The request body is not valid JSON."

func fixFor(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "Correct the value, then try again."
	case http.StatusNotFound:
		return "Check the address. Maybe someone deleted the item."
	case http.StatusRequestEntityTooLarge:
		return "Send a smaller request."
	}
	return ""
}

var kindStatus = map[domain.ErrorKind]int{
	domain.KindInvalid:     http.StatusUnprocessableEntity,
	domain.KindNotFound:    http.StatusNotFound,
	domain.KindConflict:    http.StatusConflict,
	domain.KindForbidden:   http.StatusForbidden,
	domain.KindTooLarge:    http.StatusRequestEntityTooLarge,
	domain.KindUnsupported: http.StatusUnsupportedMediaType,
	domain.KindUpstream:    http.StatusBadGateway,
}

// problemOf changes an error of the core into a Problem.
func problemOf(err error) error {
	if e, ok := domain.AsError(err); ok {
		p := NewProblem(kindStatus[e.Kind], e.Detail, e.Fix)
		if e.Type != "" {
			p.Type = e.Type
		}
		return p
	}
	if errors.Is(err, storage.ErrNotFound) {
		// The text of the error holds the ID from the path, and an error never repeats a value of the request.
		return NewProblem(http.StatusNotFound, "This item does not exist.", fixFor(http.StatusNotFound))
	}
	return NewProblem(http.StatusInternalServerError, "Internal error: "+err.Error(),
		"Try again. If the problem stays, report it with this message.")
}
