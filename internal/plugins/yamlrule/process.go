package yamlrule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
)

const (
	// memoryLimit is the largest memory of the rule process: the 1 GB of DuckDB, the values outside the buffer
	// manager of DuckDB, and the runtime.
	memoryLimit = 2 << 30
	// sampleEvery is the time between two reads of the memory of the rule process.
	sampleEvery = 20 * time.Millisecond
	// stopWait is the time that a close waits for the rule process to stop before it kills it.
	stopWait = 2 * time.Second
)

// failStopped is the failure of a rule process that stopped during a request, for example a crash of DuckDB.
var failStopped = &failure{reason: "The rule sandbox stopped during the query."}

// child is a rule process (section 5.11.4, "Rule process"). The process has no environment variables and does not
// open the workspace database. It gets the rules and the Parquet copies of the rule tables through its requests.
type child struct {
	cmd *exec.Cmd
	in  *os.File
	out *os.File
	enc *json.Encoder
	dec *json.Decoder
	// limit is the reader of dec. It refuses a response larger than maxTransfer and a little more.
	limit *limitReader
	// exited closes when the process stopped.
	exited chan struct{}
	// overMemory is true when the memory watch killed the process.
	overMemory atomic.Bool
	// killed is true after a kill. The process then cannot take more requests.
	killed atomic.Bool
}

// startChild starts a rule process: this executable with the argument childArg.
func startChild() (*child, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("start the rule process: %w", err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("start the rule process: %w", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("start the rule process: %w", err), inR.Close(), inW.Close())
	}
	cmd := exec.Command(exe, childArg)
	// An empty environment: no secret, no home folder, and no setting of the tool. On Windows, Go adds SYSTEMROOT.
	cmd.Env = []string{}
	cmd.Stdin, cmd.Stdout = inR, outW
	err = cmd.Start()
	// The process has its own copies of these ends of the pipes.
	closeErr := errors.Join(inR.Close(), outW.Close())
	if err != nil {
		return nil, errors.Join(fmt.Errorf("start the rule process: %w", err), inW.Close(), outR.Close())
	}
	limit := &limitReader{r: outR}
	c := &child{cmd: cmd, in: inW, out: outR, enc: json.NewEncoder(inW), dec: json.NewDecoder(limit), limit: limit, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(c.exited)
	}()
	go c.watch()
	if closeErr != nil {
		c.close()
		return nil, fmt.Errorf("start the rule process: %w", closeErr)
	}
	return c, nil
}

// watch kills the process when its memory passes memoryLimit. On a system with no memory read, it does nothing.
func (c *child) watch() {
	t := time.NewTicker(sampleEvery)
	defer t.Stop()
	for {
		select {
		case <-c.exited:
			return
		case <-t.C:
		}
		n, err := residentBytes(c.cmd.Process.Pid)
		if err != nil {
			return
		}
		if n > memoryLimit {
			c.overMemory.Store(true)
			c.kill()
			return
		}
	}
}

func (c *child) kill() {
	c.killed.Store(true)
	_ = c.cmd.Process.Kill()
}

// call sends a request and returns the response. A limit above zero is the time limit of the request: at the
// limit, call kills the process and gives failTime. A process that stops gives failMemory or failStopped. After
// such a failure, the process cannot take more requests.
func (c *child) call(ctx context.Context, limit time.Duration, req request) (response, error) {
	if c.killed.Load() {
		return response{}, c.stopped()
	}
	if err := c.enc.Encode(req); err != nil {
		c.kill()
		return response{}, c.stopped()
	}
	type answer struct {
		resp response
		err  error
	}
	got := make(chan answer, 1)
	// The process writes one response for each request, so the decoder has no bytes of a next response.
	c.limit.left = maxTransfer + 1<<10
	go func() {
		var a answer
		a.err = c.dec.Decode(&a.resp)
		got <- a
	}()
	var timeout <-chan time.Time
	if limit > 0 {
		t := time.NewTimer(limit)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case a := <-got:
		if a.err != nil {
			c.kill()
			if errors.Is(a.err, errTransfer) {
				<-c.exited
				return response{}, failLarge
			}
			return response{}, c.stopped()
		}
		return a.resp, a.resp.err()
	case <-timeout:
		c.kill()
		return response{}, failTime
	case <-ctx.Done():
		c.kill()
		return response{}, ctx.Err()
	}
}

// stopped waits for the end of the process and gives the failure of its stop.
func (c *child) stopped() error {
	<-c.exited
	if c.overMemory.Load() {
		return failMemory
	}
	return failStopped
}

// err returns the failure or the error of the response.
func (r response) err() error {
	switch {
	case r.Failure != nil:
		return &failure{reason: r.Failure.Reason, problem: plugins.Problem{Text: r.Failure.Text, Fix: r.Failure.Fix}, detail: r.Failure.Detail}
	case r.Error != "":
		return errors.New("rule sandbox: " + r.Error)
	}
	return nil
}

// close ends the input of the process, so that it closes its sandbox and stops. A process that does not stop in
// stopWait gets a kill. The exit status of the process does not matter: the next run starts a new process.
func (c *child) close() {
	_ = c.in.Close()
	select {
	case <-c.exited:
	case <-time.After(stopWait):
		c.kill()
		<-c.exited
	}
	_ = c.out.Close()
}

var errTransfer = errors.New("the response of the rule process is too large")

// limitReader reads at most left bytes and then gives errTransfer.
type limitReader struct {
	r    io.Reader
	left int
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errTransfer
	}
	n, err := l.r.Read(p[:min(len(p), l.left)])
	l.left -= n
	return n, err
}
