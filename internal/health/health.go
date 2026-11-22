// Package health holds the generic health script and runs it the way Argo
// CD's Lua VM does: gopher-lua with the package, base, table, string and math
// libraries, the object as the global obj, and a nil return meaning "no
// health".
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
	l := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer l.Close()
	for _, lib := range []struct {
		name string
		open lua.LGFunction
	}{
		{lua.LoadLibName, lua.OpenPackage},
		{lua.BaseLibName, lua.OpenBase},
		{lua.TabLibName, lua.OpenTable},
		{lua.StringLibName, lua.OpenString},
		{lua.MathLibName, lua.OpenMath},
	} {
		l.Push(l.NewFunction(lib.open))
		l.Push(lua.LString(lib.name))
		l.Call(1, 0)
	}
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
