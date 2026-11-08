package main

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Exit codes of section 9.
const (
	exitUsage  = 1
	exitData   = 2
	exitLocked = 3
	// exitAI: the AI assistant gave no answer.
	exitAI = 4
	// exitConnection: a connection test has a failed check, or a fetch failed.
	exitConnection = 5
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
		return &exitError{code: exitLocked, err: errors.New("Another ccd command uses this workspace. Wait for the other command to end, then run this command again.")}
	}
	return err
}

// commandError is an error that a command returns, as opposed to a usage error of cobra.
type commandError struct{ error }

func (e commandError) Unwrap() error { return e.error }

// markCommandErrors wraps the errors of the commands, so that errorText can tell them from the usage errors of cobra.
func markCommandErrors(c *cobra.Command) {
	if run := c.RunE; run != nil {
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if err := run(cmd, args); err != nil {
				return commandError{err}
			}
			return nil
		}
	}
	for _, sub := range c.Commands() {
		markCommandErrors(sub)
	}
}
