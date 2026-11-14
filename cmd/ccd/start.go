package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/web"
)

const (
	defaultHost = "127.0.0.1"
	defaultPort = 8740
)

func newStartCommand() *cobra.Command {
	var host string
	var port int
	var allowHosts []string
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the local server and open the browser",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServer(cmd, host, port, allowHosts, !noBrowser)
		},
	}
	cmd.Flags().StringVar(&host, "host", defaultHost, "the address to bind to")
	cmd.Flags().IntVar(&port, "port", defaultPort, "the port to listen on")
	cmd.Flags().StringSliceVar(&allowHosts, "allow-host", nil, "also accept requests for this host name, for example a proxy")
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "do not open the browser")
	return cmd
}

// runServer serves the workspace until the process gets an interrupt or a
// termination signal.
func runServer(cmd *cobra.Command, host string, port int, allowHosts []string, browser bool) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, name, err := workspaceDir(flagWorkspace(cmd))
	if err != nil {
		return err
	}
	localPaths := isLoopback(host)
	if !localPaths {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: the server binds to %s, so other computers can try to reach it. Imports from local paths are off. Kubernetes connections, Docker connections, connections with a CA file, and billing connections with the sign-in of this computer do not work.\n", host)
	}
	log := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil))
	core, err := openCore(ctx, dir, name, localPaths, log)
	if err != nil {
		return err
	}
	defer func() { _ = core.Close() }()
	// The undo of a report delete lasts until the next start of the server.
	if err := core.store.PurgeDeletedReports(ctx); err != nil {
		return err
	}
	// The undo of a delete of the AI log also lasts until the next start of the server.
	if err := core.store.PurgeAILog(ctx); err != nil {
		return err
	}
	// The undo of a connection delete also lasts until the next start of the server (section 5.9.2).
	if err := core.deps.Connections.PurgeDeleted(ctx); err != nil {
		return err
	}
	if err := analyzeNewRules(ctx, core); err != nil {
		return err
	}
	// The schedule runs while the server runs and stops before the job queue closes.
	scheduleCtx, stopSchedule := context.WithCancel(ctx)
	scheduled := make(chan struct{})
	go func() {
		defer close(scheduled)
		core.deps.Connections.Schedule(scheduleCtx)
	}()
	defer func() {
		stopSchedule()
		<-scheduled
	}()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("listen on %s port %d: %w. Use --port to choose another port", host, port, err)
	}
	port = ln.Addr().(*net.TCPAddr).Port
	urlHost := "127.0.0.1"
	if ip := net.ParseIP(host); !localPaths && (ip == nil || !ip.IsUnspecified()) {
		// The server binds to one address of this computer, so the browser must use it.
		urlHost = host
		allowHosts = append(allowHosts, host)
	}
	token := newToken()
	handler := api.NewHandler(web.UI(), core.deps, api.Access{Token: token, Hosts: api.LocalHosts(strconv.Itoa(port), allowHosts)})
	if err := storage.WriteServerInfo(dir, storage.ServerInfo{PID: os.Getpid(), Host: host, Port: port, Token: token}); err != nil {
		_ = ln.Close()
		return err
	}
	defer func() { _ = storage.RemoveServerInfo(dir) }()
	url := fmt.Sprintf("http://%s/?token=%s", net.JoinHostPort(urlHost, strconv.Itoa(port)), token)
	fmt.Fprintf(cmd.OutOrStdout(), "Started Cloud Cost Detective with workspace %q.\nOpen %s\nPress Ctrl+C to stop.\n", name, url)
	if browser {
		if err := openBrowser(url); err != nil {
			fmt.Fprintln(cmd.ErrOrStderr(), "Cannot open the browser. Open the address above.")
		}
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("stop the server: %w", err)
	}
	return nil
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// isLoopback reports whether host is an address of this computer only, for
// example 127.0.0.1 or localhost.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// analyzeNewRules queues one analysis run when this version has rules or rule versions that the latest run did not know.
// Thus after an upgrade the rules show their new results, next steps and data needs, without a new import.
func analyzeNewRules(ctx context.Context, c *core) error {
	added, err := c.deps.Findings.HasNewRules(ctx)
	if err != nil || !added {
		return err
	}
	_, err = c.queue.SubmitOrJoin(ctx, domain.JobAnalysisRun, func(ctx context.Context, r *jobs.Run) error {
		_, err := c.deps.Findings.Analyze(ctx, r.ID(), r.Progress)
		return err
	})
	return err
}
