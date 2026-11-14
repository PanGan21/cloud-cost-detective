package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func withOthers(others []Other, err error) Connection {
	return Connection{ID: "c1", Connector: "aws_export", Others: func(context.Context) ([]Other, error) { return others, err }}
}

func TestSameSourceLine(t *testing.T) {
	same := func(config json.RawMessage) bool { return string(config) == `"same"` }
	others := []Other{
		{ID: "c2", Connector: "aws_export", Name: "Other export", Config: json.RawMessage(`"other"`)},
		{ID: "c3", Connector: "azure_export", Name: "Azure billing", Config: json.RawMessage(`"same"`)},
		{ID: "c4", Connector: "aws_export", Name: "AWS billing", Config: json.RawMessage(`"same"`)},
	}
	got, err := SameSourceLine(context.Background(), withOthers(others, nil), "export", same)
	want := TestLine{State: TestWarning, Text: "Another connection reads the same export: AWS billing.", Fix: "Delete one of the two connections."}
	if err != nil || got == nil || *got != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := SameSourceLine(context.Background(), withOthers(others[:2], nil), "export", same); err != nil || got != nil {
		t.Fatalf("another connector or another source is not the same export: %+v, %v", got, err)
	}
	if got, err := SameSourceLine(context.Background(), Connection{}, "export", same); err != nil || got != nil {
		t.Fatalf("a connection with no others: %+v, %v", got, err)
	}
	failure := errors.New("the store failed")
	if _, err := SameSourceLine(context.Background(), withOthers(nil, failure), "export", same); !errors.Is(err, failure) {
		t.Fatalf("got %v", err)
	}
}

func TestOtherAccount(t *testing.T) {
	others := []Other{
		{ID: "c2", Connector: "aws_export", Name: "No data yet"},
		{ID: "c3", Connector: "aws_cost_api", Name: "Totals", Accounts: []string{"999999999999"}},
		{ID: "c4", Connector: "aws_export", Name: "AWS billing", Accounts: []string{"111122223333", "444455556666"}},
	}
	ctx := context.Background()
	if _, ok, err := OtherAccount(ctx, withOthers(others, nil), "aws_export", "444455556666"); ok || err != nil {
		t.Fatalf("an export with the same account must pass: %v, %v", ok, err)
	}
	got, ok, err := OtherAccount(ctx, withOthers(others, nil), "aws_export", "222233334444")
	if !ok || err != nil || got.Name != "AWS billing" {
		t.Fatalf("got %+v, %v, %v", got, ok, err)
	}
	if _, ok, err := OtherAccount(ctx, Connection{}, "aws_export", "222233334444"); ok || err != nil {
		t.Fatalf("a connection with no others: %v, %v", ok, err)
	}
}
