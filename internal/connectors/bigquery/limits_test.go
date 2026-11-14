package bigquery

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
)

// limitContext is a context whose time limit ends when the test calls end.
type limitContext struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func newLimitContext() *limitContext {
	return &limitContext{Context: context.Background(), done: make(chan struct{})}
}

func (c *limitContext) Done() <-chan struct{} { return c.done }

func (c *limitContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (c *limitContext) end() { c.once.Do(func() { close(c.done) }) }

// fetchUntil runs a fetch whose time limit ends at the job message stop.
func fetchUntil(t *testing.T, stop string) (connectors.FetchResult, []string, error) {
	t.Helper()
	_, c, conn, _ := setUp(t)
	ctx := newLimitContext()
	var messages []string
	res, err := c.Fetch(ctx, conn, connectors.FetchRequest{To: fetchStart, Dir: t.TempDir(), Progress: func(m string) {
		messages = append(messages, m)
		if m == stop {
			ctx.end()
		}
	}})
	return res, messages, err
}

func TestFetchShowsTheMonthItReads(t *testing.T) {
	_, messages, err := fetchUntil(t, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Reading Google Cloud billing export: September 2026",
		"Reading Google Cloud billing export: October 2026",
		"Reading Google Cloud billing export: November 2026",
	}
	if strings.Join(messages, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q", messages)
	}
}

func TestTimeLimitStopsAtAWholeMonth(t *testing.T) {
	res, _, err := fetchUntil(t, "Reading Google Cloud billing export: October 2026")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || !res.Files[0].Month.Equal(month(time.September)) {
		t.Fatalf("want the file of September only, got %+v", res.Files)
	}
	if _, err := os.Stat(res.Files[0].Path); err != nil {
		t.Fatalf("the file of September must stay: %v", err)
	}
	if res.Notes[len(res.Notes)-1] != billing.NoteContinues {
		t.Errorf("notes: %q", res.Notes)
	}
	state, _ := billing.DecodeState(res.State)
	if len(state.Months) != 1 || state.Months[0].Month != "2026-09" {
		t.Errorf("the state must have only September: %s", res.State)
	}
}

func TestTimeLimitInTheFirstMonthFails(t *testing.T) {
	_, _, err := fetchUntil(t, "Reading Google Cloud billing export: September 2026")
	wantError(t, err, "One month took more than 60 minutes.", "Fetch again when the network is faster.")
}

func TestTableWithNoRowsInTheWatchedMonths(t *testing.T) {
	fake, c, conn, _ := setUp(t)
	for _, m := range []string{"202609", "202610", "202611"} {
		fake.SetMonth(m, fakes.BigQueryMonth{})
	}
	res, err := fetch(t, c, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 || len(res.Notes) != 1 || res.Notes[0] != noDataNote {
		t.Fatalf("got %+v", res)
	}
}

func TestTestWarnsOfAnotherConnectionOfTheSameTable(t *testing.T) {
	_, c, conn, _ := setUp(t)
	conn.Others = func(context.Context) ([]connectors.Other, error) {
		return []connectors.Other{
			{ID: "c2", Connector: ID, Name: "Other table", Config: connection(t, map[string]any{"table": "billing-admin.billing_export.other"}, "").Config},
			{ID: "c3", Connector: ID, Name: "Google Cloud billing 2", Config: connection(t, map[string]any{"auth": "key"}, "").Config},
		}, nil
	}
	res, err := c.Test(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	want := connectors.TestLine{State: connectors.TestWarning, Text: "Another connection reads the same table: Google Cloud billing 2.", Fix: "Delete one of the two connections."}
	if len(res.Lines) != 3 || res.Lines[2] != want {
		t.Fatalf("got %+v", res.Lines)
	}
}
