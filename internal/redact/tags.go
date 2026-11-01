package redact

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// DefaultTagKeys is the tag allowlist of a new workspace (section 5.8.1).
var DefaultTagKeys = []string{"env", "environment", "team", "project", "app", "application"}

// TagsLabel is the label of the evidence item in which the optimization rules list the tags of a resource as
// "key=value, key=value".
const TagsLabel = "Tags"

// HiddenTagValue replaces the value of a tag whose key is not on the allowlist in a redacted report (section 5.7).
const HiddenTagValue = "hidden"

// TagKeys returns the tag allowlist: the setting tag_keys of the AI settings, or the default list.
func TagKeys(ctx context.Context, store *storage.Store) ([]string, error) {
	values, err := store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	var set struct {
		TagKeys *[]string `json:"tag_keys"`
	}
	if raw, ok := values["ai"]; ok {
		if err := json.Unmarshal(raw, &set); err != nil {
			return nil, fmt.Errorf("read setting ai: %w", err)
		}
	}
	if set.TagKeys == nil {
		return slices.Clone(DefaultTagKeys), nil
	}
	return *set.TagKeys, nil
}

// TagShared reports whether a tag key is on the allowlist. The comparison ignores case.
func TagShared(keys []string, key string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return strings.EqualFold(k, key) })
}

// FilterTags applies the allowlist to the tags of a resource. The key of a tag must be equal to a key of the list,
// ignoring case. With hide, a tag that is not shared keeps its key and gets HiddenTagValue, as in a redacted report.
// Without hide, it goes, and dropped is true, as for the AI provider, which never gets such a key.
func FilterTags(tags []domain.Tag, keys []string, hide bool) (out []domain.Tag, dropped bool) {
	for _, t := range tags {
		switch {
		case TagShared(keys, t.Key):
			out = append(out, t)
		case hide:
			out = append(out, domain.Tag{Key: t.Key, Value: HiddenTagValue})
		default:
			dropped = true
		}
	}
	return out, dropped
}
