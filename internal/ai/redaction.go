package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Limits of the strings that go to the AI provider (section 5.8.4).
const (
	maxDataRunes = 128
	// maxTextFieldRunes is the limit of the texts that the tool writes, for example finding titles and next steps.
	maxTextFieldRunes = 400
)

// textFields hold texts that the rules write. Other strings hold data and get the shorter limit.
var textFields = map[string]bool{
	"title": true, "observation": true, "method": true, "why_it_matters": true, "label": true,
	"missing_data": true, "investigate": true, "change": true, "reason": true, "notes": true,
	// The values of evidence items, the savings formula, and the assumption texts are rule texts too.
	"value": true, "text": true,
}

// redaction applies the privacy settings to the data that goes to the AI
// provider, and changes stand-in names back to the real values (section 5.8.3).
// One question uses one redaction, so that each new ID gets one number.
type redaction struct {
	r     *redact.Redactor
	store *storage.Store
	// save is false for a preview, which stores no new pseudonyms.
	save bool
}

// newRedaction loads the identifiers that the settings do not share. It also
// loads the pseudonym map, so that stand-in names change back to real values.
func newRedaction(ctx context.Context, store *storage.Store, set AssistantSettings, save bool) (*redaction, error) {
	ids, err := store.Identifiers(ctx)
	if err != nil {
		return nil, err
	}
	if set.ShareAccountIDs {
		ids.Accounts = nil
	}
	if set.ShareResourceIDs {
		ids.Resources, ids.ResourceNames = nil, map[string]string{}
	}
	x := &redaction{r: redact.New(ids), store: store, save: save}
	if err := x.r.Assign(ctx, store, save); err != nil {
		return nil, err
	}
	return x, nil
}

// question replaces the known identifiers in the question of the user. The match ignores case.
func (x *redaction) question(ctx context.Context, q string) (string, error) {
	q = clean(q)
	x.r.ScanFold(q)
	if err := x.r.Assign(ctx, x.store, x.save); err != nil {
		return "", err
	}
	return x.r.ReplaceFold(q), nil
}

// value returns v as a JSON tree with each string cleaned of control
// characters, redacted, and cut to its limit. The replacement comes before
// the cut, so that the cut never leaves a part of a real ID.
func (x *redaction) value(ctx context.Context, v any) (any, error) { return x.tree(ctx, v, true) }

// again redacts texts that went to the model before, for example the history
// of a conversation. They have their limits already, so it does not cut them.
func (x *redaction) again(ctx context.Context, v any) (any, error) { return x.tree(ctx, v, false) }

func (x *redaction) tree(ctx context.Context, v any, cut bool) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("write evidence: %w", err)
	}
	tree, err := decodeTree(data)
	if err != nil {
		return nil, fmt.Errorf("read evidence: %w", err)
	}
	walkStrings(tree, "", func(_ string, s string) string { return x.r.Scan(clean(s)) })
	if err := x.r.Assign(ctx, x.store, x.save); err != nil {
		return nil, err
	}
	return walkStrings(tree, "", func(field, s string) string {
		s = x.r.Replace(clean(s))
		if !cut {
			return s
		}
		limit := maxDataRunes
		if textFields[field] {
			limit = maxTextFieldRunes
		}
		return cutRunes(s, limit)
	}), nil
}

// decodeTree reads JSON with exact numbers.
func decodeTree(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	err := dec.Decode(&tree)
	return tree, err
}

// reverse changes the known stand-in names in s back to the real values.
func (x *redaction) reverse(s string) string { return x.r.Reverse(s) }

// walkStrings changes each string of a JSON tree with fn. field is the name of the object field that holds the string.
func walkStrings(v any, field string, fn func(field, s string) string) any {
	switch t := v.(type) {
	case string:
		return fn(field, t)
	case []any:
		for i := range t {
			t[i] = walkStrings(t[i], field, fn)
		}
	case map[string]any:
		for k := range t {
			t[k] = walkStrings(t[k], k, fn)
		}
	}
	return v
}

// clean deletes the control and format characters of a data string.
func clean(s string) string { return redact.Clean(s) }

func cutRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}
