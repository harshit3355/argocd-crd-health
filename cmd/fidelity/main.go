// Command fidelity checks that the benchmark's verdicts are Argo CD's: for
// every fixture it writes the generated argocd-cm entries for the object's
// kind and asks the real argocd binary
// (argocd admin settings resource-overrides health), then compares the answer
// with health.Eval. Objects are passed without metadata.deletionTimestamp,
// because Argo CD reports every object being deleted as Progressing whatever
// its check says.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/harshit3355/argocd-crd-health/internal/fixtures"
	"github.com/harshit3355/argocd-crd-health/internal/health"
)

func main() {
	root := flag.String("fixtures", "", "Argo CD resource_customizations directory")
	argocd := flag.String("argocd", "argocd", "argocd binary of the same Argo CD version")
	only := flag.String("set", "held-out", "design, held-out or all")
	flag.Parse()

	all, err := fixtures.Load(*root)
	if err != nil {
		log.Fatal(err)
	}
	script := "    " + strings.ReplaceAll(strings.TrimRight(health.Script, "\n"), "\n", "\n    ") + "\n"
	tmp, err := os.MkdirTemp("", "fidelity")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(tmp)

	type job struct {
		i int
		c fixtures.Case
	}
	jobs := make(chan job)
	var mu sync.Mutex
	var checked, differ int
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				obj := j.c.Obj
				if md, ok := obj["metadata"].(map[string]any); ok {
					delete(md, "deletionTimestamp")
				}
				apiVersion, _ := obj["apiVersion"].(string)
				kind, _ := obj["kind"].(string)
				group := ""
				if g, _, ok := strings.Cut(apiVersion, "/"); ok {
					group = g
				}
				gk := group + "_" + kind
				objFile := filepath.Join(tmp, fmt.Sprintf("obj-%d.json", j.i))
				cmFile := filepath.Join(tmp, fmt.Sprintf("cm-%d.yaml", j.i))
				raw, _ := json.Marshal(obj)
				cm := "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: argocd-cm}\ndata:\n" +
					"  resource.customizations.useOpenLibs." + gk + ": \"true\"\n" +
					"  resource.customizations.health." + gk + ": |\n" + script
				if os.WriteFile(objFile, raw, 0o644) != nil || os.WriteFile(cmFile, []byte(cm), 0o644) != nil {
					log.Fatal("write temp files")
				}
				out, err := exec.Command(*argocd, "admin", "settings", "resource-overrides", "health", objFile, "--argocd-cm-path", cmFile).Output()
				real := ""
				for _, line := range strings.Split(string(out), "\n") {
					if s, ok := strings.CutPrefix(line, "STATUS: "); ok {
						real = strings.TrimSpace(s)
					}
				}
				if err != nil {
					real = "error: " + err.Error()
				}
				ours, err := health.Eval(health.Script, obj)
				if err != nil {
					ours.Status = "error: " + err.Error()
				}
				mu.Lock()
				checked++
				if real != ours.Status {
					differ++
					if differ <= 10 {
						fmt.Printf("differ: %s/%s %s: argocd %q, health.Eval %q\n", j.c.Group, j.c.Kind, j.c.Input, real, ours.Status)
					}
				}
				mu.Unlock()
			}
		}()
	}
	n := 0
	for _, c := range all {
		if *only == "all" || c.Set() == *only {
			jobs <- job{n, c}
			n++
		}
	}
	close(jobs)
	wg.Wait()
	fmt.Printf("%s set: %d fixtures, %d differ between argocd and health.Eval\n", *only, checked, differ)
	if differ > 0 {
		os.Exit(1)
	}
}
