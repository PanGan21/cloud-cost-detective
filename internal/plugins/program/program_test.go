//go:build unix

package program

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
)

// The tests build the programs with go build into a temporary folder (section 10.4, item 15).
var (
	binDir   string
	binOnce  sync.Map // the name of the program to a *buildResult
	testTime = time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
)

type buildResult struct {
	once sync.Once
	path string
	err  error
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ccd-programs-")
	if err != nil {
		panic(err)
	}
	binDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// build builds a program once for all tests. start sets the variable start of badprogram.
func build(t *testing.T, pkg, name, start string) string {
	t.Helper()
	v, _ := binOnce.LoadOrStore(name, &buildResult{})
	b := v.(*buildResult)
	b.once.Do(func() {
		b.path = filepath.Join(binDir, name)
		args := []string{"build", "-o", b.path}
		if start != "" {
			args = append(args, "-ldflags", "-X main.start="+start)
		}
		out, err := exec.Command("go", append(args, pkg)...).CombinedOutput()
		if err != nil {
			b.err = errors.New(string(out))
		}
	})
	if b.err != nil {
		t.Fatalf("build %s: %v", name, b.err)
	}
	return b.path
}

// install makes a plugin folder in a test home folder with the program as its executable.
func install(t *testing.T, binary, name string, produces ...string) plugins.Plugin {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".cloud-cost-detective", "plugins", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o700); err != nil {
		t.Fatal(err)
	}
	return plugins.Plugin{Name: name, Dir: dir, Manifest: plugins.Manifest{
		Format: plugins.Format, Name: name, Type: plugins.TypeProgram, Version: "1.0.0", Description: "A test program.",
		Executable: name, Permissions: []string{"The test files"}, Produces: produces,
	}}
}

func badProgram(t *testing.T, start string, opts Options, l limits) (*Program, plugins.Plugin, error) {
	t.Helper()
	bin := build(t, "../testdata/badprogram", "badprogram"+start, start)
	p := install(t, bin, "bad", "inventory")
	prog, err := load(context.Background(), p, opts, l)
	return prog, p, err
}

func mustBadProgram(t *testing.T, opts Options, l limits) (*Program, plugins.Plugin) {
	t.Helper()
	prog, p, err := badProgram(t, "", opts, l)
	if err != nil {
		t.Fatal(err)
	}
	return prog, p
}

func conn(mode, outside string) connectors.Connection {
	return connectors.Connection{ID: "c1", Connector: "custom.bad", Config: []byte(`{"mode":"` + mode + `","outside":"` + outside + `"}`)}
}

func errText(err error) string {
	if e, ok := domain.AsError(err); ok {
		return e.Detail
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestAnotherProtocolVersionFailsTheHandshake(t *testing.T) {
	_, _, err := badProgram(t, "protocol2", Options{}, defaultLimits)
	e, ok := domain.AsError(err)
	if !ok || e.Detail != "The program bad uses another plugin protocol." || e.Fix != "Install a version of the program for this version of the tool." ||
		e.Type != ProblemStartFailed {
		t.Fatalf("got %#v", err)
	}
}

func TestProgramThatDoesNotStart(t *testing.T) {
	l := defaultLimits
	l.start = time.Second
	start := time.Now()
	_, p, err := badProgram(t, "hang", Options{}, l)
	if got := errText(err); got != "The program bad did not start in 1 second." {
		t.Fatalf("got %q", got)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the start took %s", d)
	}
	checkStopped(t, waitPID(t, p.Dir))
}

// TestStartTimeoutStopsAChildThatHoldsThePipes uses a program whose child keeps the output pipes open. The wait
// for the pipes must not make the start take longer than its limit.
func TestStartTimeoutStopsAChildThatHoldsThePipes(t *testing.T) {
	script := filepath.Join(t.TempDir(), "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 40 &\necho $! > childpid\nsleep 40\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := install(t, script, "sh_sleep", "inventory")
	l := defaultLimits
	l.start = time.Second
	start := time.Now()
	_, err := load(context.Background(), p, Options{}, l)
	if got := errText(err); got != "The program sh_sleep did not start in 1 second." {
		t.Fatalf("got %q", got)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("the start took %s", d)
	}
	waitStopped(t, readPID(t, filepath.Join(p.Dir, "childpid")))
}

func TestStopDoesNotWaitForAChildThatHoldsThePipes(t *testing.T) {
	prog, p := mustBadProgram(t, Options{}, defaultLimits)
	start := time.Now()
	if _, err := prog.Test(context.Background(), conn("holdpipe", "")); err != nil {
		t.Fatal(err)
	}
	// killWait and a margin for a slow test computer.
	if d := time.Since(start); d > 6*time.Second {
		t.Errorf("the test took %s", d)
	}
	waitStopped(t, readPID(t, filepath.Join(p.Dir, "childpid")))
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// waitStopped waits for the reap of a process after the kill of its group.
func waitStopped(t *testing.T, pid int) {
	t.Helper()
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("the process %d still runs", pid)
}

func TestTestThatDoesNotAnswer(t *testing.T) {
	l := defaultLimits
	l.test = 2 * time.Second
	prog, p := mustBadProgram(t, Options{}, l)
	// The caller has the same time limit, as the test of a connection has.
	ctx, cancel := context.WithTimeout(context.Background(), l.test)
	defer cancel()
	_, err := prog.Test(ctx, conn("sleep", ""))
	e, ok := domain.AsError(err)
	if !ok || e.Detail != "The program bad did not answer in 2 seconds." || e.Fix != "Ask the author of the plugin, or disable it." {
		t.Fatalf("got %#v", err)
	}
	checkStopped(t, waitPID(t, p.Dir))
}

func TestDescribeFromInfo(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	d := prog.Describe()
	if d.Name != "Bad program" || d.Group != connectors.GroupProgram || !d.LocalOnly || d.MaxIntervalHours != 168 ||
		d.DefaultIntervalHours != 24 || len(d.Fields) != 3 || d.Fields[2].Type != connectors.FieldSecret {
		t.Fatalf("got %+v", d)
	}
	if prog.ID() != "custom.bad" || prog.Target([]byte(`{"mode":"x"}`)) != "x" || len(prog.AllowedOperations()) != 0 {
		t.Fatalf("got %s %s", prog.ID(), prog.Target([]byte(`{"mode":"x"}`)))
	}
}

func TestCrashDuringFetch(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	_, err := prog.Fetch(context.Background(), conn("crash", ""), connectors.FetchRequest{To: testTime, Dir: t.TempDir()})
	e, ok := domain.AsError(err)
	if !ok || e.Detail != "The program bad stopped with an error." || e.Fix != "Read the server log, or ask the author of the program." {
		t.Fatalf("got %#v", err)
	}
}

// waitPID waits for the file pid that badprogram writes in its folder before it sleeps.
func waitPID(t *testing.T, dir string) int {
	t.Helper()
	for range 200 {
		if b, err := os.ReadFile(filepath.Join(dir, "pid")); err == nil && len(b) > 0 {
			pid, err := strconv.Atoi(string(b))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the program wrote no pid file")
	return 0
}

func checkStopped(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the process %d still runs: %v", pid, err)
	}
}

func TestFetchTimeLimitStopsTheProcess(t *testing.T) {
	l := defaultLimits
	// 2 seconds give the program time to start on a test computer with a high load.
	l.fetch = 2 * time.Second
	prog, p := mustBadProgram(t, Options{}, l)
	_, err := prog.Fetch(context.Background(), conn("sleep", ""), connectors.FetchRequest{To: testTime, Dir: t.TempDir()})
	if got := errText(err); got != "The program bad did not answer in 2 seconds." {
		t.Fatalf("got %q", got)
	}
	checkStopped(t, waitPID(t, p.Dir))
}

func TestFetchStopsTheProcessesOfTheProgram(t *testing.T) {
	prog, p := mustBadProgram(t, Options{}, defaultLimits)
	if _, err := prog.Fetch(context.Background(), conn("orphan", ""), connectors.FetchRequest{To: testTime, Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(p.Dir, "childpid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	// The kill of the group is complete when Fetch returns. Only the reap of the process by its parent can take time.
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("the process %d of the program still runs after the fetch", pid)
}

func TestTestTimeLimitText(t *testing.T) {
	if got := duration(60 * time.Second); got != "60 seconds" {
		t.Errorf("got %q", got)
	}
	if got := duration(15 * time.Minute); got != "15 minutes" {
		t.Errorf("got %q", got)
	}
}

func TestCancelStopsTheProcessIn2Seconds(t *testing.T) {
	prog, p := mustBadProgram(t, Options{}, defaultLimits)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := prog.Fetch(ctx, conn("sleep", ""), connectors.FetchRequest{To: testTime, Dir: t.TempDir()})
		done <- err
	}()
	pid := waitPID(t, p.Dir)
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the fetch did not stop")
	}
	// Kill waits 2 seconds. The rest is a margin for a slow test computer.
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("the cancel took %s", d)
	}
	checkStopped(t, pid)
}

func TestFilesThatFailTheChecks(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	outside := filepath.Join(t.TempDir(), "outside.csv.gz")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"dotdot":    "The program bad gave a file outside its fetch folder.",
		"absolute":  "The program bad gave a file outside its fetch folder.",
		"link":      "The program bad gave a link or a folder in place of a file.",
		"otherkind": "The program bad gave a file of a kind that is not in produces of its plugin.yaml.",
		"twice":     "The program bad gave two files of the same kind.",
		"missing":   "The program bad gave a file that does not exist.",
	}
	for mode, want := range cases {
		t.Run(mode, func(t *testing.T) {
			// The fetch folder is next to the outside file, so that ../outside.csv.gz exists.
			dir, err := os.MkdirTemp(filepath.Dir(outside), ".fetch-")
			if err != nil {
				t.Fatal(err)
			}
			_, err = prog.Fetch(context.Background(), conn(mode, outside), connectors.FetchRequest{To: testTime, Dir: dir})
			if got := errText(err); got != want {
				t.Fatalf("got %q", got)
			}
		})
	}
}

func TestStateThatIsNotJSONFailsTheFetch(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	_, err := prog.Fetch(context.Background(), conn("badstate", ""), connectors.FetchRequest{To: testTime, Dir: t.TempDir()})
	if got := errText(err); !strings.Contains(got, "fetch state that is not valid") {
		t.Fatalf("got %q", got)
	}
}

func TestFetchRenamesTheFile(t *testing.T) {
	prog, _ := mustBadProgram(t, Options{}, defaultLimits)
	dir := t.TempDir()
	got, err := prog.Fetch(context.Background(), conn("", ""), connectors.FetchRequest{To: testTime, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 1 || filepath.Base(got.Files[0].Path) != "custom.bad-20261107T1000Z.inventory.csv.gz" ||
		got.Files[0].Kind != domain.KindInventory || got.Files[0].Rows != 1 {
		t.Fatalf("got %+v", got.Files)
	}
	if _, err := os.Stat(got.Files[0].Path); err != nil {
		t.Fatal(err)
	}
}

func TestProgramGetsNoSecretOfTheEnvironment(t *testing.T) {
	t.Setenv("CCD_SECRET_AI_API_KEY", "host-key-0123456789")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "host-aws-0123456789")
	var buf bytes.Buffer
	lw := &lockedWriter{w: &buf}
	log := slog.New(slog.NewTextHandler(lw, &slog.HandlerOptions{Level: slog.LevelDebug}))
	prog, _ := mustBadProgram(t, Options{Log: log}, defaultLimits)
	c := conn("env", "")
	c.Secret = "connection-secret-42"
	if _, err := prog.Test(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	// The host does not wait for the output pipes of the program, so its last lines can come a moment later.
	out := waitForLog(t, lw, "the secret is [secret]")
	if !strings.Contains(out, "PATH=") || !strings.Contains(out, "plugin=bad") {
		t.Fatalf("the log has no output of the program: %s", out)
	}
	for _, s := range []string{"CCD_SECRET_", "host-key-0123456789", "host-aws-0123456789", "connection-secret-42"} {
		if strings.Contains(out, s) {
			t.Errorf("the log contains %s", s)
		}
	}
}

type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

func (l *lockedWriter) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.String()
}

// waitForLog returns the log when it contains text, or after 10 seconds.
func waitForLog(t *testing.T, l *lockedWriter, text string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(l.String(), text) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	out := l.String()
	if !strings.Contains(out, text) {
		t.Fatalf("the log has no %q: %s", text, out)
	}
	return out
}

func TestCheckRunsBeforeEachStart(t *testing.T) {
	var calls int
	off := errors.New("the plugin is off")
	opts := Options{Check: func(context.Context) error {
		calls++
		if calls > 1 {
			return off
		}
		return nil
	}}
	prog, _ := mustBadProgram(t, opts, defaultLimits)
	if _, err := prog.Test(context.Background(), conn("", "")); !errors.Is(err, off) {
		t.Fatalf("got %v", err)
	}
}
