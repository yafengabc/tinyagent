package script

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/yafengabc/tinyagent/internal/safe"
)

type Env struct {
	WS   *safe.Workspace
	Glob func(pattern string, limit int) ([]string, error)
	// Call runs a read-only agent tool from inside the script. The tools
	// package decides which names are allowed.
	Call    func(ctx context.Context, name string, args map[string]any) (string, error)
	Timeout time.Duration
}

type Result struct {
	Output string
	Files  map[string]string
}

const maxFiles = 1000
const maxOutput = 32 << 10
const maxToolCalls = 200
const maxToolRunes = 32 << 10

func Run(ctx context.Context, env *Env, src string) (*Result, error) {
	timeout := env.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer L.Close()
	L.SetContext(ctx)
	lua.OpenBase(L)
	lua.OpenString(L)
	lua.OpenTable(L)
	lua.OpenMath(L)

	res := &Result{Files: map[string]string{}}
	var out strings.Builder

	// print captures output instead of writing to stdout.
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		var parts []string
		for i := 1; i <= L.GetTop(); i++ {
			parts = append(parts, L.Get(i).String())
		}
		out.WriteString(strings.Join(parts, "\t"))
		out.WriteString("\n")
		if out.Len() > maxOutput*2 {
			out.Reset()
			out.WriteString("…[output truncated]\n")
		}
		return 0
	}))

	fsTbl := L.NewTable()
	L.SetField(fsTbl, "read", L.NewFunction(func(L *lua.LState) int {
		p := L.CheckString(1)
		if v, ok := res.Files[p]; ok {
			L.Push(lua.LString(v))
			return 1
		}
		full, err := env.WS.Resolve(p)
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		data, err := os.ReadFile(full)
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		L.Push(lua.LString(string(data)))
		return 1
	}))
	L.SetField(fsTbl, "write", L.NewFunction(func(L *lua.LState) int {
		p := L.CheckString(1)
		s := L.CheckString(2)
		if _, err := env.WS.Resolve(p); err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		if len(res.Files) >= maxFiles && res.Files[p] == "" {
			L.RaiseError("too many staged files")
			return 0
		}
		res.Files[p] = s
		return 0
	}))
	L.SetField(fsTbl, "exists", L.NewFunction(func(L *lua.LState) int {
		p := L.CheckString(1)
		if _, ok := res.Files[p]; ok {
			L.Push(lua.LTrue)
			return 1
		}
		full, err := env.WS.Resolve(p)
		if err != nil {
			L.Push(lua.LFalse)
			return 1
		}
		_, statErr := os.Stat(full)
		L.Push(lua.LBool(statErr == nil))
		return 1
	}))
	L.SetField(fsTbl, "list", L.NewFunction(func(L *lua.LState) int {
		p := L.CheckString(1)
		full, err := env.WS.Resolve(p)
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		entries, err := os.ReadDir(full)
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		t := L.NewTable()
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}
			t.Append(lua.LString(name))
		}
		L.Push(t)
		return 1
	}))
	L.SetField(fsTbl, "glob", L.NewFunction(func(L *lua.LState) int {
		pat := L.CheckString(1)
		limit := L.OptInt(2, 5000)
		files, err := env.Glob(pat, limit)
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		t := L.NewTable()
		for _, f := range files {
			t.Append(lua.LString(f))
		}
		L.Push(t)
		return 1
	}))
	L.SetGlobal("fs", fsTbl)

	pathTbl := L.NewTable()
	L.SetField(pathTbl, "join", L.NewFunction(func(L *lua.LState) int {
		var parts []string
		for i := 1; i <= L.GetTop(); i++ {
			parts = append(parts, L.CheckString(i))
		}
		L.Push(lua.LString(filepath.ToSlash(filepath.Join(parts...))))
		return 1
	}))
	L.SetField(pathTbl, "base", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LString(filepath.Base(L.CheckString(1))))
		return 1
	}))
	L.SetField(pathTbl, "dir", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LString(filepath.ToSlash(filepath.Dir(L.CheckString(1)))))
		return 1
	}))
	L.SetField(pathTbl, "ext", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LString(filepath.Ext(L.CheckString(1))))
		return 1
	}))
	L.SetGlobal("path", pathTbl)

	reTbl := L.NewTable()
	L.SetField(reTbl, "match", L.NewFunction(func(L *lua.LState) int {
		re, err := regexp.Compile(L.CheckString(2))
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		L.Push(lua.LBool(re.MatchString(L.CheckString(1))))
		return 1
	}))
	L.SetField(reTbl, "find", L.NewFunction(func(L *lua.LState) int {
		re, err := regexp.Compile(L.CheckString(2))
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		m := re.FindStringSubmatch(L.CheckString(1))
		if m == nil {
			L.Push(lua.LNil)
			return 1
		}
		t := L.NewTable()
		for _, s := range m[1:] {
			t.Append(lua.LString(s))
		}
		L.Push(t)
		return 1
	}))
	L.SetField(reTbl, "replace", L.NewFunction(func(L *lua.LState) int {
		re, err := regexp.Compile(L.CheckString(2))
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		L.Push(lua.LString(re.ReplaceAllString(L.CheckString(1), L.CheckString(3))))
		return 1
	}))
	L.SetGlobal("re", reTbl)

	jsonTbl := L.NewTable()
	L.SetField(jsonTbl, "encode", L.NewFunction(func(L *lua.LState) int {
		v := toGo(L.Get(1))
		b, err := json.Marshal(v)
		if err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		L.Push(lua.LString(b))
		return 1
	}))
	L.SetField(jsonTbl, "decode", L.NewFunction(func(L *lua.LState) int {
		var v any
		if err := json.Unmarshal([]byte(L.CheckString(1)), &v); err != nil {
			L.RaiseError("%s", err.Error())
			return 0
		}
		L.Push(toLua(L, v))
		return 1
	}))
	L.SetGlobal("json", jsonTbl)

	toolCalls := 0
	callTool := func(L *lua.LState, name string, args map[string]any) (string, bool) {
		if env.Call == nil {
			L.RaiseError("tool bridge is not available")
			return "", false
		}
		if toolCalls >= maxToolCalls {
			L.RaiseError("too many tool calls (max %d)", maxToolCalls)
			return "", false
		}
		toolCalls++
		out, err := env.Call(ctx, name, args)
		if err != nil {
			L.RaiseError("%s", err.Error())
			return "", false
		}
		if r := []rune(out); len(r) > maxToolRunes {
			out = string(r[:maxToolRunes]) + "\n…[truncated]"
		}
		return out, true
	}
	pushText := func(L *lua.LState, out string) int {
		L.Push(lua.LString(out))
		return 1
	}
	// pushLines returns an array of lines. #t is the match count; tostring(t)
	// joins them so print(t) still produces readable text.
	pushLines := func(L *lua.LState, out string) int {
		t := L.NewTable()
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" || strings.HasPrefix(line, "[total ") || strings.HasPrefix(line, "no matches") {
				continue
			}
			t.Append(lua.LString(line))
		}
		mt := L.NewTable()
		L.SetField(mt, "__tostring", L.NewFunction(func(L *lua.LState) int {
			parts := make([]string, 0, t.Len())
			for i := 1; i <= t.Len(); i++ {
				parts = append(parts, t.RawGetInt(i).String())
			}
			L.Push(lua.LString(strings.Join(parts, "\n")))
			return 1
		}))
		L.SetMetatable(t, mt)
		L.Push(t)
		return 1
	}
	toolsTbl := L.NewTable()
	L.SetField(toolsTbl, "read", L.NewFunction(func(L *lua.LState) int {
		args := map[string]any{"path": L.CheckString(1)}
		if L.GetTop() >= 2 {
			args["offset"] = L.CheckInt(2)
		}
		if L.GetTop() >= 3 {
			args["limit"] = L.CheckInt(3)
		}
		out, ok := callTool(L, "read", args)
		if !ok {
			return 0
		}
		return pushText(L, out)
	}))
	L.SetField(toolsTbl, "raw", L.NewFunction(func(L *lua.LState) int {
		out, ok := callTool(L, "read_raw", map[string]any{"path": L.CheckString(1)})
		if !ok {
			return 0
		}
		return pushText(L, out)
	}))
	L.SetField(toolsTbl, "grep", L.NewFunction(func(L *lua.LState) int {
		args := map[string]any{"pattern": L.CheckString(1)}
		if L.GetTop() >= 2 {
			args["glob"] = L.CheckString(2)
		}
		if L.GetTop() >= 3 {
			args["limit"] = L.CheckInt(3)
		}
		out, ok := callTool(L, "grep", args)
		if !ok {
			return 0
		}
		return pushText(L, out)
	}))
	L.SetField(toolsTbl, "grep_lines", L.NewFunction(func(L *lua.LState) int {
		args := map[string]any{"pattern": L.CheckString(1)}
		if L.GetTop() >= 2 {
			args["glob"] = L.CheckString(2)
		}
		if L.GetTop() >= 3 {
			args["limit"] = L.CheckInt(3)
		}
		out, ok := callTool(L, "grep", args)
		if !ok {
			return 0
		}
		return pushLines(L, out)
	}))
	L.SetField(toolsTbl, "glob", L.NewFunction(func(L *lua.LState) int {
		args := map[string]any{"pattern": L.CheckString(1)}
		if L.GetTop() >= 2 {
			args["limit"] = L.CheckInt(2)
		}
		out, ok := callTool(L, "glob", args)
		if !ok {
			return 0
		}
		return pushLines(L, out)
	}))
	L.SetField(toolsTbl, "ls", L.NewFunction(func(L *lua.LState) int {
		args := map[string]any{"path": L.CheckString(1)}
		if L.GetTop() >= 2 {
			args["depth"] = L.CheckInt(2)
		}
		out, ok := callTool(L, "ls", args)
		if !ok {
			return 0
		}
		return pushLines(L, out)
	}))
	L.SetField(toolsTbl, "bash", L.NewFunction(func(L *lua.LState) int {
		args := map[string]any{"cmd": L.CheckString(1)}
		if L.GetTop() >= 2 {
			args["timeout_ms"] = L.CheckInt(2)
		}
		out, ok := callTool(L, "bash", args)
		if !ok {
			return 0
		}
		return pushText(L, out)
	}))
	L.SetGlobal("tools", toolsTbl)

	fn, err := L.LoadString(src)
	if err != nil {
		return nil, err
	}
	if err := L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true}); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("script timeout")
	}
	res.Output = strings.TrimSpace(out.String())
	return res, nil
}

func toGo(v lua.LValue) any {
	switch x := v.(type) {
	case lua.LString:
		return string(x)
	case lua.LNumber:
		return float64(x)
	case lua.LBool:
		return bool(x)
	case *lua.LTable:
		if x.Len() > 0 {
			arr := make([]any, 0, x.Len())
			for i := 1; i <= x.Len(); i++ {
				arr = append(arr, toGo(x.RawGetInt(i)))
			}
			return arr
		}
		m := map[string]any{}
		x.ForEach(func(k, val lua.LValue) {
			m[k.String()] = toGo(val)
		})
		return m
	default:
		return v.String()
	}
}

func toLua(L *lua.LState, v any) lua.LValue {
	switch x := v.(type) {
	case nil:
		return lua.LNil
	case string:
		return lua.LString(x)
	case float64:
		return lua.LNumber(x)
	case bool:
		return lua.LBool(x)
	case []any:
		t := L.NewTable()
		for _, e := range x {
			t.Append(toLua(L, e))
		}
		return t
	case map[string]any:
		t := L.NewTable()
		for k, e := range x {
			L.SetField(t, k, toLua(L, e))
		}
		return t
	default:
		return lua.LString(fmt.Sprint(x))
	}
}
