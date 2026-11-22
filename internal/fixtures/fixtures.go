// Package fixtures loads Argo CD's own health-check test cases: every
// resource_customizations/<group>/<kind>/health_test.yaml names input objects
// and the health status the hand-written check must return for them.
package fixtures

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"sigs.k8s.io/yaml"
)

// Case is one labeled object.
type Case struct {
	Group, Kind string
	Input       string // path relative to the kind's directory
	Expected    string // health status of the hand-written check
	Obj         map[string]any
}

// Set returns "design" or "held-out". Every case of a kind lands in the same
// set, so heuristics tuned on the design set never see a held-out kind.
func (c Case) Set() string {
	if sha256.Sum256([]byte(c.Group + "/" + c.Kind))[0]%2 == 0 {
		return "design"
	}
	return "held-out"
}

type testFile struct {
	Tests []struct {
		HealthStatus struct {
			Status string `json:"status"`
		} `json:"healthStatus"`
		InputPath string `json:"inputPath"` // some files spell it inputpath; JSON matching ignores case
	} `json:"tests"`
}

// Load reads every health_test.yaml under root (a resource_customizations
// directory), sorted by group, kind and input.
func Load(root string) ([]Case, error) {
	files, err := filepath.Glob(filepath.Join(root, "*", "*", "health_test.yaml"))
	if err != nil {
		return nil, err
	}
	var out []Case
	for _, f := range files {
		dir := filepath.Dir(f)
		kind, group := filepath.Base(dir), filepath.Base(filepath.Dir(dir))
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var tf testFile
		if err := yaml.Unmarshal(raw, &tf); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		for _, t := range tf.Tests {
			in, err := os.ReadFile(filepath.Join(dir, t.InputPath))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			var obj map[string]any
			if err := yaml.Unmarshal(in, &obj); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", f, t.InputPath, err)
			}
			out = append(out, Case{Group: group, Kind: kind, Input: t.InputPath, Expected: t.HealthStatus.Status, Obj: obj})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Input < b.Input
	})
	return out, nil
}
