// Command argocd-crd-health finds the custom resource kinds Argo CD has no
// health check for and writes argocd-cm entries that give each of them a
// generic, conventions-based check.
//
//	argocd-crd-health scan     [--kubeconfig f | --crds dir] [--argocd-namespace ns]
//	argocd-crd-health generate [--kubeconfig f | --crds dir] [--format patch|configmap|helm]
//	argocd-crd-health eval     --file object.yaml
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"

	"github.com/harshit3355/argocd-crd-health/internal/builtin"
	"github.com/harshit3355/argocd-crd-health/internal/health"
)

const keyPrefix = "resource.customizations.health."

type crd struct {
	Group, Kind string
	HasStatus   bool
}

func (c crd) key() string { return keyPrefix + c.Group + "_" + c.Kind }

func main() {
	if len(os.Args) < 2 || strings.HasPrefix(os.Args[1], "-") {
		fmt.Fprintln(os.Stderr, "usage: argocd-crd-health scan|generate|eval [flags]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	kubeconfig := fs.String("kubeconfig", "", "kubeconfig (default: $KUBECONFIG or ~/.kube/config)")
	crdPath := fs.String("crds", "", "read CRD manifests from this file or directory instead of a cluster")
	ns := fs.String("argocd-namespace", "argocd", "namespace of argocd-cm, to skip kinds that already have a custom check")
	format := fs.String("format", "patch", "generate: patch (for kubectl patch --type merge), configmap or helm (argo-helm values)")
	file := fs.String("file", "", "eval: object manifest")
	fs.Parse(os.Args[2:])

	var err error
	switch os.Args[1] {
	case "scan", "generate":
		err = run(os.Args[1], *kubeconfig, *crdPath, *ns, *format, os.Stdout)
	case "eval":
		err = eval(*file, os.Stdout)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(cmd, kubeconfig, crdPath, ns, format string, w io.Writer) error {
	var crds []crd
	custom := map[string]bool{}
	var err error
	if crdPath != "" {
		crds, err = crdsFromFiles(crdPath)
	} else {
		crds, custom, err = crdsFromCluster(kubeconfig, ns)
	}
	if err != nil {
		return err
	}
	sort.Slice(crds, func(i, j int) bool { return crds[i].key() < crds[j].key() })
	var todo []crd
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if cmd == "scan" {
		fmt.Fprintln(tw, "KIND\tHEALTH CHECK")
	}
	for _, c := range crds {
		var verdict string
		switch {
		case builtin.Covered(c.Group, c.Kind):
			verdict = "built into Argo CD v3.6.2"
		case custom[c.key()]:
			verdict = "custom check in argocd-cm"
		case !c.HasStatus:
			verdict = "none, and none generated: the CRD declares no status"
		default:
			verdict = "none: generate adds the generic check"
			todo = append(todo, c)
		}
		if cmd == "scan" {
			fmt.Fprintf(tw, "%s/%s\t%s\n", c.Group, c.Kind, verdict)
		}
	}
	if cmd == "scan" {
		return tw.Flush()
	}
	return write(w, todo, format, ns)
}

// write renders the entries with the script as a YAML literal block.
func write(w io.Writer, todo []crd, format, ns string) error {
	block := func(indent int) string {
		pad := strings.Repeat(" ", indent)
		var b strings.Builder
		for _, line := range strings.Split(strings.TrimRight(health.Script, "\n"), "\n") {
			if line == "" {
				b.WriteString("\n")
			} else {
				b.WriteString(pad + line + "\n")
			}
		}
		return b.String()
	}
	var b strings.Builder
	indent := 2
	switch format {
	case "patch":
		b.WriteString("data:\n")
	case "configmap":
		fmt.Fprintf(&b, "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: argocd-cm\n  namespace: %s\n  labels:\n    app.kubernetes.io/name: argocd-cm\n    app.kubernetes.io/part-of: argocd\ndata:\n", ns)
	case "helm":
		b.WriteString("configs:\n  cm:\n")
		indent = 4
	default:
		return fmt.Errorf("unknown format %q", format)
	}
	if len(todo) == 0 {
		fmt.Fprintln(os.Stderr, "every custom resource kind already has a health check")
		return nil
	}
	for _, c := range todo {
		// Argo CD runs a customization without the string library unless
		// useOpenLibs is set; its own built-in checks run with it.
		fmt.Fprintf(&b, "%sresource.customizations.useOpenLibs.%s_%s: \"true\"\n", strings.Repeat(" ", indent), c.Group, c.Kind)
		fmt.Fprintf(&b, "%s%s: |\n%s", strings.Repeat(" ", indent), c.key(), block(indent+2))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// parseCRD reads group, kind and whether any version declares a status.
func parseCRD(obj map[string]any) (crd, bool) {
	if obj["kind"] != "CustomResourceDefinition" {
		return crd{}, false
	}
	spec, _ := obj["spec"].(map[string]any)
	names, _ := spec["names"].(map[string]any)
	c := crd{}
	c.Group, _ = spec["group"].(string)
	c.Kind, _ = names["kind"].(string)
	versions, _ := spec["versions"].([]any)
	for _, v := range versions {
		vm, _ := v.(map[string]any)
		if sub, _ := vm["subresources"].(map[string]any); sub != nil && sub["status"] != nil {
			c.HasStatus = true
		}
		schemaRoot, _ := vm["schema"].(map[string]any)
		root, _ := schemaRoot["openAPIV3Schema"].(map[string]any)
		props, _ := root["properties"].(map[string]any)
		if props["status"] != nil {
			c.HasStatus = true
		}
	}
	return c, c.Group != "" && c.Kind != ""
}

func crdsFromFiles(p string) ([]crd, error) {
	var files []string
	err := filepath.WalkDir(p, func(f string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ext := strings.ToLower(filepath.Ext(f)); !d.IsDir() && (ext == ".yaml" || ext == ".yml" || ext == ".json") {
			files = append(files, f)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []crd
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		dec := utilyaml.NewYAMLOrJSONDecoder(bufio.NewReader(bytes.NewReader(raw)), 4096)
		for {
			var obj map[string]any
			if err := dec.Decode(&obj); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			if c, ok := parseCRD(obj); ok && !seen[c.key()] {
				seen[c.key()] = true
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func crdsFromCluster(kubeconfig, ns string) ([]crd, map[string]bool, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, nil).ClientConfig()
	if err != nil {
		return nil, nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	ctx := context.Background()
	list, err := dyn.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("list CRDs: %w", err)
	}
	var out []crd
	for _, item := range list.Items {
		if c, ok := parseCRD(item.Object); ok {
			out = append(out, c)
		}
	}
	custom := map[string]bool{}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	cm, err := kube.CoreV1().ConfigMaps(ns).Get(ctx, "argocd-cm", metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
	case err != nil:
		return nil, nil, fmt.Errorf("read %s/argocd-cm: %w", ns, err)
	default:
		for k := range cm.Data {
			if strings.HasPrefix(k, keyPrefix) {
				custom[k] = true
			}
		}
		// The older single-key form: resource.customizations: {group/kind: {health.lua: ...}}
		var legacy map[string]map[string]any
		if yaml.Unmarshal([]byte(cm.Data["resource.customizations"]), &legacy) == nil {
			for gk, v := range legacy {
				if _, ok := v["health.lua"]; ok {
					g, k, _ := strings.Cut(gk, "/")
					custom[keyPrefix+g+"_"+k] = true
				}
			}
		}
	}
	return out, custom, nil
}

func eval(file string, w io.Writer) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var obj map[string]any
	if err := yaml.Unmarshal(raw, &obj); err != nil {
		return err
	}
	s, err := health.Eval(health.Script, obj)
	if err != nil {
		return err
	}
	if s.Status == "" {
		s.Message = "no health: the status says nothing the generic check knows"
	}
	return json.NewEncoder(w).Encode(s)
}
