package storage

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestFetchRunOfImport(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	for i, ids := range [][]string{{"imp-a"}, {"imp-b", "imp-c"}} {
		f := FetchRun{ID: "f" + string(rune('1'+i)), ConnectionID: "c1", JobID: "j", Trigger: "manual", StartedAt: start.Add(time.Duration(i) * time.Hour), Status: "succeeded", ImportIDs: ids}
		if err := s.SaveFetchRun(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	id, at, ok, err := s.FetchRunOfImport(ctx, "c1", "imp-c")
	if err != nil || !ok || id != "f2" || !at.Equal(start.Add(time.Hour)) {
		t.Fatalf("got %s %v %v %v", id, at, ok, err)
	}
	if _, _, ok, err := s.FetchRunOfImport(ctx, "c2", "imp-a"); err != nil || ok {
		t.Fatalf("another connection: got %v %v", ok, err)
	}
	if _, _, ok, err := s.FetchRunOfImport(ctx, "c1", "imp"); err != nil || ok {
		t.Fatalf("a part of an ID: got %v %v", ok, err)
	}
}

func TestATestOfAnOldConnectionIsNotStored(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	c := Connection{ID: "c1", Connector: "prometheus", Name: "Prom", Config: json.RawMessage(`{}`), CreatedAt: now, UpdatedAt: now}
	if err := s.CreateConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearConnectionTest(ctx, "c1", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	result := json.RawMessage(`[{"state":"passed","text":"ok"}]`)
	if stored, err := s.SetConnectionTest(ctx, "c1", result, now, now); err != nil || stored {
		t.Fatalf("got %v, %v", stored, err)
	}
	if stored, err := s.SetConnectionTest(ctx, "c1", result, now, now.Add(time.Second)); err != nil || !stored {
		t.Fatalf("got %v, %v", stored, err)
	}
}
