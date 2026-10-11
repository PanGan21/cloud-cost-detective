package main

import (
	"errors"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Exit codes of section 9.
const (
	exitUsage  = 1
	exitData   = 2
	exitLocked = 3
)

// exitError is an error with the exit code of the command.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func (e *exitError) Unwrap() error { return e.err }

// exitCode returns the exit code for the error of a command. Errors with no
// code of their own, for example an unknown option, are usage errors.
func exitCode(err error) int {
	var e *exitError
	if errors.As(err, &e) {
		return e.code
	}
	return exitUsage
}

func dataError(err error) error { return &exitError{code: exitData, err: err} }

// lockError gives the lock error its exit code and message.
func lockError(err error) error {
	if errors.Is(err, storage.ErrLocked) {
		return &exitError{code: exitLocked, err: errors.New("Another ccd process uses this workspace")}
	}
	return err
}
