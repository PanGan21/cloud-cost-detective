package connectors

import (
	"errors"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// transientError is a failure that can pass at the next try: a 5xx or 429 answer, a network error, or a time limit.
type transientError struct{ err *domain.Error }

func (e transientError) Error() string   { return e.err.Error() }
func (e transientError) Unwrap() error   { return e.err }
func (e transientError) Transient() bool { return true }

// Transient marks e as a failure that can pass at the next try. A failed test then keeps an earlier ready state
// (section 5.9.2). domain.AsError still finds e.
func Transient(e *domain.Error) error { return transientError{e} }

// IsTransient reports whether err is a failure that can pass at the next try.
func IsTransient(err error) bool {
	var t interface{ Transient() bool }
	return errors.As(err, &t) && t.Transient()
}
