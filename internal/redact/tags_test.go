package redact

import (
	"reflect"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The allowlist applies to exact keys. A key or a value that contains "=" or "," never becomes another tag.
func TestFilterTags(t *testing.T) {
	tags := []domain.Tag{
		{Key: "Env", Value: "prod"}, {Key: "owner", Value: "x, team=evil"}, {Key: "team=x", Value: "SECRET"},
		{Key: "=team", Value: "SECRET2"}, {Key: "app=", Value: "SECRET3"}, {Key: "team", Value: "web, a"},
	}
	kept, dropped := FilterTags(tags, DefaultTagKeys, false)
	if want := []domain.Tag{{Key: "Env", Value: "prod"}, {Key: "team", Value: "web, a"}}; !reflect.DeepEqual(kept, want) || !dropped {
		t.Fatalf("AI: got %v, %v", kept, dropped)
	}
	hidden, _ := FilterTags(tags, DefaultTagKeys, true)
	if got := domain.TagsText(hidden); got != "Env=prod, owner=hidden, team=x=hidden, =team=hidden, app==hidden, team=web, a" {
		t.Fatalf("report: got %q", got)
	}
	if kept, dropped := FilterTags(nil, DefaultTagKeys, false); kept != nil || dropped {
		t.Fatalf("no tags: got %v, %v", kept, dropped)
	}
}
