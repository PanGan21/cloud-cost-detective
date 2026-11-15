package azurecostapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/azurecli"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/retry"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// apiVersion is the api-version of each query.
const apiVersion = "2026-06-01"

// queryPath is the end of the path of the Query API after the scope.
const queryPath = "/providers/Microsoft.CostManagement/query"

// Types of a query.
const (
	actualCost    = "ActualCost"
	amortizedCost = "AmortizedCost"
)

const (
	maxRequests = 20
	maxTries    = 3
	maxWait     = 60 * time.Second
	maxBody     = 16 << 10
)

// retryHeaders are the headers of a 429 answer with the seconds to wait (section 5.12.11). The wait is the longest.
var retryHeaders = []string{
	"x-ms-ratelimit-microsoft.costmanagement-qpu-retry-after",
	"x-ms-ratelimit-microsoft.costmanagement-entity-retry-after",
	"x-ms-ratelimit-microsoft.costmanagement-tenant-retry-after",
	"Retry-After",
}

var (
	errRequestLimit = errors.New("the fetch sent the most requests")
	errThrottled    = domain.Errorf(domain.KindUpstream, "Fetch again in one hour.", "Azure limits the cost queries of this scope.")
	errNotQuery     = domain.Errorf(domain.KindUpstream, "Report this problem.", "The answer is not an answer of the Cost Management Query API.")
)

// body is the fixed shape of a query (section 5.12.11). Only type, timePeriod, and the aggregated column change.
type body struct {
	Type       string     `json:"type"`
	Timeframe  string     `json:"timeframe"`
	TimePeriod timePeriod `json:"timePeriod"`
	Dataset    dataset    `json:"dataset"`
}

type timePeriod struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type dataset struct {
	Granularity string                 `json:"granularity"`
	Aggregation map[string]aggregation `json:"aggregation"`
	Grouping    []grouping             `json:"grouping"`
}

type aggregation struct {
	Name     string `json:"name"`
	Function string `json:"function"`
}

type grouping struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

var fixedGrouping = []grouping{{Type: "Dimension", Name: "ServiceName"}, {Type: "Dimension", Name: "SubscriptionId"}}

// newBody is the query of one type for the days [from, to). to is after from.
func newBody(queryType, column string, from, to time.Time) body {
	return body{
		Type: queryType, Timeframe: "Custom",
		TimePeriod: timePeriod{From: from.UTC().Format(time.RFC3339), To: to.Add(-time.Second).UTC().Format(time.RFC3339)},
		Dataset: dataset{
			Granularity: "Daily",
			Aggregation: map[string]aggregation{"totalCost": {Name: column, Function: "Sum"}},
			Grouping:    fixedGrouping,
		},
	}
}

// client sends the queries of one connection.
type client struct {
	base    url.URL // the scheme and the host of Azure Resource Manager
	scope   billingScope
	tokens  *azurecli.Source
	http    *http.Client
	waits   []time.Duration // the waits before the second and the third try, without a header
	sleep   func(ctx context.Context, d time.Duration) error
	timeout time.Duration
	tries   int
	// sent counts the requests of the fetch. limit is the most requests.
	sent, limit int
}

// answer is the answer of the Query API.
type answer struct {
	Properties struct {
		NextLink *string `json:"nextLink"`
		Columns  []struct {
			Name string `json:"name"`
		} `json:"columns"`
		Rows [][]any `json:"rows"`
	} `json:"properties"`
}

// row is one row of a query: the amount of one day, service, and subscription.
type row struct {
	day                          time.Time
	service, subscription, money string
	amount                       string
}

// query sends the query of one type for the days [from, to) and reads all pages.
func (c *client) query(ctx context.Context, queryType string, from, to time.Time) ([]row, error) {
	b, err := json.Marshal(newBody(queryType, c.scope.costColumn(), from, to))
	if err != nil {
		return nil, err
	}
	var out []row
	skiptoken := ""
	for {
		page, err := c.send(ctx, b, skiptoken)
		if err != nil {
			return nil, err
		}
		rows, err := c.rows(page)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		next := page.Properties.NextLink
		if next == nil || *next == "" {
			return out, nil
		}
		if skiptoken, err = skipToken(*next); err != nil {
			return nil, err
		}
	}
}

// skipToken reads only the value of $skiptoken from nextLink. The connector makes the next URL itself.
func skipToken(next string) (string, error) {
	u, err := url.Parse(next)
	if err != nil {
		return "", errNotQuery
	}
	token := u.Query().Get("$skiptoken")
	if token == "" {
		return "", errNotQuery
	}
	return token, nil
}

// send sends one page with the retries of section 5.12.11 and decodes the answer.
func (c *client) send(ctx context.Context, b []byte, skiptoken string) (answer, error) {
	for try := 1; ; try++ {
		if c.sent >= c.limit {
			return answer{}, errRequestLimit
		}
		c.sent++
		a, wait, err := c.try(ctx, b, skiptoken)
		if err == nil {
			return a, nil
		}
		if wait < 0 || try >= c.tries {
			return answer{}, c.final(ctx, err)
		}
		if wait == 0 {
			wait = c.waits[min(try-1, len(c.waits)-1)]
		}
		if err := c.sleep(ctx, wait); err != nil {
			return answer{}, err
		}
	}
}

// statusError is an answer with a status that is not 2xx. wait is the wait of the retry headers of a 429 answer.
type statusError struct {
	code int
}

func (e *statusError) Error() string { return fmt.Sprintf("Azure answered with the status %d", e.code) }

// try sends one request. wait is -1 when a new try cannot help, 0 for the default wait, else the wait of the headers.
func (c *client) try(ctx context.Context, b []byte, skiptoken string) (answer, time.Duration, error) {
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return answer{}, -1, cliError(err)
	}
	tctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	res, err := c.postQuery(tctx, b, skiptoken, token)
	if err != nil {
		if errors.Is(err, connectors.ErrBlocked) || ctx.Err() != nil || retry.CertificateError(err) {
			return answer{}, -1, err
		}
		if tctx.Err() != nil {
			return answer{}, 0, retry.ErrTimeout
		}
		return answer{}, 0, err
	}
	defer res.Body.Close()
	switch code := res.StatusCode; {
	case code == http.StatusTooManyRequests:
		return answer{}, retryWait(res.Header), &statusError{code: code}
	case code >= 500:
		return answer{}, 0, &statusError{code: code}
	case code < 200 || code > 299:
		return answer{}, -1, &statusError{code: code}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, retry.MaxBody+1))
	switch {
	case tctx.Err() != nil && ctx.Err() == nil:
		return answer{}, 0, retry.ErrTimeout
	case err != nil:
		return answer{}, 0, err
	case len(data) > retry.MaxBody:
		return answer{}, -1, retry.ErrTooLarge
	}
	var a answer
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&a); err != nil {
		return answer{}, -1, errNotQuery
	}
	return a, 0, nil
}

// postQuery is the only POST request of the package. The guard permits only the fixed body of a query.
func (c *client) postQuery(ctx context.Context, b []byte, skiptoken, token string) (*http.Response, error) {
	u := c.base
	u.Path = c.scope.path + queryPath
	q := url.Values{"api-version": {apiVersion}}
	if skiptoken != "" {
		q.Set("$skiptoken", skiptoken)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(b))
	if err != nil {
		return nil, domain.Errorf(domain.KindInvalid, "Check the billing scope.", "The billing scope does not make a valid address.")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return c.http.Do(req)
}

// retryWait is the longest wait of the retry headers, at most 60 seconds. 0 means no header.
func retryWait(h http.Header) time.Duration {
	var wait time.Duration
	for _, name := range retryHeaders {
		s, err := strconv.Atoi(strings.TrimSpace(h.Get(name)))
		if err == nil && s > 0 {
			wait = max(wait, time.Duration(s)*time.Second)
		}
	}
	return min(wait, maxWait)
}

// final changes the error of the last try into a text for the user. The text never has the URL or the body.
func (c *client) final(ctx context.Context, err error) error {
	var s *statusError
	var d *domain.Error
	host := c.base.Host
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &d) && connectors.IsTransient(err):
		return connectors.Transient(d)
	case errors.As(err, &d):
		return d
	case errors.As(err, &s):
		return statusFailure(s.code)
	case errors.Is(err, connectors.ErrBlocked):
		return connectors.BlockedError(name)
	case errors.Is(err, retry.ErrTooLarge):
		return domain.Errorf(domain.KindUpstream, "Report this problem.", "Azure sent more than 100 MB in one answer.")
	case errors.Is(err, retry.ErrTimeout):
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "%s did not answer in 30 seconds.", host))
	case retry.CertificateError(err):
		return domain.Errorf(domain.KindUpstream, "Check the network of this computer. A proxy or a firewall can change the certificate.", "The certificate of %s is not trusted.", c.base.Hostname())
	}
	return connectors.Transient(domain.Errorf(domain.KindUpstream, "Check the network of this computer. Then test again.", "Nothing answers at %s.", host))
}

func statusFailure(code int) error {
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return domain.Errorf(domain.KindUpstream, FixRole, "Azure refused the cost query (%d).", code)
	case code == http.StatusTooManyRequests:
		return connectors.Transient(errThrottled)
	case code >= 500:
		return connectors.Transient(domain.Errorf(domain.KindUpstream, "Try again later.", "Azure had an error (%d).", code))
	}
	return domain.Errorf(domain.KindUpstream, "Report this problem.", "Azure rejected the cost query (%d).", code)
}

// cliError is the error of the Azure CLI sign-in (section 5.12.6, test step 2).
func cliError(err error) error {
	switch {
	case errors.Is(err, azurecli.ErrNotInstalled):
		return domain.Errorf(domain.KindUpstream, "Add the folder of az to PATH in the cron job. Then test again.", "The tool cannot find the az command in PATH.")
	case errors.Is(err, azurecli.ErrNoToken):
		return domain.Errorf(domain.KindUpstream, "Run az login. Then test again.", "The Azure CLI did not give a token.")
	}
	return err
}

// rows reads the rows of a page. It finds each value by the name of its column.
func (c *client) rows(a answer) ([]row, error) {
	index := map[string]int{}
	for i, col := range a.Properties.Columns {
		index[col.Name] = i
	}
	cols := []string{c.scope.costColumn(), "UsageDate", "ServiceName", "SubscriptionId", "Currency"}
	for _, name := range cols {
		if _, ok := index[name]; !ok {
			return nil, errNotQuery
		}
	}
	out := make([]row, 0, len(a.Properties.Rows))
	for _, values := range a.Properties.Rows {
		get := func(name string) (any, bool) {
			i := index[name]
			if i >= len(values) {
				return nil, false
			}
			return values[i], true
		}
		amount, ok1 := get(cols[0])
		date, ok2 := get("UsageDate")
		service, _ := get("ServiceName")
		subscription, _ := get("SubscriptionId")
		currency, ok3 := get("Currency")
		n, isNumber := amount.(json.Number)
		day, dayOK := usageDate(date)
		money, isText := currency.(string)
		if !ok1 || !ok2 || !ok3 || !isNumber || !dayOK || !isText {
			return nil, errNotQuery
		}
		text, err := plain(n)
		if err != nil {
			return nil, err
		}
		out = append(out, row{day: day, service: str(service), subscription: str(subscription), money: money, amount: text})
	}
	return out, nil
}

// usageDate reads UsageDate, a number such as 20260901.
func usageDate(v any) (time.Time, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse("20060102", n.String())
	return t, err == nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// FixRole is the fix of a refused cost query. The CLI changes it into a command (section 9).
const FixRole = "Give your account a reader role on this billing scope. Select Show the policy, then give the role of your agreement."
