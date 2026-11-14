package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// SameSourceLine is the warning of a test when another connection of the same connector reads the same source
// (section 5.12.5, test step 6). what is the source in the text, for example "export" or "table". same compares
// the config of the other connection with the config of c. It returns nil when no other connection reads the source.
func SameSourceLine(ctx context.Context, c Connection, what string, same func(config json.RawMessage) bool) (*TestLine, error) {
	if c.Others == nil {
		return nil, nil
	}
	others, err := c.Others(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range others {
		if o.Connector == c.Connector && same(o.Config) {
			return &TestLine{
				State: TestWarning, Text: fmt.Sprintf("Another connection reads the same %s: %s.", what, o.Name),
				Fix: "Delete one of the two connections.",
			}, nil
		}
	}
	return nil, nil
}

// OtherAccount finds a connection of the connector export whose records have billing accounts, but not account.
// The test "Same account" of a quick start fails for it (section 5.12.11). ok is false when no such connection exists.
func OtherAccount(ctx context.Context, c Connection, export, account string) (other Other, ok bool, err error) {
	if c.Others == nil {
		return Other{}, false, nil
	}
	others, err := c.Others(ctx)
	if err != nil {
		return Other{}, false, err
	}
	for _, o := range others {
		if o.Connector == export && len(o.Accounts) > 0 && !slices.Contains(o.Accounts, account) {
			return o, true, nil
		}
	}
	return Other{}, false, nil
}
