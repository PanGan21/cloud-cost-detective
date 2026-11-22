package analytics

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// CheckPeriods finds a period in the JSON body of an analytics request that ends before it starts, for example
// {"period": {"from": "2026-10-31", "to": "2026-10-01"}}. The decode of domain.Period refuses such a period with a
// text that is not for the user, so the API and the WASM rules call this check first. A body that is not valid JSON
// gives nil, because the decode then gives its own error.
func CheckPeriods(body []byte) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	if path, ok := reversedPeriod(v, ""); ok {
		return domain.Errorf(domain.KindInvalid, "Use a "+path+".to on or after "+path+".from.",
			"%s.to must not be before %s.from.", path, path)
	}
	return nil
}

// reversedPeriod returns the key path of the first object with the dates "from" and "to" in the wrong order.
func reversedPeriod(v any, path string) (string, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	if from, to, ok := dates(obj); ok && from.Compare(to) > 0 && path != "" {
		return path, true
	}
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		sub := k
		if path != "" {
			sub = path + "." + k
		}
		if p, ok := reversedPeriod(obj[k], sub); ok {
			return p, true
		}
	}
	return "", false
}

func dates(obj map[string]any) (domain.Date, domain.Date, bool) {
	from, ok1 := obj["from"].(string)
	to, ok2 := obj["to"].(string)
	if !ok1 || !ok2 {
		return domain.Date{}, domain.Date{}, false
	}
	f, err1 := domain.ParseDate(from)
	t, err2 := domain.ParseDate(to)
	return f, t, err1 == nil && err2 == nil
}
