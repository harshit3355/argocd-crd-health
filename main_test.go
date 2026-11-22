package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const crds = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: widgets.e2e.example.com}
spec:
  group: e2e.example.com
  names: {kind: Widget, plural: widgets}
  scope: Namespaced
  versions:
  - name: v1
    served: true
    storage: true
    subresources: {status: {}}
    schema: {openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}}
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: settings.e2e.example.com}
spec:
  group: e2e.example.com
  names: {kind: Setting, plural: settings}
  scope: Namespaced
  versions:
  - {name: v1, served: true, storage: true, schema: {openAPIV3Schema: {type: object, properties: {spec: {type: object}}}}}
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: buckets.s3.aws.crossplane.io}
spec:
  group: s3.aws.crossplane.io
  names: {kind: Bucket, plural: buckets}
  scope: Cluster
  versions:
  - {name: v1, served: true, storage: true, subresources: {status: {}}, schema: {openAPIV3Schema: {type: object}}}
`

func TestGenerateOnlyUncoveredKindsWithStatus(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "crds.yaml"), []byte(crds), 0o644); err != nil {
		t.Fatal(err)
	}
	var scan strings.Builder
	if err := run("scan", "", dir, "argocd", "patch", &scan); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"s3.aws.crossplane.io/Bucket  built into Argo CD v3.6.2",
		"e2e.example.com/Setting      none, and none generated",
		"e2e.example.com/Widget       none: generate adds",
	} {
		if !strings.Contains(scan.String(), want) {
			t.Errorf("scan output lacks %q:\n%s", want, scan.String())
		}
	}

	var gen strings.Builder
	if err := run("generate", "", dir, "argocd", "patch", &gen); err != nil {
		t.Fatal(err)
	}
	var patch struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal([]byte(gen.String()), &patch); err != nil {
		t.Fatalf("generated patch is not YAML: %v\n%s", err, gen.String())
	}
	if len(patch.Data) != 2 || !strings.Contains(patch.Data["resource.customizations.health.e2e.example.com_Widget"], "return nil") ||
		patch.Data["resource.customizations.useOpenLibs.e2e.example.com_Widget"] != "true" {
		t.Errorf("want exactly the Widget script and its useOpenLibs entry, got keys %v", keys(patch.Data))
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
