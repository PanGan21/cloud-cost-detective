package ingest

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// emptyTagValue is the stored form of a tag with an empty value (section 5.1.5).
const emptyTagValue = "(empty)"

// tagColumnPrefix starts each source column that holds one tag, for example
// "tag:env", unless the mapping sets another prefix for Tags.
const tagColumnPrefix = "tag:"

// tagPrefixOf returns the prefix of the columns that hold one tag each.
// Spaces around the prefix of the mapping do not count.
func tagPrefixOf(m domain.Mapping) string {
	for _, f := range m.Fields {
		if p := strings.TrimSpace(f.ColumnPrefix); f.Field == domain.FieldTags && p != "" {
			return p
		}
	}
	return tagColumnPrefix
}

// rawTag is one tag as the source has it.
type rawTag struct {
	key, value string
}

// parseTagText reads a JSON object or "key=value;key=value" text.
func parseTagText(text string) ([]rawTag, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	if strings.HasPrefix(text, "{") {
		return parseTagJSON(text)
	}
	var out []rawTag
	for _, pair := range strings.Split(text, ";") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			return nil, errors.New("a tag has no \"=\": use key=value;key=value or a JSON object")
		}
		out = append(out, rawTag{k, v})
	}
	return out, nil
}

func parseTagJSON(text string) ([]rawTag, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	var out []rawTag
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, rawTag{key, jsonText(v)})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("the tags have text after the JSON object")
	}
	return out, nil
}

// jsonText returns a JSON string as its text, null as empty, and other values as JSON.
func jsonText(v json.RawMessage) string {
	var s string
	if err := json.Unmarshal(v, &s); err == nil {
		return s
	}
	if string(v) == "null" {
		return ""
	}
	return string(v)
}

// normalizeTags applies the rules of section 5.1.5. raw keeps the source
// keys and values. merged is true when two source keys became one key.
func normalizeTags(tags []rawTag, aliases map[string]string) (normalized, raw map[string]string, merged bool, err error) {
	normalized = make(map[string]string, len(tags))
	raw = make(map[string]string, len(tags))
	from := make(map[string]string, len(tags))
	for _, t := range tags {
		key := normalizeTagKey(t.key, aliases)
		if key == "" {
			return nil, nil, false, errors.New("a tag has an empty key")
		}
		value := strings.TrimSpace(t.value)
		if value == "" {
			value = emptyTagValue
		}
		if earlier, ok := from[key]; ok && earlier != t.key {
			merged = true
		}
		from[key] = t.key
		normalized[key] = value
		raw[t.key] = t.value
	}
	return normalized, raw, merged, nil
}

// normalizeAliases returns the tag key aliases of a mapping with normalized keys and targets.
func normalizeAliases(aliases map[string]string) map[string]string {
	out := make(map[string]string, len(aliases))
	for alias, target := range aliases {
		out[normalizeTagKey(alias, nil)] = normalizeTagKey(target, nil)
	}
	return out
}

// normalizeTagKey trims and lowercases a key, deletes the prefix "user:", and
// applies the normalized aliases.
func normalizeTagKey(key string, aliases map[string]string) string {
	k := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(key)), "user:")
	if target, ok := aliases[k]; ok {
		return target
	}
	return k
}
