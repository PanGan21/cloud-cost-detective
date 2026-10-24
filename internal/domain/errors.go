package domain

import (
	"errors"
	"fmt"
)

// ErrorKind is the class of a user-facing error. The API changes it into an
// HTTP status and the CLI into an exit code.
type ErrorKind int

const (
	KindInvalid ErrorKind = iota + 1
	KindNotFound
	KindConflict
	KindForbidden
	KindTooLarge
	KindUnsupported
	// KindUpstream is a failure of an external service, for example the AI provider.
	KindUpstream
)

// Error is a failure that the user can fix. Detail says what happened and Fix
// says what to do.
type Error struct {
	Kind   ErrorKind
	Detail string
	Fix    string
	// Type names the problem for a client that must act on it, for example "consent-required". Empty for most errors.
	Type string
}

func (e *Error) Error() string { return e.Detail }

// Errorf makes an Error with a formatted detail.
func Errorf(kind ErrorKind, fix, format string, args ...any) *Error {
	return &Error{Kind: kind, Detail: fmt.Sprintf(format, args...), Fix: fix}
}

// AsError returns the Error in the chain of err, if there is one.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
