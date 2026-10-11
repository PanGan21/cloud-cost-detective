//go:build e2e

// Package e2e tests the built ccd executable from the outside: the CLI and
// the HTTP server on a free port with a temporary workspace.
// Run it with "make build" and then "go test -tags e2e ./e2e/".
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var ccdBin string

func TestMain(m *testing.M) {
	bin := os.Getenv("CCD_BIN")
	if bin == "" {
		bin = filepath.Join("..", "bin", "ccd")
	}
	abs, err := filepath.Abs(bin)
	if err == nil {
		_, err = os.Stat(abs)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot find the ccd executable at %s: %v. Run \"make build\" first, or set CCD_BIN.\n", bin, err)
		os.Exit(1)
	}
	ccdBin = abs
	os.Exit(m.Run())
}

type serverInfo struct {
	PID   int    `json:"pid"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// server is a running "ccd start" process with its own workspace.
type server struct {
	t     *testing.T
	dir   string
	base  string
	host  string
	token string
	out   *syncBuffer
}

// syncBuffer collects the output of a process that writes while the test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startServer starts "ccd start" without a browser on a free port and
// stops it when the test ends.
func startServer(t *testing.T) *server {
	t.Helper()
	dir := t.TempDir()
	out := &syncBuffer{}
	cmd := exec.Command(ccdBin, "start", "--workspace", dir, "--port", "0", "--no-browser")
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ccd: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { stopProcess(t, cmd, done, out) })
	info := waitServerInfo(t, dir, cmd.Process.Pid, done, out)
	host := fmt.Sprintf("127.0.0.1:%d", info.Port)
	if !strings.Contains(out.String(), "http://"+host+"/?token="+info.Token) {
		t.Errorf("ccd start did not print the address with the token; output:\n%s", out.String())
	}
	return &server{t: t, dir: dir, base: "http://" + host, host: host, token: info.Token, out: out}
}

func waitServerInfo(t *testing.T, dir string, pid int, done chan error, out *syncBuffer) serverInfo {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			done <- err
			t.Fatalf("ccd start ended early (%v); output:\n%s", err, out.String())
		default:
		}
		data, err := os.ReadFile(filepath.Join(dir, "server.json"))
		if err == nil {
			var info serverInfo
			if err := json.Unmarshal(data, &info); err != nil {
				t.Fatalf("server.json is not valid JSON: %v\n%s", err, data)
			}
			if info.PID != pid || info.Port == 0 || info.Token == "" {
				t.Fatalf("server.json has unexpected values: %+v (pid of ccd start is %d)", info, pid)
			}
			return info
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("ccd start wrote no server.json in 30 s; output:\n%s", out.String())
	return serverInfo{}
}

func stopProcess(t *testing.T, cmd *exec.Cmd, done chan error, out *syncBuffer) {
	_ = cmd.Process.Signal(os.Interrupt)
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ccd start did not stop cleanly: %v; output:\n%s", err, out.String())
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Errorf("ccd start did not stop in 20 s after an interrupt")
	}
}

// response is an HTTP answer with its body.
type response struct {
	status int
	header http.Header
	body   []byte
}

// send makes a request with the given headers and does not follow redirects.
func (s *server) send(method, path string, body []byte, header map[string]string) response {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, bytes.NewReader(body))
	if err != nil {
		s.t.Fatalf("make request %s %s: %v", method, path, err)
	}
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("read the answer of %s %s: %v", method, path, err)
	}
	return response{status: resp.StatusCode, header: resp.Header, body: data}
}

// api sends an authorized JSON request to the API and returns the answer.
func (s *server) api(method, path string, body any) response {
	s.t.Helper()
	var data []byte
	header := map[string]string{"Authorization": "Bearer " + s.token}
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			s.t.Fatalf("encode the body of %s %s: %v", method, path, err)
		}
		header["Content-Type"] = "application/json"
	}
	return s.send(method, "/api/v1"+path, data, header)
}

// call sends an API request, checks the status, and decodes the JSON answer.
// Numbers stay json.Number, so that the checks can see how the API sent them.
func (s *server) call(method, path string, body any, wantStatus int) obj {
	s.t.Helper()
	r := s.api(method, path, body)
	if r.status != wantStatus {
		s.t.Fatalf("%s %s: status %d, want %d; request %s; answer %s", method, path, r.status, wantStatus, mustJSON(body), r.body)
	}
	v := decode(s.t, r.body)
	checkNoFractionalNumbers(s.t, method+" "+path, v)
	m, ok := v.(map[string]any)
	if !ok {
		s.t.Fatalf("%s %s: the answer is not a JSON object: %s", method, path, r.body)
	}
	return obj(m)
}

// waitJob reads the job until it ends and fails the test unless it succeeded.
func (s *server) waitJob(id string) obj {
	s.t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		job := s.call(http.MethodGet, "/jobs/"+id, nil, http.StatusOK)
		switch job.str("status") {
		case "succeeded":
			return job
		case "failed", "cancelled":
			s.t.Fatalf("job %s ended with status %s: %s", id, job.str("status"), mustJSON(job))
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.t.Fatalf("job %s did not end in 2 minutes", id)
	return nil
}

// startJob sends a request that answers 202 with a job and waits for the job.
func (s *server) startJob(method, path string, body any) obj {
	s.t.Helper()
	accepted := s.call(method, path, body, http.StatusAccepted)
	return s.waitJob(accepted.obj("job").str("id"))
}

// cli runs ccd with the arguments and returns its output and exit code.
func cli(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ccdBin, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.String(), errOut.String(), 0
	case errors.As(err, &exit):
		return out.String(), errOut.String(), exit.ExitCode()
	}
	t.Fatalf("run ccd %v: %v", args, err)
	return "", "", 0
}

// cliOK runs ccd and fails the test unless it exits with code 0.
func cliOK(t *testing.T, args ...string) string {
	t.Helper()
	stdout, stderr, code := cli(t, args...)
	if code != 0 {
		t.Fatalf("ccd %v: exit code %d, want 0\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
	}
	return stdout
}
