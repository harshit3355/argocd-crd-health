// Command bench scores health checks against Argo CD's own labeled fixtures:
// for every object in resource_customizations/*/*/testdata, the status the
// hand-written, per-kind check returns. It compares three ways of judging a
// custom resource Argo CD has no check for:
//
//   - none:    today's behaviour, no health at all (the app counts it as fine);
//   - kstatus: sigs.k8s.io/cli-utils kstatus, the generic logic Flux uses;
//   - generic: this repository's health.lua.
//
// Kinds are split by a SHA-256 hash of group/kind into a design set, used to
// develop health.lua, and a held-out set, used for the report.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/cli-utils/pkg/kstatus/status"

	"github.com/harshit3355/argocd-crd-health/internal/fixtures"
	"github.com/harshit3355/argocd-crd-health/internal/health"
)

const none = "(no health)"

var methods = []string{"none", "kstatus", "generic"}

func judge(method string, obj map[string]any) string {
	switch method {
	case "kstatus":
		r, err := status.Compute(&unstructured.Unstructured{Object: obj})
		if err != nil {
			return none
		}
		switch r.Status {
		case status.CurrentStatus:
			return "Healthy"
		case status.InProgressStatus, status.TerminatingStatus:
			return "Progressing"
		case status.FailedStatus:
			return "Degraded"
		case status.NotFoundStatus:
			return "Missing"
		}
		return none
	case "generic":
		s, err := health.Eval(health.Script, obj)
		if err != nil || s.Status == "" {
			return none
		}
		return s.Status
	}
	return none
}

// Score is one method on one set.
type Score struct {
	Method        string                    `json:"method"`
	Cases         int                       `json:"cases"`
	Agree         int                       `json:"agree"`
	MissedFailure int                       `json:"missed_failures"` // expected Degraded, judged Healthy or no health
	HiddenWait    int                       `json:"hidden_waits"`    // expected Progressing, judged Healthy or no health
	FalseAlarm    int                       `json:"false_alarms"`    // expected Healthy, judged Degraded or Progressing
	Confusion     map[string]map[string]int `json:"confusion"`       // expected -> judged -> count
}

func score(method string, cases []fixtures.Case) Score {
	s := Score{Method: method, Cases: len(cases), Confusion: map[string]map[string]int{}}
	for _, c := range cases {
		got := judge(method, c.Obj)
		if s.Confusion[c.Expected] == nil {
			s.Confusion[c.Expected] = map[string]int{}
		}
		s.Confusion[c.Expected][got]++
		quiet := got == "Healthy" || got == none
		switch {
		case got == c.Expected:
			s.Agree++
		case c.Expected == "Degraded" && quiet:
			s.MissedFailure++
		case c.Expected == "Progressing" && quiet:
			s.HiddenWait++
		case c.Expected == "Healthy" && (got == "Degraded" || got == "Progressing"):
			s.FalseAlarm++
		}
	}
	return s
}

func main() {
	root := flag.String("fixtures", "", "Argo CD resource_customizations directory (v3.6.2)")
	only := flag.String("set", "held-out", "design, held-out or all")
	misses := flag.Bool("misses", false, "print the generic check's disagreements (design set only)")
	out := flag.String("out", "reports", "report directory (with -set held-out)")
	flag.Parse()

	all, err := fixtures.Load(*root)
	if err != nil {
		log.Fatal(err)
	}
	var cases []fixtures.Case
	kinds := map[string]bool{}
	for _, c := range all {
		if *only == "all" || c.Set() == *only {
			cases = append(cases, c)
			kinds[c.Group+"/"+c.Kind] = true
		}
	}
	log.Printf("%s set: %d cases from %d kinds (of %d cases in all)", *only, len(cases), len(kinds), len(all))

	if *misses {
		if *only != "design" {
			log.Fatal("-misses is for the design set only")
		}
		for _, c := range cases {
			if got := judge("generic", c.Obj); got != c.Expected {
				fmt.Printf("%-28s %s/%s %s\n", c.Expected+"->"+got, c.Group, c.Kind, c.Input)
			}
		}
	}

	var scores []Score
	for _, m := range methods {
		s := score(m, cases)
		scores = append(scores, s)
		log.Printf("%-8s agree %4d/%d (%.1f%%)  missed failures %d  hidden waits %d  false alarms %d",
			m, s.Agree, s.Cases, 100*float64(s.Agree)/float64(s.Cases), s.MissedFailure, s.HiddenWait, s.FalseAlarm)
	}
	if *only != "held-out" {
		return
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	js, _ := json.MarshalIndent(map[string]any{"argo_cd": "v3.6.2", "set": *only, "kinds": len(kinds), "scores": scores}, "", "  ")
	must(os.WriteFile(filepath.Join(*out, "benchmark.json"), append(js, '\n'), 0o644))
	must(os.WriteFile(filepath.Join(*out, "benchmark.md"), []byte(markdown(scores, len(kinds))), 0o644))
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func markdown(scores []Score, kinds int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Held-out set: %d cases from %d kinds (Argo CD v3.6.2 fixtures)\n\n", scores[0].Cases, kinds)
	b.WriteString("| method | agrees with the hand-written check | missed failures (Degraded judged Healthy or no health) | hidden waits (Progressing judged Healthy or no health) | false alarms (Healthy judged Degraded or Progressing) |\n|---|---:|---:|---:|---:|\n")
	for _, s := range scores {
		fmt.Fprintf(&b, "| %s | %d / %d (%.1f%%) | %d | %d | %d |\n", s.Method, s.Agree, s.Cases, 100*float64(s.Agree)/float64(s.Cases), s.MissedFailure, s.HiddenWait, s.FalseAlarm)
	}
	for _, s := range scores {
		fmt.Fprintf(&b, "\n### %s: expected (rows) vs judged (columns)\n\n", s.Method)
		var cols []string
		seen := map[string]bool{}
		var rows []string
		for exp, m := range s.Confusion {
			rows = append(rows, exp)
			for got := range m {
				if !seen[got] {
					seen[got] = true
					cols = append(cols, got)
				}
			}
		}
		sort.Strings(rows)
		sort.Strings(cols)
		b.WriteString("| expected | " + strings.Join(cols, " | ") + " |\n|---|" + strings.Repeat("---:|", len(cols)) + "\n")
		for _, r := range rows {
			b.WriteString("| " + r)
			for _, c := range cols {
				fmt.Fprintf(&b, " | %d", s.Confusion[r][c])
			}
			b.WriteString(" |\n")
		}
	}
	return b.String()
}
