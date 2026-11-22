// Package health holds the generic health script and runs it the way Argo
// CD's Lua VM does for a customization with useOpenLibs set (as Argo CD's
// built-in checks have): gopher-lua with the standard libraries, the object as
// the global obj, and a nil return meaning "no health". Without useOpenLibs,
// Argo CD opens only package, base, table and a safe os, and the script's
// string calls would fail, so generate always writes useOpenLibs.
package health

import (
	_ "embed"
	"encoding/json"
	"fmt"

	lua "github.com/yuin/gopher-lua"
	luajson "layeh.com/gopher-json"
)

// Script is the generic health check written into argocd-cm.
//
//go:embed health.lua
var Script string

// Status is a health verdict. An empty Status means the script returned nil.
type Status struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Eval runs script against obj (a decoded Kubernetes object).
func Eval(script string, obj map[string]any) (Status, error) {
	l := lua.NewState() // all standard libraries, as with useOpenLibs
	defer l.Close()
	l.SetGlobal("obj", luajson.DecodeValue(l, obj))
	if err := l.DoString(script); err != nil {
		return Status{}, err
	}
	ret := l.Get(-1)
	if ret == lua.LNil {
		return Status{}, nil
	}
	tbl, ok := ret.(*lua.LTable)
	if !ok {
		return Status{}, fmt.Errorf("health script returned %s, want a table", ret.Type())
	}
	b, err := luajson.Encode(tbl)
	if err != nil {
		return Status{}, err
	}
	var s Status
	return s, json.Unmarshal(b, &s)
}
