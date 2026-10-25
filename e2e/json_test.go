//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"testing"
)

// obj is a decoded JSON object. Its accessors panic on a wrong type, which
// fails the test with the path in the stack trace.
type obj map[string]any

func (o obj) str(key string) string { return o[key].(string) }

func (o obj) obj(key string) obj { return obj(o[key].(map[string]any)) }

func (o obj) has(key string) bool {
	_, ok := o[key]
	return ok && o[key] != nil
}

func (o obj) list(key string) []obj {
	raw, _ := o[key].([]any)
	out := make([]obj, len(raw))
	for i, v := range raw {
		out[i] = obj(v.(map[string]any))
	}
	return out
}

func (o obj) int(key string) int64 {
	n, err := o[key].(json.Number).Int64()
	if err != nil {
		panic(fmt.Sprintf("%s is not an integer: %v", key, o[key]))
	}
	return n
}

func (o obj) bool(key string) bool { return o[key].(bool) }

func decode(t *testing.T, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("the answer is not valid JSON: %v\n%s", err, data)
	}
	return v
}

func mustJSON(v any) string {
	if v == nil {
		return "(no body)"
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(data)
}

// checkNoFractionalNumbers fails on a JSON number with a fraction or an
// exponent: the API sends money, shares, and quantities as decimal strings.
func checkNoFractionalNumbers(t *testing.T, where string, v any) {
	t.Helper()
	walk(v, "$", func(path string, v any) {
		if n, ok := v.(json.Number); ok && strings.ContainsAny(n.String(), ".eE") {
			t.Errorf("%s: %s is the JSON number %s, want a decimal string", where, path, n)
		}
	})
}

func walk(v any, path string, fn func(path string, v any)) {
	fn(path, v)
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			walk(child, path+"."+k, fn)
		}
	case []any:
		for i, child := range x {
			walk(child, fmt.Sprintf("%s[%d]", path, i), fn)
		}
	}
}

var (
	decimalPattern  = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

// checkMoney checks each money object in v. The amount must be a decimal
// string. Inside a result group, the currency must be the currency of the group.
func checkMoney(t *testing.T, where string, v any) int {
	t.Helper()
	return checkMoneyIn(t, where, "$", v, "")
}

func checkMoneyIn(t *testing.T, where, path string, v any, groupCurrency string) int {
	t.Helper()
	count := 0
	switch x := v.(type) {
	case map[string]any:
		if c, ok := x["currency"].(string); ok {
			if _, isGroup := x["cost_kind"]; isGroup {
				groupCurrency = c
			}
		}
		if amount, ok := x["amount"]; ok {
			if _, hasCurrency := x["currency"]; hasCurrency {
				count++
				checkOneMoney(t, where, path, amount, x["currency"], groupCurrency)
			}
		}
		for k, child := range x {
			count += checkMoneyIn(t, where, path+"."+k, child, groupCurrency)
		}
	case []any:
		for i, child := range x {
			count += checkMoneyIn(t, where, fmt.Sprintf("%s[%d]", path, i), child, groupCurrency)
		}
	}
	return count
}

func checkOneMoney(t *testing.T, where, path string, amount, currency any, groupCurrency string) {
	t.Helper()
	s, ok := amount.(string)
	if !ok || !decimalPattern.MatchString(s) {
		t.Errorf("%s: %s.amount is %#v, want a decimal string", where, path, amount)
	}
	c, ok := currency.(string)
	if !ok || !currencyPattern.MatchString(c) {
		t.Errorf("%s: %s.currency is %#v, want an ISO 4217 code", where, path, currency)
		return
	}
	if groupCurrency != "" && c != groupCurrency {
		t.Errorf("%s: %s is in %s inside a %s group: currencies are mixed", where, path, c, groupCurrency)
	}
}

// dec reads a decimal string exactly.
func dec(t *testing.T, s string) *big.Rat {
	t.Helper()
	r, ok := new(big.Rat).SetString(s)
	if !ok || !decimalPattern.MatchString(s) {
		t.Fatalf("%q is not a decimal string", s)
	}
	return r
}

// amount reads the decimal amount of a money object.
func amount(t *testing.T, money obj) *big.Rat {
	t.Helper()
	return dec(t, money.str("amount"))
}

func sum(values ...*big.Rat) *big.Rat {
	total := new(big.Rat)
	for _, v := range values {
		total.Add(total, v)
	}
	return total
}

func sub(a, b *big.Rat) *big.Rat { return new(big.Rat).Sub(a, b) }
