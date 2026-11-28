// Command badprogram is the test program of the program tests (section 10.4, item 15). The field mode of the
// config selects what Test and Fetch do. The variable start, which the tests set with -ldflags, selects what the
// program does before the handshake.
package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/hashicorp/go-plugin"

	"github.com/PanGan21/cloud-cost-detective/sdk/connector"
)

// start is "protocol2" for another protocol version, or "hang" for a program that never answers the handshake.
var start string

type config struct {
	Mode    string `json:"mode"`
	Outside string `json:"outside"` // a file outside the fetch folder, for the modes dotdot and link
}

type bad struct{}

func (bad) Info(context.Context) (connector.Info, error) {
	return connector.Info{
		Name: "Bad program", Description: "The test program",
		Fields: []connector.Field{
			{Name: "mode", Label: "Mode", Type: "text", Default: ""},
			{Name: "outside", Label: "Outside file", Type: "text", Default: ""},
			{Name: "token", Label: "Token", Type: "secret"},
		},
		TargetField: "mode", DefaultIntervalHours: 24,
	}, nil
}

func (bad) Test(_ context.Context, req connector.TestRequest) (connector.TestResult, error) {
	c := decode(req.Config)
	if c.Mode == "env" {
		return connector.TestResult{Lines: envLines(req.Secret)}, nil
	}
	if c.Mode == "sleep" {
		sleep()
	}
	if c.Mode == "holdpipe" {
		holdPipe()
	}
	return connector.TestResult{Lines: []connector.TestLine{{State: "passed", Text: "The mode is " + c.Mode + "."}}}, nil
}

func (bad) Fetch(_ context.Context, req connector.FetchRequest) (connector.FetchResult, error) {
	c := decode(req.Config)
	file := func(path string) connector.FetchResult {
		return connector.FetchResult{Files: []connector.SourceFile{{Kind: "inventory", Path: path, Rows: 1}}}
	}
	switch c.Mode {
	case "crash":
		os.Exit(3)
	case "sleep":
		sleep()
	case "env":
		printEnv(req.Secret)
	case "orphan":
		orphan()
	case "dotdot":
		return file(filepath.Join("..", filepath.Base(c.Outside))), nil
	case "absolute":
		write(filepath.Join(req.Dir, "inventory.csv.gz"))
		return file(filepath.Join(req.Dir, "inventory.csv.gz")), nil
	case "link":
		must(os.Symlink(c.Outside, filepath.Join(req.Dir, "inventory.csv.gz")))
		return file("inventory.csv.gz"), nil
	case "badstate":
		write(filepath.Join(req.Dir, "inventory.csv.gz"))
		return connector.FetchResult{Files: file("inventory.csv.gz").Files, State: json.RawMessage("{not json")}, nil
	case "twice":
		write(filepath.Join(req.Dir, "inventory.csv.gz"))
		f := file("inventory.csv.gz").Files[0]
		return connector.FetchResult{Files: []connector.SourceFile{f, f}}, nil
	case "missing":
		return file("inventory.csv.gz"), nil
	case "otherkind":
		write(filepath.Join(req.Dir, "metrics.csv.gz"))
		return connector.FetchResult{Files: []connector.SourceFile{{Kind: "metrics", Path: "metrics.csv.gz", Rows: 1}}}, nil
	}
	write(filepath.Join(req.Dir, "inventory.csv.gz"))
	return file("inventory.csv.gz"), nil
}

func decode(raw json.RawMessage) config {
	var c config
	must(json.Unmarshal(raw, &c))
	return c
}

// sleep writes the process ID to the file pid in the plugin folder, so that the test can see that the process stops.
// Then it waits for a long time. It ignores the cancel of a call.
func sleep() {
	must(os.WriteFile("pid", []byte(strconv.Itoa(os.Getpid())), 0o600))
	time.Sleep(10 * time.Minute)
}

// orphan starts a process that lives longer than the fetch and writes its process ID to the file childpid in the
// plugin folder.
func orphan() {
	cmd := exec.Command("sleep", "30")
	must(cmd.Start())
	must(os.WriteFile("childpid", []byte(strconv.Itoa(cmd.Process.Pid)), 0o600))
}

// holdPipe starts a process that keeps the standard output and error of the program open, and writes its process
// ID to the file childpid in the plugin folder. go-plugin replaces os.Stdout and os.Stderr, so it uses the file
// descriptors 1 and 2.
func holdPipe() {
	cmd := exec.Command("sleep", "30")
	cmd.Stdout, cmd.Stderr = os.NewFile(1, "stdout"), os.NewFile(2, "stderr")
	must(cmd.Start())
	must(os.WriteFile("childpid", []byte(strconv.Itoa(cmd.Process.Pid)), 0o600))
}

// envLines gives the environment and the secret of the program as test lines, so a test reads them from the
// answer and does not depend on the time of the log.
func envLines(secret string) []connector.TestLine {
	var lines []connector.TestLine
	for _, e := range os.Environ() {
		lines = append(lines, connector.TestLine{State: "passed", Text: e})
	}
	return append(lines, connector.TestLine{State: "passed", Text: "the secret is " + secret})
}

func printEnv(secret string) {
	for _, e := range os.Environ() {
		fmt.Fprintln(os.Stderr, e)
	}
	fmt.Fprintln(os.Stderr, "the secret is "+secret)
}

func write(path string) {
	f, err := os.Create(path)
	must(err)
	gz := gzip.NewWriter(f)
	_, err = gz.Write([]byte("ResourceId,ResourceType,ObservedAt\nvol-1,volume,2026-11-01\n"))
	must(err)
	must(gz.Close())
	must(f.Close())
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	switch start {
	case "hang":
		sleep()
	case "protocol2":
		h := connector.Handshake
		h.ProtocolVersion = 2
		plugin.Serve(&plugin.ServeConfig{
			HandshakeConfig: h,
			Plugins:         plugin.PluginSet{connector.PluginName: &connector.GRPCPlugin{Impl: bad{}}},
			GRPCServer:      plugin.DefaultGRPCServer,
		})
		return
	}
	connector.Serve(bad{})
}
