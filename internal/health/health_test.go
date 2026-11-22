package health

import (
	"testing"

	"sigs.k8s.io/yaml"
)

func TestConventions(t *testing.T) {
	cases := []struct{ name, obj, want string }{
		{"no status yet", `metadata: {generation: 1}`, "Progressing"},
		{"empty status", `status: {}`, "Progressing"},
		{"empty conditions", `status: {conditions: [], id: 7}`, "Progressing"},
		{"spec not observed", `{metadata: {generation: 3}, status: {observedGeneration: 2, conditions: [{type: Ready, status: "True"}]}}`, "Progressing"},
		{"string observedGeneration is ignored", `{metadata: {generation: 3}, status: {observedGeneration: abc123, conditions: [{type: Ready, status: "True"}]}}`, "Healthy"},
		{"ready", `status: {conditions: [{type: Ready, status: "True"}]}`, "Healthy"},
		{"ready but stale", `{metadata: {generation: 2}, status: {conditions: [{type: Ready, status: "True", observedGeneration: 1}]}}`, "Progressing"},
		{"not ready, waiting", `status: {conditions: [{type: Ready, status: "False", reason: Provisioning}]}`, "Progressing"},
		{"not ready, failed", `status: {conditions: [{type: Ready, status: "False", reason: ReconcileFailed}]}`, "Degraded"},
		{"severity error", `status: {conditions: [{type: Ready, status: "False", severity: Error}]}`, "Degraded"},
		{"stalled", `status: {conditions: [{type: Ready, status: "False"}, {type: Stalled, status: "True", message: stuck}]}`, "Degraded"},
		{"negative type NotReady", `status: {conditions: [{type: NotReady, status: "True"}]}`, "Degraded"},
		{"reconciling", `status: {conditions: [{type: Ready, status: "True"}, {type: Reconciling, status: "True"}]}`, "Progressing"},
		{"Progressing=True is not busy", `status: {conditions: [{type: Available, status: "True"}, {type: Progressing, status: "True"}]}`, "Healthy"},
		{"other positive types all true", `status: {conditions: [{type: Accepted, status: "True"}, {type: Programmed, status: "True"}]}`, "Healthy"},
		{"other positive type false", `status: {conditions: [{type: Accepted, status: "True"}, {type: Programmed, status: "False", reason: Pending}]}`, "Progressing"},
		{"gateway parent rejected", `status: {parents: [{conditions: [{type: Accepted, status: "True"}]}, {conditions: [{type: Accepted, status: "False", reason: Invalid}]}]}`, "Degraded"},
		{"suspended by spec", `{spec: {suspend: true}, status: {conditions: [{type: Ready, status: "True"}]}}`, "Suspended"},
		{"health field", `status: {health: red}`, "Degraded"},
		{"phase", `status: {phase: Running}`, "Healthy"},
		{"replicas", `status: {replicas: 3, readyReplicas: 1}`, "Progressing"},
		{"nothing known", `status: {url: "http://x", version: 2}`, ""},
	}
	for _, c := range cases {
		var obj map[string]any
		if err := yaml.Unmarshal([]byte(c.obj), &obj); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := Eval(Script, obj)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got.Status != c.want {
			t.Errorf("%s: got %q (%s), want %q", c.name, got.Status, got.Message, c.want)
		}
	}
}
