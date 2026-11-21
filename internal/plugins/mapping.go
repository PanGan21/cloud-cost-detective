package plugins

import (
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// checkProfile parses the profile of a mapping plugin with the parser of exported profiles (section 5.11.3).
func checkProfile(p *Plugin) []Problem {
	data, err := yaml.Marshal(&p.Manifest.Profile)
	if err == nil {
		p.Profile, err = mappings.Parse(data)
	}
	if err != nil {
		return []Problem{{Text: "profile: " + strings.TrimSuffix(err.Error(), ".") + ".", Fix: "Correct the profile in plugin.yaml."}}
	}
	return nil
}

// checkProfileNames makes each valid mapping plugin whose profile name is a built-in profile name, a name of
// taken, or the name of a plugin profile before it, not valid. The comparison ignores case. The plugins sort by
// name, so the first plugin keeps the name.
func checkProfileNames(plugins []Plugin, taken []string) error {
	builtIns, err := mappings.BuiltIns()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, b := range builtIns {
		used[strings.ToLower(b.Profile.Name)] = true
	}
	for _, n := range taken {
		used[strings.ToLower(n)] = true
	}
	for i := range plugins {
		p := &plugins[i]
		if !p.Valid() || p.Manifest.Type != TypeMapping {
			continue
		}
		key := strings.ToLower(p.Profile.Name)
		if used[key] {
			p.Problems = []Problem{profileNameTaken(p.Profile.Name)}
			p.Hash = ""
			continue
		}
		used[key] = true
	}
	return nil
}

func profileNameTaken(name string) Problem {
	return Problem{Text: "A mapping profile with the name " + name + " exists.", Fix: "Use another name in profile.name."}
}
