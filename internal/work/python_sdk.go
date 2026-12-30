package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	montygo "github.com/fugue-labs/monty-go"
)

// The only bridge into Work. Both the Python method definitions and their
// signatures in the tool description use these bindings. The host checks
// the allowlist even for a script that calls the bridge directly.
var pythonReads = map[string]struct{ args, payload string }{
	"read_file":  {"path", `{"path": path}`},
	"run_cli":    {"integration, args", `{"integration": integration, "args": args}`},
	"call_http":  {"integration, endpoint, params=None", `{"integration": integration, "endpoint": endpoint, "params": params}`},
	"web_search": {"query, **options", `dict(options, query=query)`},
}

func (a *Agent) pythonSDK(tools []map[string]any) (string, []string) {
	a.mu.Lock()
	auto := a.permMode == core.PermAuto
	a.mu.Unlock()
	var b strings.Builder
	b.WriteString("import json as _json\nclass _DXH:\n")
	var methods []string
	for _, tool := range tools {
		name := tool["function"].(map[string]any)["name"].(string)
		m, ok := pythonReads[name]
		if !ok || (!auto && name != "read_file") {
			continue
		}
		fmt.Fprintf(&b, "    def %s(self, %s):\n        return _dxh_read(%q, _json.dumps(%s))\n", name, m.args, name, m.payload)
		methods = append(methods, "dxh."+name+"("+m.args+")")
	}
	b.WriteString("dxh = _DXH()\n")
	return b.String(), methods
}

// ponytail: keep fan-out small until workloads require longer chains.
// Nested reads never give the model another turn or a separate approval path.
const (
	maxScriptReads     = 8
	maxSDKReadsPerTurn = 24
)

func (t *turnResults) pythonRead(ctx context.Context, a *Agent, callID string, call *montygo.FunctionCall) (any, error) {
	name, _ := call.Args["name"].(string)
	args, _ := call.Args["args_json"].(string)
	if len(args) > 16<<10 || !strings.HasPrefix(args, "{") || !json.Valid([]byte(args)) {
		return nil, errors.New("invalid or oversized SDK arguments")
	}
	if t.sdkCalls >= maxSDKReadsPerTurn {
		return nil, errors.New("Python read limit reached for this turn")
	}
	t.sdkCalls++
	id := fmt.Sprintf("%s.read%d", callID, t.sdkCalls)
	raw, err := a.invokeTool(ctx, t, id, name, args, true)
	if err != nil {
		return nil, err
	}
	if json.Valid([]byte(raw)) {
		return json.RawMessage(raw), nil
	}
	return raw, nil
}

var pythonLine = regexp.MustCompile(`(File "[^"]+", line )([0-9]+)`)

// A traceback should point at the user's script, excluding the SDK header.
func scriptError(msg, header string) error {
	n := strings.Count(header, "\n")
	msg = pythonLine.ReplaceAllStringFunc(msg, func(frame string) string {
		p := pythonLine.FindStringSubmatch(frame)
		line, _ := strconv.Atoi(p[2])
		if line <= n {
			return "SDK call"
		}
		return p[1] + strconv.Itoa(line-n)
	})
	msg, _ = truncateTextPreview(msg, 2048)
	return errors.New(msg)
}
