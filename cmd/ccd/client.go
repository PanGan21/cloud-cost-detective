package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/web"
)

// directHost is the host name of the API when the CLI opens the workspace itself.
const directHost = "ccd.direct"

// client calls the API: of the running server, or of a handler in this
// process that opens the workspace directly (section 5.2).
type client struct {
	base  string
	host  string
	token string
	http  *http.Client
	close func() error
}

// connect returns a client for the workspace of the command.
func connect(cmd *cobra.Command) (*client, error) {
	ctx := cmd.Context()
	dir, name, err := workspaceDir(flagWorkspace(cmd))
	if err != nil {
		return nil, err
	}
	if info, err := storage.ReadServerInfo(dir); err == nil {
		c := remoteClient(info)
		if c.ping(ctx) == nil {
			return c, nil
		}
	}
	core, err := openCore(ctx, dir, name, true, directLog(cmd.ErrOrStderr()))
	if err != nil {
		return nil, err
	}
	token := newToken()
	h := api.NewHandler(web.UI(), core.deps, api.Access{Token: token, Hosts: []string{directHost}})
	return &client{
		base: "http://" + directHost, host: directHost, token: token,
		http: &http.Client{Transport: handlerTransport{h}}, close: core.Close,
	}, nil
}

// directLog is the log of a command with no server. The command prints the reasons of the problems itself, so the
// terminal gets only errors. It is also the default log, because the plugin rules write their warnings to it.
func directLog(w io.Writer) *slog.Logger {
	log := slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelError}))
	slog.SetDefault(log)
	return log
}

func remoteClient(info storage.ServerInfo) *client {
	host := info.Host
	if ip := net.ParseIP(host); host == "" || isLoopback(host) || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(info.Port))
	return &client{base: "http://" + addr, host: addr, token: info.Token, http: &http.Client{}, close: func() error { return nil }}
}

func (c *client) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return c.do(ctx, http.MethodGet, "/workspace", nil, nil)
}

// handlerTransport sends each request to a handler in this process.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

// apiError is a Problem answer of the API.
type apiError struct {
	problem api.Problem
}

// Error says what went wrong and how to fix it. A request that is not valid names each field and its problem.
func (e *apiError) Error() string {
	text := e.problem.Detail
	// The fields of a connection have their own sentences, which the detail already has (section 8.2).
	if len(e.problem.Errors) > 0 && e.problem.Type != connectors.ProblemInvalid {
		text = api.PlainErrors(e.problem.Errors)
	}
	if e.problem.Fix == "" {
		return text
	}
	return text + " " + e.problem.Fix
}

// missingID gives a missing item the fix of the CLI. The fix of the API is for the address of a web page.
func missingID(err error, list string) error {
	var e *apiError
	if errors.As(err, &e) && e.problem.Status == http.StatusNotFound {
		e.problem.Fix = fmt.Sprintf("Run %q to see the IDs.", list)
	}
	return err
}

// asExit gives an API error the exit code of section 9: data problems exit with 2.
func asExit(err error) error {
	var e *apiError
	if errors.As(err, &e) {
		switch e.problem.Status {
		case http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
			return dataError(err)
		}
	}
	return err
}

// do sends a JSON request to the API path and decodes the JSON answer into out.
func (c *client) do(ctx context.Context, method, path string, body, out any) error {
	resp, err := c.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("read the answer of %s %s: %w", method, path, err)
	}
	return nil
}

// download returns the body of a file answer.
func (c *client) download(ctx context.Context, path string) ([]byte, error) {
	resp, err := c.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(resp.Body)
}

func (c *client) send(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+api.Prefix+path, reader)
	if err != nil {
		return nil, err
	}
	req.Host = c.host
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call the ccd server: %w", err)
	}
	if resp.StatusCode < 400 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	var p api.Problem
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil || p.Detail == "" {
		return nil, fmt.Errorf("%s %s answered %s", method, path, resp.Status)
	}
	return nil, asExit(&apiError{problem: p})
}

// jobPoll is the time between two reads of a running job.
const jobPoll = 200 * time.Millisecond

// wait reads the job until it is done and reports its progress on stderr.
// Only a terminal gets the progress line: in a script or a log, a line such as
// "Waiting to start (0 %)" is noise. A failed job is a data error.
func (c *client) wait(cmd *cobra.Command, job api.Job) (api.Job, error) {
	last := ""
	errOut := cmd.ErrOrStderr()
	live := isTerminal(errOut)
	if live {
		// The progress line stays on one terminal line and goes when the job is done.
		defer func() {
			if last != "" {
				fmt.Fprint(errOut, "\r\033[K")
			}
		}()
	}
	for !job.Status.Done() {
		if line := fmt.Sprintf("%s (%d %%)", job.Message, job.Progress); live && line != last && !flagJSON(cmd) {
			fmt.Fprint(errOut, "\r\033[K"+line)
			last = line
		}
		select {
		case <-cmd.Context().Done():
			return job, cmd.Context().Err()
		case <-time.After(jobPoll):
		}
		if err := c.do(cmd.Context(), http.MethodGet, "/jobs/"+job.ID, nil, &job); err != nil {
			return job, err
		}
	}
	switch job.Status {
	case domain.JobFailed:
		msg := "The job failed"
		if job.Error != nil {
			msg = job.Error.Detail
			if job.Error.Fix != "" {
				msg += " " + job.Error.Fix
			}
		}
		return job, dataError(errors.New(msg))
	case domain.JobCancelled:
		return job, errors.New("The job was cancelled")
	}
	return job, nil
}

// isTerminal reports whether a standard stream is a terminal: an output can
// write a line again in place, and an input can ask the user. /dev/null is a
// character device but not a terminal.
func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
