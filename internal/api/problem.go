package api

import (
	"errors"
	"net/http"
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
			detail.Value = nil
			p.Errors = append(p.Errors, detail)
			continue
		}
		p.Errors = append(p.Errors, &huma.ErrorDetail{Message: err.Error()})
	}
	return p
}

func fixFor(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "Correct the fields listed in errors and send the request again."
	case http.StatusNotFound:
		return "Check the address. The item may have been deleted."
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
		return NewProblem(http.StatusNotFound, capitalize(err.Error())+".", fixFor(http.StatusNotFound))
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
