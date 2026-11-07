package prometheus

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/httpclient"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// answer is the envelope of an answer of the query API.
type answer struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string          `json:"resultType"`
		Result     json.RawMessage `json:"result"`
	} `json:"data"`
}

// series is one series of a vector (Value) or of a matrix (Values). A point is [time, "value"].
type series struct {
	Metric map[string]string `json:"metric"`
	Value  []any             `json:"value"`
	Values [][]any           `json:"values"`
}

// point is one sample of a series.
type point struct {
	time  time.Time
	value string
}

// aliased is a series with its alias, with the points in time order.
type aliased struct {
	alias  string
	points []point
}

var errNotPrometheus = domain.Errorf(domain.KindUpstream, "Check that the address is the address of the Prometheus API.", "The answer is not an answer of the Prometheus API.")

// get sends one request and decodes the result. resultType is the type that the request must give, or "" for any type.
func get(ctx context.Context, cl *httpclient.Client, path string, q url.Values, resultType string) (json.RawMessage, error) {
	body, err := cl.Get(ctx, path, q)
	if err != nil {
		return nil, err
	}
	var a answer
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err := d.Decode(&a); err != nil || a.Status != "success" || (resultType != "" && a.Data.ResultType != resultType) {
		return nil, errNotPrometheus
	}
	return a.Data.Result, nil
}

// querySeries runs one query and applies the problem checks of section 5.9.6. n is the number of the query.
func querySeries(ctx context.Context, cl *httpclient.Client, path string, params url.Values, q Query, n int, resultType string) ([]aliased, error) {
	raw, err := get(ctx, cl, path, params, resultType)
	if err != nil {
		if code := httpclient.Status(err); code == http.StatusBadRequest || code == http.StatusUnprocessableEntity {
			// The error text of Prometheus can repeat the query, so the text does not show it.
			return nil, domain.Errorf(domain.KindUpstream, "Run the query in the Prometheus UI to see the error.", "Prometheus rejected query %d (%d).", n, code)
		}
		return nil, err
	}
	var ss []series
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&ss); err != nil {
		return nil, errNotPrometheus
	}
	return check(ss, q.AliasLabel, n)
}

func check(ss []series, aliasLabel string, n int) ([]aliased, error) {
	if len(ss) > maxSeries {
		return nil, domain.Errorf(domain.KindUpstream, bodyTooLargeFix, "Query %d gives more than %s series.", n, count(maxSeries))
	}
	out := make([]aliased, 0, len(ss))
	seen := map[string]int{}
	for _, s := range ss {
		alias, ok := s.Metric[aliasLabel]
		if !ok || alias == "" {
			return nil, domain.Errorf(domain.KindUpstream, "Group the query by its alias label, for example avg by (instance) (...).", "Query %d gives series with no alias label.", n)
		}
		seen[alias]++
		pts, err := points(s)
		if err != nil {
			return nil, err
		}
		out = append(out, aliased{alias: alias, points: pts})
	}
	for _, s := range out {
		if seen[s.alias] > 1 {
			return nil, domain.Errorf(domain.KindUpstream, "Group the query by its alias label only.", "Query %d gives %s series for one alias.", n, count(seen[s.alias]))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].alias < out[j].alias })
	return out, nil
}

func points(s series) ([]point, error) {
	pairs := s.Values
	if s.Value != nil {
		pairs = [][]any{s.Value}
	}
	out := make([]point, 0, len(pairs))
	for _, p := range pairs {
		if len(p) != 2 {
			return nil, errNotPrometheus
		}
		at, ok := p[0].(json.Number)
		value, isText := p[1].(string)
		if !ok || !isText {
			return nil, errNotPrometheus
		}
		t, err := unixTime(at)
		if err != nil {
			return nil, errNotPrometheus
		}
		out = append(out, point{time: t, value: value})
	}
	return out, nil
}

// unixTime reads a Prometheus time, which is seconds with up to 3 decimals.
func unixTime(n json.Number) (time.Time, error) {
	f, err := strconv.ParseFloat(n.String(), 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMilli(int64(math.Round(f * 1000))).UTC(), nil
}

// notNumber reports whether a Prometheus value is NaN, +Inf, or -Inf.
func notNumber(v string) bool {
	return v == "NaN" || v == "+Inf" || v == "-Inf" || v == "Inf"
}

func count(n int) string { return domain.Grouped(fmt.Sprint(n), "-") }
