package storage

import (
	"context"
	"fmt"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
)

// ConnectionAccounts returns the billing account IDs of the active cost records of each connection, sorted, by
// connection ID. The test of a quick start compares them (section 5.12.11, "Same account").
func (s *Store) ConnectionAccounts(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT i.connection_id, r.billing_account_id
		FROM cost_record r JOIN import i ON i.id = r.import_id
		WHERE r.superseded_by_import IS NULL AND i.connection_id IS NOT NULL ORDER BY ALL`)
	if err != nil {
		return nil, fmt.Errorf("read the billing accounts of the connections: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]string{}
	for rows.Next() {
		var id, account string
		if err := rows.Scan(&id, &account); err != nil {
			return nil, fmt.Errorf("read the billing accounts of the connections: %w", err)
		}
		out[id] = append(out[id], account)
	}
	return out, rows.Err()
}

// AccountPair is a billing account and a sub-account of cost records. SubAccountID is "" for a record with no
// sub-account.
type AccountPair struct {
	BillingAccountID, SubAccountID string
}

// ImportAccounts returns the pairs of billing account and sub-account of the active records of an import, sorted.
// AWS shows with them that an export is in a member account (section 5.12.3, "Notes").
func (s *Store) ImportAccounts(ctx context.Context, importID string) ([]AccountPair, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT billing_account_id, coalesce(sub_account_id, '')
		FROM cost_record WHERE import_id = ? AND superseded_by_import IS NULL ORDER BY ALL`, importID)
	if err != nil {
		return nil, fmt.Errorf("read the accounts of import %s: %w", importID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []AccountPair
	for rows.Next() {
		var p AccountPair
		if err := rows.Scan(&p.BillingAccountID, &p.SubAccountID); err != nil {
			return nil, fmt.Errorf("read the accounts of import %s: %w", importID, err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AccountKey is a cloud provider and a billing account.
type AccountKey struct {
	Provider, BillingAccountID string
}

// TotalsConnections returns the name of the quick start whose totals are active records of each account. An account
// with the totals of more than one quick start gets the first name. A quick start that is deleted permanently has
// no name, so its account is not in the map.
func (s *Store) TotalsConnections(ctx context.Context) (map[AccountKey]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.provider, r.billing_account_id, min(n.name)
		FROM cost_record r JOIN import i ON i.id = r.import_id JOIN connection n ON n.id = i.connection_id
		WHERE r.superseded_by_import IS NULL AND i.connector IN (?, ?) GROUP BY ALL`, billing.AWSCostAPI, billing.AzureCostAPI)
	if err != nil {
		return nil, fmt.Errorf("read the quick starts of the accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[AccountKey]string{}
	for rows.Next() {
		var k AccountKey
		var name string
		if err := rows.Scan(&k.Provider, &k.BillingAccountID, &name); err != nil {
			return nil, fmt.Errorf("read the quick starts of the accounts: %w", err)
		}
		out[k] = name
	}
	return out, rows.Err()
}
