package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/identity"
)

// aliasesSQL selects the aliases of the metric samples and the inventory records, with their source.
const aliasesSQL = `SELECT 'metrics' AS alias_source, alias FROM (SELECT DISTINCT alias FROM metric_sample)
	UNION ALL SELECT 'inventory', alias FROM (SELECT DISTINCT alias FROM inventory_record)`

// rematch links all aliases again with the automatic methods (section 5.1.10,
// "When matching runs"). Manual decisions stay. Thus the order of the imports
// does not change the links.
func rematch(ctx context.Context, q queryer) error {
	aliases, err := readAliases(ctx, q, aliasesSQL)
	if err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, "DELETE FROM resource_identity WHERE match_method NOT IN ('manual', 'none_manual')"); err != nil {
		return fmt.Errorf("match resources: %w", err)
	}
	if len(aliases) == 0 {
		return nil
	}
	x, patterns, decisions, err := matchInputs(ctx, q)
	if err != nil {
		return err
	}
	var automatic []identity.Link
	for _, l := range identity.MatchAll(x, aliases, patterns, decisions) {
		if !l.Method.Manual() {
			automatic = append(automatic, l)
		}
	}
	return insertLinks(ctx, q, automatic)
}

func readAliases(ctx context.Context, q queryer, query string, args ...any) ([]identity.Alias, error) {
	rows, err := q.QueryContext(ctx, query+" ORDER BY 1, 2", args...)
	if err != nil {
		return nil, fmt.Errorf("read aliases: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []identity.Alias
	for rows.Next() {
		var a identity.Alias
		var source string
		if err := rows.Scan(&source, &a.Name); err != nil {
			return nil, fmt.Errorf("read aliases: %w", err)
		}
		a.Source = domain.AliasSource(source)
		out = append(out, a)
	}
	return out, rows.Err()
}

// matchInputs reads the candidates, the patterns, and the manual decisions.
func matchInputs(ctx context.Context, q queryer) (*identity.Index, []domain.IdentityPattern, []identity.Decision, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT resource_id, COALESCE(resource_name, ''), cost_kind = 'allocated' FROM cost_record
		WHERE superseded_by_import IS NULL AND resource_id IS NOT NULL`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read billing resources: %w", err)
	}
	var resources []identity.Resource
	for rows.Next() {
		var r identity.Resource
		if err := rows.Scan(&r.ID, &r.Name, &r.Allocated); err != nil {
			_ = rows.Close()
			return nil, nil, nil, fmt.Errorf("read billing resources: %w", err)
		}
		resources = append(resources, r)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, nil, fmt.Errorf("read billing resources: %w", err)
	}
	patterns, err := identityPatterns(ctx, q)
	if err != nil {
		return nil, nil, nil, err
	}
	decisions, err := manualDecisions(ctx, q)
	if err != nil {
		return nil, nil, nil, err
	}
	return identity.NewIndex(resources), patterns, decisions, nil
}

func manualDecisions(ctx context.Context, q queryer) ([]identity.Decision, error) {
	rows, err := q.QueryContext(ctx, `SELECT alias_source, alias, match_method, COALESCE(billing_resource_id, '')
		FROM resource_identity WHERE match_method IN ('manual', 'none_manual')`)
	if err != nil {
		return nil, fmt.Errorf("read manual links: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []identity.Decision
	for rows.Next() {
		var d identity.Decision
		var source, method string
		if err := rows.Scan(&source, &d.Name, &method, &d.BillingResourceID); err != nil {
			return nil, fmt.Errorf("read manual links: %w", err)
		}
		d.Source, d.Method = domain.AliasSource(source), domain.MatchMethod(method)
		out = append(out, d)
	}
	return out, rows.Err()
}

// linkBatch is the number of rows of one INSERT.
const linkBatch = 500

func insertLinks(ctx context.Context, q queryer, links []identity.Link) error {
	now := time.Now().UTC()
	for start := 0; start < len(links); start += linkBatch {
		batch := links[start:min(start+linkBatch, len(links))]
		values := make([]string, len(batch))
		args := make([]any, 0, 7*len(batch))
		for i, l := range batch {
			candidates, err := json.Marshal(l.Candidates)
			if err != nil {
				return fmt.Errorf("match resources: %w", err)
			}
			values[i] = "(?, ?, ?, ?, ?, CAST(? AS JSON), ?)"
			args = append(args, string(l.Source), l.Name, nullString(l.BillingResourceID), string(l.Method),
				nullString(l.Reason), string(candidates), now)
		}
		if _, err := q.ExecContext(ctx, "INSERT INTO resource_identity VALUES "+strings.Join(values, ", "), args...); err != nil {
			return fmt.Errorf("match resources: %w", err)
		}
	}
	return nil
}

// unlinkedStaged counts the aliases of the new staged rows of an import that
// would have no link after the commit, and the number of their rows.
func unlinkedStaged(ctx context.Context, q queryer, o observation, importID string) (aliases, rows int64, err error) {
	r, err := q.QueryContext(ctx, "SELECT alias, count(*) FROM "+o.staged+" WHERE import_id = ? AND result = 'new' GROUP BY alias", importID)
	if err != nil {
		return 0, 0, fmt.Errorf("read aliases: %w", err)
	}
	counts := map[identity.Alias]int64{}
	var list []identity.Alias
	for r.Next() {
		a := identity.Alias{Source: o.source}
		var n int64
		if err := r.Scan(&a.Name, &n); err != nil {
			_ = r.Close()
			return 0, 0, fmt.Errorf("read aliases: %w", err)
		}
		counts[a] = n
		list = append(list, a)
	}
	if err := r.Close(); err != nil {
		return 0, 0, fmt.Errorf("read aliases: %w", err)
	}
	if len(list) == 0 {
		return 0, 0, nil
	}
	x, patterns, decisions, err := matchInputs(ctx, q)
	if err != nil {
		return 0, 0, err
	}
	for _, l := range identity.MatchAll(x, list, patterns, decisions) {
		if !l.Method.Linked() {
			aliases++
			rows += counts[l.Alias]
		}
	}
	return aliases, rows, nil
}

// IdentityRow is the link of one alias that the metrics or the inventory of the workspace use.
type IdentityRow struct {
	Source            domain.AliasSource
	Alias             string
	BillingResourceID string
	Method            domain.MatchMethod
	Reason            string
	Candidates        []string
	// Observations is the number of samples or records of the alias, and Last is the time of the newest one.
	Observations int64
	Last         time.Time
}

// IdentityRows returns the links of all aliases of the source: metrics first,
// then by alias in natural order. An empty source selects both sources.
func (s *Store) IdentityRows(ctx context.Context, source domain.AliasSource) ([]IdentityRow, error) {
	rows, err := s.db.QueryContext(ctx, `WITH obs AS (
			SELECT 'metrics' AS alias_source, alias, count(*) AS n, max(ts) AS last FROM metric_sample GROUP BY alias
			UNION ALL SELECT 'inventory', alias, count(*), max(observed_at) FROM inventory_record GROUP BY alias)
		SELECT o.alias_source, o.alias, COALESCE(i.billing_resource_id, ''), COALESCE(i.match_method, 'none'),
			COALESCE(i.reason, ''), CAST(COALESCE(i.candidates, '[]') AS VARCHAR), o.n, o.last
		FROM obs o LEFT JOIN resource_identity i ON i.alias_source = o.alias_source AND i.alias = o.alias
		WHERE ? = '' OR o.alias_source = ?
		ORDER BY o.alias_source DESC, o.alias`, string(source), string(source))
	if err != nil {
		return nil, fmt.Errorf("read resource links: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []IdentityRow{}
	for rows.Next() {
		var r IdentityRow
		var src, method, candidates string
		if err := rows.Scan(&src, &r.Alias, &r.BillingResourceID, &method, &r.Reason, &candidates, &r.Observations, &r.Last); err != nil {
			return nil, fmt.Errorf("read resource links: %w", err)
		}
		r.Source, r.Method = domain.AliasSource(src), domain.MatchMethod(method)
		if err := json.Unmarshal([]byte(candidates), &r.Candidates); err != nil {
			return nil, fmt.Errorf("read resource links: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read resource links: %w", err)
	}
	slices.SortStableFunc(out, func(a, b IdentityRow) int {
		if a.Source != b.Source {
			return strings.Compare(string(b.Source), string(a.Source))
		}
		return identity.CompareNames(a.Alias, b.Alias)
	})
	return out, nil
}

// IdentityChange is a manual decision for one alias. The method automatic
// deletes the manual decision, so that the automatic methods apply again.
type IdentityChange struct {
	Source            domain.AliasSource
	Alias             string
	Method            domain.MatchMethod
	BillingResourceID string
}

// MethodAutomatic is the method of an IdentityChange that deletes a manual decision.
const MethodAutomatic domain.MatchMethod = "automatic"

// SetIdentity stores the manual decisions and links all aliases again, in one
// transaction. It returns the state of each alias before the change, in the
// same form, so that the caller can undo the change. An alias that the changes
// name two times gets its state before the first change both times.
func (s *Store) SetIdentity(ctx context.Context, changes []IdentityChange) ([]IdentityChange, error) {
	earlier := make([]IdentityChange, len(changes))
	err := s.inMatchTx(ctx, func(tx *sql.Tx) error {
		for i, c := range changes {
			if err := checkChange(ctx, tx, i+1, c); err != nil {
				return err
			}
			prev, err := decisionOf(ctx, tx, c.Source, c.Alias)
			if err != nil {
				return err
			}
			earlier[i] = prev
		}
		for _, c := range changes {
			if _, err := tx.ExecContext(ctx, "DELETE FROM resource_identity WHERE alias_source = ? AND alias = ?", string(c.Source), c.Alias); err != nil {
				return fmt.Errorf("save resource link: %w", err)
			}
			if c.Method == MethodAutomatic {
				continue
			}
			l := identity.Link{Alias: identity.Alias{Source: c.Source, Name: c.Alias}, Method: c.Method, Candidates: []string{}}
			if c.Method == domain.MatchManual {
				l.BillingResourceID = c.BillingResourceID
			} else {
				l.Reason = identity.ReasonNoneManual
			}
			if err := insertLinks(ctx, tx, []identity.Link{l}); err != nil {
				return err
			}
		}
		return rematch(ctx, tx)
	})
	if err != nil {
		return nil, err
	}
	return earlier, nil
}

// The problem types of a change that names a resource that does not exist, so a client can name the resource itself.
const (
	ProblemUnknownAlias           = "unknown-alias"
	ProblemUnknownBillingResource = "unknown-billing-resource"
)

// checkChange reports why change n of a request is not valid. Its texts name
// the change by its number and never repeat a value of the request (section 10.1).
func checkChange(ctx context.Context, q queryer, n int, c IdentityChange) error {
	o, ok := observationOf(c.Source)
	if !ok {
		return domain.Errorf(domain.KindInvalid, "Use the source metrics or inventory.", "Change %d does not have the source metrics or inventory.", n)
	}
	var found int64
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM "+o.final+" WHERE alias = ? LIMIT 1)", c.Alias).Scan(&found); err != nil {
		return fmt.Errorf("find the resource of change %d: %w", n, err)
	}
	if found == 0 {
		e := domain.Errorf(domain.KindInvalid, "Use a name from the list of resource links.", "Change %d names a resource that its source does not have.", n)
		e.Type = ProblemUnknownAlias
		return e
	}
	switch c.Method {
	case domain.MatchNoneManual, MethodAutomatic:
		return nil
	case domain.MatchManual:
	default:
		return domain.Errorf(domain.KindInvalid, "Use the method manual, none_manual, or automatic.", "Change %d does not have the method manual, none_manual, or automatic.", n)
	}
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM cost_record
		WHERE superseded_by_import IS NULL AND resource_id = ? LIMIT 1)`, c.BillingResourceID).Scan(&found)
	if err != nil {
		return fmt.Errorf("find the billing resource of change %d: %w", n, err)
	}
	if found == 0 {
		e := domain.Errorf(domain.KindInvalid, "Choose a billing resource from the list.", "Change %d names a billing resource ID that is not in the bill.", n)
		e.Type = ProblemUnknownBillingResource
		return e
	}
	return nil
}

// decisionOf returns the manual decision of an alias, or the method automatic when it has none.
func decisionOf(ctx context.Context, q queryer, source domain.AliasSource, alias string) (IdentityChange, error) {
	out := IdentityChange{Source: source, Alias: alias, Method: MethodAutomatic}
	var method, id string
	err := q.QueryRowContext(ctx, `SELECT match_method, COALESCE(billing_resource_id, '') FROM resource_identity
		WHERE alias_source = ? AND alias = ? AND match_method IN ('manual', 'none_manual')`, string(source), alias).Scan(&method, &id)
	if err == sql.ErrNoRows {
		return out, nil
	}
	if err != nil {
		return IdentityChange{}, fmt.Errorf("read the resource link of a change: %w", err)
	}
	out.Method, out.BillingResourceID = domain.MatchMethod(method), id
	return out, nil
}

// IdentityPatterns returns the identity patterns in their order.
func (s *Store) IdentityPatterns(ctx context.Context) ([]domain.IdentityPattern, error) {
	return identityPatterns(ctx, s.db)
}

func identityPatterns(ctx context.Context, q queryer) ([]domain.IdentityPattern, error) {
	var text string
	err := q.QueryRowContext(ctx, "SELECT CAST(value AS VARCHAR) FROM setting WHERE key = ?", domain.IdentityPatternsSetting).Scan(&text)
	if err == sql.ErrNoRows {
		return []domain.IdentityPattern{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read identity patterns: %w", err)
	}
	out := []domain.IdentityPattern{}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, fmt.Errorf("read identity patterns: %w", err)
	}
	return out, nil
}

// SetIdentityPatterns replaces the patterns and links all aliases again, in one transaction.
func (s *Store) SetIdentityPatterns(ctx context.Context, patterns []domain.IdentityPattern) error {
	return s.inMatchTx(ctx, func(tx *sql.Tx) error {
		stored, err := identityPatterns(ctx, tx)
		if err != nil {
			return err
		}
		if err := identity.ValidatePatterns(patterns, stored); err != nil {
			return err
		}
		if err := putSetting(ctx, tx, domain.IdentityPatternsSetting, patterns); err != nil {
			return err
		}
		return rematch(ctx, tx)
	})
}

// PreviewPattern returns the links that one pattern would make for the aliases
// of its source that have no link now, in natural order. It also counts the
// aliases that the pattern would link but that have a manual decision, which stays.
func (s *Store) PreviewPattern(ctx context.Context, p domain.IdentityPattern) ([]identity.Link, int, error) {
	if err := identity.CheckPattern(p, "The pattern"); err != nil {
		return nil, 0, err
	}
	aliases, err := readAliases(ctx, s.db, `SELECT a.alias_source, a.alias FROM (`+aliasesSQL+`) a
		JOIN resource_identity i ON i.alias_source = a.alias_source AND i.alias = a.alias
		WHERE a.alias_source = ? AND i.match_method IN ('none', 'manual', 'none_manual')`, string(p.Source))
	if err != nil {
		return nil, 0, err
	}
	out := []identity.Link{}
	if len(aliases) == 0 {
		return out, 0, nil
	}
	x, _, decisions, err := matchInputs(ctx, s.db)
	if err != nil {
		return nil, 0, err
	}
	decided := map[identity.Alias]bool{}
	for _, d := range decisions {
		decided[d.Alias] = true
	}
	kept := 0
	for _, a := range aliases {
		l := x.Match(a, []domain.IdentityPattern{p})
		switch {
		case l.Method != domain.MatchPattern:
		case decided[a]:
			kept++
		default:
			out = append(out, l)
		}
	}
	slices.SortStableFunc(out, func(a, b identity.Link) int { return identity.CompareNames(a.Name, b.Name) })
	return out, kept, nil
}

// BillingResource is a billing resource for the manual link, with its cost of the last 30 days.
type BillingResource struct {
	ID         string
	Name       string
	Service    string
	AccountID  string
	Cost30Days []domain.Money
}

// BillingResources returns the billing resource IDs whose ID or name contains
// the search text, ignoring case, and the number of all matches. The rows sort
// by the cost of the 30 days that end at the data end date, the largest first.
// Allocated cost is a share of actual cost, so the cost does not include it.
func (s *Store) BillingResources(ctx context.Context, search string, limit int) ([]BillingResource, int, error) {
	rows, err := s.db.QueryContext(ctx, `WITH r AS (
			SELECT resource_id, max(resource_name) AS name, arg_max(service_name, charge_date) AS service,
				arg_max(billing_account_id, charge_date) AS account
			FROM cost_record WHERE superseded_by_import IS NULL AND resource_id IS NOT NULL
			GROUP BY resource_id),
		c AS (SELECT resource_id, currency, SUM(effective_cost) AS cost FROM daily_cost
			WHERE resource_id IS NOT NULL AND cost_kind IN ('actual', 'estimated')
				AND charge_date > (SELECT max(charge_date) - 30 FROM daily_cost)
			GROUP BY resource_id, currency),
		m AS (SELECT r.resource_id AS id, COALESCE(r.name, '') AS name, r.service, r.account,
			CAST(to_json(list(struct_pack(currency := c.currency, amount := CAST(c.cost AS VARCHAR)) ORDER BY c.currency)
				FILTER (WHERE c.currency IS NOT NULL)) AS VARCHAR) AS costs,
			COALESCE(max(c.cost), 0) AS largest
			FROM r LEFT JOIN c ON c.resource_id = r.resource_id
			WHERE ? = '' OR contains(lower(r.resource_id), lower(?)) OR contains(lower(COALESCE(r.name, '')), lower(?))
			GROUP BY ALL)
		SELECT id, name, service, account, costs, count(*) OVER () FROM m
		ORDER BY largest DESC, id
		LIMIT ?`, search, search, search, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("read billing resources: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []BillingResource{}
	total := 0
	for rows.Next() {
		var r BillingResource
		var costs sql.NullString
		if err := rows.Scan(&r.ID, &r.Name, &r.Service, &r.AccountID, &costs, &total); err != nil {
			return nil, 0, fmt.Errorf("read billing resources: %w", err)
		}
		r.Cost30Days = []domain.Money{}
		if costs.Valid {
			var list []struct{ Currency, Amount string }
			if err := json.Unmarshal([]byte(costs.String), &list); err != nil {
				return nil, 0, fmt.Errorf("read billing resources: %w", err)
			}
			for _, c := range list {
				m, err := domain.ParseMoney(c.Amount, c.Currency)
				if err != nil {
					return nil, 0, fmt.Errorf("read billing resources: %w", err)
				}
				r.Cost30Days = append(r.Cost30Days, m)
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("read billing resources: %w", err)
	}
	return out, total, nil
}
