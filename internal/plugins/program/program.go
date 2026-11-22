// Package program is the host of connector programs (section 5.11.6). It starts a program with hashicorp/go-plugin
// for each operation and makes an enabled program a connectors.Connector.
package program

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	connectorv1 "github.com/PanGan21/cloud-cost-detective/proto/connector/v1"
	"github.com/PanGan21/cloud-cost-detective/sdk/connector"
)

// ProblemStartFailed is the problem type of an enable whose Info call fails (section 8.2).
const ProblemStartFailed = "plugin-start-failed"

// Fixes of a failure of the program.
const (
	fixAuthor   = "Read the server log, or ask the author of the program."
	fixNoAnswer = "Ask the author of the plugin, or disable it."
)

// limits are the time limits of section 5.11.6. The tests make them shorter.
type limits struct {
	start, info, test, fetch time.Duration
}

var defaultLimits = limits{start: 10 * time.Second, info: 10 * time.Second, test: 60 * time.Second, fetch: connectors.ReadLimit}

// Options are the parts of the tool that a program uses.
type Options struct {
	Log *slog.Logger
	// Check runs before each start of the process. The plugin host gives the trust check of section 5.11.2: an
	// error when the plugin is off or its files changed.
	Check func(ctx context.Context) error
	// FileLimit is the largest file of a fetch: the upload size limit of section 5.1.1. Zero means 2 GB.
	FileLimit int64
}

// Program is an enabled connector program with the description that its Info call gave. It implements
// connectors.Connector and connectors.Configurable.
type Program struct {
	plugin   plugins.Plugin
	opts     Options
	limits   limits
	desc     connectors.Description
	target   string
	produces []domain.ImportKind
}

// Load starts the program, calls Info, and checks the description (section 5.11.2, step 5). The error of a failed
// Info call has the type plugin-start-failed.
func Load(ctx context.Context, p plugins.Plugin, opts Options) (*Program, error) {
	return load(ctx, p, opts, defaultLimits)
}

func load(ctx context.Context, p plugins.Plugin, opts Options, l limits) (*Program, error) {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	if opts.FileLimit <= 0 {
		opts.FileLimit = 2 << 30
	}
	prog := &Program{plugin: p, opts: opts, limits: l}
	for _, k := range p.Manifest.Produces {
		prog.produces = append(prog.produces, domain.ImportKind(k))
	}
	var info *connectorv1.InfoResponse
	err := prog.call(ctx, l.info, "", func(ctx context.Context, c connectorv1.ConnectorClient) error {
		var err error
		info, err = c.Info(ctx, &connectorv1.InfoRequest{})
		return err
	})
	if err == nil {
		prog.desc, prog.target, err = describe(info)
	}
	if err != nil {
		var e *domain.Error
		if errors.As(err, &e) {
			startFailed := *e
			startFailed.Kind, startFailed.Type = domain.KindInvalid, ProblemStartFailed
			return nil, &startFailed
		}
		return nil, err
	}
	return prog, nil
}

// call starts the process, runs one operation with its time limit, and stops the process (section 5.11.6).
func (p *Program) call(ctx context.Context, limit time.Duration, secret string, op func(context.Context, connectorv1.ConnectorClient) error) error {
	if p.opts.Check != nil {
		if err := p.opts.Check(ctx); err != nil {
			return err
		}
	}
	out := &logWriter{log: p.opts.Log, plugin: p.plugin.Name, secret: secret}
	defer out.flush()
	config := p.clientConfig(out)
	client := plugin.NewClient(config)
	started := false
	defer func() { p.stop(client, config.Cmd, started) }()
	rpc, err := client.Client()
	if err != nil {
		return p.startError(err, secret)
	}
	raw, err := rpc.Dispense(connector.PluginName)
	if err != nil {
		return p.startError(err, secret)
	}
	started = true
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err = op(cctx, raw.(connectorv1.ConnectorClient))
	if c := status.Code(err); !canceled(ctx) && (c == codes.Canceled || c == codes.DeadlineExceeded) {
		// The server side of the stream can stop it at the time limit before cctx shows the end of the time limit.
		select {
		case <-cctx.Done():
		case <-time.After(time.Second):
		}
	}
	switch {
	case err == nil:
		return nil
	case canceled(ctx):
		return ctx.Err()
	case cctx.Err() != nil:
		// The time limit of the caller can end first, for example the 60 seconds of a test. It is the same limit.
		return domain.Errorf(domain.KindUpstream, fixNoAnswer, "The program %s did not answer in %s.", p.plugin.Name, duration(limit))
	}
	p.opts.Log.Warn("connector program failed", "plugin", p.plugin.Name, "error", redact(err.Error(), secret))
	if status.Code(err) == codes.Unavailable || client.Exited() {
		return p.crashed()
	}
	msg := strings.TrimSpace(clean(redact(status.Convert(err).Message(), secret)))
	if msg == "" {
		return domain.Errorf(domain.KindUpstream, fixAuthor, "The program %s gave an error with no text.", p.plugin.Name)
	}
	return domain.Errorf(domain.KindUpstream, fixAuthor, "The program %s gave this error: %s", p.plugin.Name, sentence(limitText(msg)))
}

// canceled reports whether the caller canceled ctx. The end of a time limit of the caller is not a cancel.
func canceled(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// killWait is the longest wait for client.Kill: its 2 seconds for a graceful stop, and a margin.
const killWait = 3 * time.Second

// stop stops the program and each process of its process group (section 5.11.6, rule 3). client.Kill waits until
// the output of the program closes, and a process that the program started can keep it open. Thus stop waits for
// client.Kill only for a limited time. A program that did not start gets no time for a graceful stop.
func (p *Program) stop(client *plugin.Client, cmd *exec.Cmd, started bool) {
	if !started {
		killGroup(cmd)
	}
	done := make(chan struct{})
	go func() {
		client.Kill()
		close(done)
	}()
	select {
	case <-done:
		killGroup(cmd)
		return
	case <-time.After(killWait):
	}
	killGroup(cmd)
	select {
	case <-done:
	case <-time.After(time.Second):
		// Only a process that left the process group can keep the output open after the kill of the group.
		p.opts.Log.Warn("a process of the connector program keeps its output open after the stop", "plugin", p.plugin.Name)
	}
}

func (p *Program) clientConfig(out io.Writer) *plugin.ClientConfig {
	dir, _ := filepath.Abs(p.plugin.Dir)
	cmd := exec.Command(filepath.Join(dir, p.plugin.Manifest.Executable))
	cmd.Dir = dir
	cmd.Env = environment()
	newGroup(cmd)
	return &plugin.ClientConfig{
		HandshakeConfig:  connector.Handshake,
		Plugins:          plugin.PluginSet{connector.PluginName: &connector.GRPCPlugin{}},
		Cmd:              cmd,
		AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC},
		AutoMTLS:         true,
		SkipHostEnv:      true,
		StartTimeout:     p.limits.start,
		SyncStdout:       io.Discard,
		SyncStderr:       out,
		Stderr:           out,
		// The null logger keeps go-plugin from writing the standard error of the program to the server output.
		Logger: hclog.NewNullLogger(),
	}
}

// environment is the only environment of the program: no secret and no cloud variable of the tool (section 10.1).
func environment() []string {
	names := []string{"PATH", "HOME", "TMPDIR"}
	if runtime.GOOS == "windows" {
		names = []string{"PATH", "USERPROFILE", "SystemRoot", "TEMP"}
	}
	var env []string
	for _, n := range names {
		if v, ok := os.LookupEnv(n); ok {
			env = append(env, n+"="+v)
		}
	}
	return env
}

// startError gives the text of a failed handshake. go-plugin has no error types for these causes, so the
// function compares the texts of its errors.
func (p *Program) startError(err error, secret string) error {
	p.opts.Log.Warn("connector program did not start", "plugin", p.plugin.Name, "error", redact(err.Error(), secret))
	msg := err.Error()
	switch {
	case strings.Contains(msg, "incompatible API version"):
		return domain.Errorf(domain.KindUnsupported, "Install a version of the program for this version of the tool.",
			"The program %s uses another plugin protocol.", p.plugin.Name)
	case strings.Contains(msg, "timeout while waiting for plugin to start"):
		return domain.Errorf(domain.KindUpstream, fixAuthor, "The program %s did not start in %s.", p.plugin.Name, duration(p.limits.start))
	}
	return p.crashed()
}

func (p *Program) crashed() error {
	return domain.Errorf(domain.KindUpstream, fixAuthor, "The program %s stopped with an error.", p.plugin.Name)
}

// duration is a time limit in words, for example "60 seconds" or "15 minutes".
func duration(d time.Duration) string {
	unit, n := "second", int(d/time.Second)
	if d > time.Minute && d%time.Minute == 0 {
		unit, n = "minute", int(d/time.Minute)
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}
