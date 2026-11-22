// Package builtin knows which custom resource kinds Argo CD v3.6.2 already
// judges: a health.lua under resource_customizations (zz_generated.go, where
// '_' is a wildcard, as in Argo CD) or a check compiled into gitops-engine.
package builtin

import (
	"path"
	"strings"
)

// goChecks are the custom resource kinds with a health check in Go
// (gitops-engine pkg/health GetHealthCheckFunc); the rest of its list is core
// Kubernetes kinds, which are never CRDs.
var goChecks = []string{"argoproj.io/Workflow"}

// Covered reports whether Argo CD has a built-in health check for group/kind.
func Covered(group, kind string) bool {
	for _, c := range goChecks {
		if c == group+"/"+kind {
			return true
		}
	}
	for _, c := range luaChecks {
		g, k, _ := strings.Cut(c, "/")
		gm, _ := path.Match(strings.ReplaceAll(g, "_", "*"), group)
		km, _ := path.Match(strings.ReplaceAll(k, "_", "*"), kind)
		if gm && km {
			return true
		}
	}
	return false
}
