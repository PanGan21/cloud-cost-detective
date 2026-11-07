package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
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

// newHumaError makes huma report its own errors, for example a request that
// is not valid, as a Problem.
func newHumaError(status int, msg string, errs ...error) huma.StatusError {
	p := NewProblem(status, msg, fixFor(status))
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
				detail.Location = ""
			}
			if text, known := plainError(detail); !known {
				detail.Message = text
			}
			p.Errors = append(p.Errors, detail)
			continue
		}
		p.Errors = append(p.Errors, &huma.ErrorDetail{Message: err.Error()})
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

// PlainErrors says in plain words what is wrong with each field, one sentence for each, for example
// "request_timeout_seconds must be 5 or more."
func PlainErrors(errs []*huma.ErrorDetail) string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		text, _ := plainError(e)
		out = append(out, text)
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
	{regexp.MustCompile(`^expected value to be one of "(.+)"$`), "%[1]s must be one of: %[2]s."},
	{regexp.MustCompile(`^expected boolean$`), "%[1]s must be true or false."},
	{regexp.MustCompile(`^expected integer$`), "%[1]s must be a whole number."},
	{regexp.MustCompile(`^expected number$`), "%[1]s must be a number."},
	{regexp.MustCompile(`^expected string$`), "%[1]s must be text."},
	{regexp.MustCompile(`^expected array$`), "%[1]s must be a list."},
}

// unknownField is the message of huma for a field that the schema does not have. Its location holds the field name.
const unknownField = "unexpected property"

var requiredProperty = regexp.MustCompile(`^expected required property (\S+) to be present$`)

// plainError says the problem of one field in plain words. known is false for a message that is not a fixed message
// of the schema, for example a JSON parse error that quotes the body. The plain text never repeats such a message.
func plainError(e *huma.ErrorDetail) (string, bool) {
	field := e.Location
	for _, prefix := range []string{"body", "query", "path", "header"} {
		if field == prefix {
			field = ""
		}
		field = strings.TrimPrefix(field, prefix+".")
	}
	switch {
	case e.Message == unknownField:
		return "The request has a field that is not known.", true
	case field == "" && e.Message == "expected object":
		return "The request body must be a JSON object.", true
	}
	if m := requiredProperty.FindStringSubmatch(e.Message); m != nil {
		return capitalize(strings.TrimPrefix(field+"."+m[1], ".")) + " is missing.", true
	}
	name := field
	if name == "" {
		name = "The value"
	}
	for _, pm := range plainMessages {
		if m := pm.re.FindStringSubmatch(e.Message); m != nil {
			limit := ""
			if len(m) > 1 {
				limit = m[1]
			}
			return fmt.Sprintf(pm.text, name, limit), true
		}
	}
	// newHumaError already replaced such a message with one of these sentences.
	if field == "" {
		return notJSON, e.Message == notJSON
	}
	invalidField := name + " is not valid."
	return invalidField, e.Message == invalidField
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

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
