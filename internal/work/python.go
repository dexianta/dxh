package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	montygo "github.com/fugue-labs/monty-go"
)

// Only the compiled WASM module is shared. Each Execute has its own heap.
var sharedMontyRunner = sync.OnceValues(montygo.New)

// ponytail: share the process execution cap across Work sessions. Revisit
// when server CPU and memory budgets become configurable.
var pythonSlots = make(chan struct{}, 16)

func pythonTool(methods []string) map[string]any {
	desc := fmt.Sprintf("Use print() in a fresh Python sandbox. data[0] is the first selected result, data[1] the second. For dependent reads use %s. Reads return complete JSON values or text. Only read-only operations are allowed. No writes or direct OS or network access. Up to %d reads per script.", strings.Join(methods, ", "), maxScriptReads)
	return fnTool("python", desc, map[string]any{
		"result_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional result IDs from reads in this turn, in order."},
		"code":       map[string]any{"type": "string", "description": "Python code, e.g. print(len(data[0])). Limited standard library. Import json or math if needed."},
	}, []string{"code"})
}

func (t *turnResults) calculate(ctx context.Context, a *Agent, callID string, ids []string, code string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(code) == "" || len(code) > 16<<10 || strings.ContainsRune(code, 0) {
		return "", errors.New("python requires 1–16384 bytes of code without NUL characters")
	}
	if len(ids) > maxTurnResults {
		return "", errors.New("too many result IDs")
	}
	select {
	case pythonSlots <- struct{}{}:
		defer func() { <-pythonSlots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	// Supply native JSON values without a float64 round trip or injecting
	// untrusted response text into the script.
	data := make([]any, 0, len(ids))
	size := 0
	for _, id := range ids {
		v, ok := t.values[id]
		if !ok || (v.gen != 0 && v.gen != a.reg.CatalogGeneration()) {
			return "", fmt.Errorf("result %.64q is unavailable in this turn or the integration changed. Read it again", id)
		}
		size += len(v.raw)
		if size > maxTurnBytes {
			return "", errors.New("Python inputs exceed 8 MiB. Select fewer results")
		}
		if v.json {
			data = append(data, json.RawMessage(v.raw))
		} else {
			data = append(data, v.raw)
		}
	}
	runner, err := sharedMontyRunner()
	if err != nil {
		return "", err
	}
	header, _ := a.pythonSDK(a.nativeTools())
	// MaxDuration bounds Python computation independently of slow reads.
	runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var printed limitedBuf
	printed.limit = 16 << 10
	var hostErr error
	reads := 0
	read := func(ctx context.Context, c *montygo.FunctionCall) (any, error) {
		reads++
		if reads > maxScriptReads {
			hostErr = errors.New("Python read limit reached for this script")
			return nil, hostErr
		}
		var value any
		value, hostErr = t.pythonRead(ctx, a, callID, c)
		return value, hostErr
	}
	_, err = runner.Execute(runCtx, header+code, map[string]any{"data": data},
		montygo.WithExternalFunc(read, montygo.Func("_dxh_read", "name", "args_json")),
		montygo.WithLimits(montygo.Limits{MaxDuration: 5 * time.Second, MaxMemoryBytes: 16 << 20, MaxRecursionDepth: 100}),
		montygo.WithOsCallFunc(func(_ context.Context, _ *montygo.OsCall) (any, error) {
			return nil, errors.New("Python cannot access the operating system")
		}),
		montygo.WithPrintFunc(func(s string) {
			_, _ = printed.Write([]byte(s))
			if printed.truncated {
				cancel()
			}
		}))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if printed.truncated {
		return "", errors.New("Python output exceeds 16 KiB. Print a smaller summary")
	}
	if runCtx.Err() != nil {
		return "", errors.New("Python and its reads exceeded 45 seconds. Request fewer results")
	}
	if hostErr != nil {
		return "", hostErr
	}
	if err != nil && strings.Contains(err.Error(), "TimeoutError") {
		return "", errors.New("Python computation exceeded its time budget. Reduce iterations or input size")
	}
	if err != nil {
		return "", scriptError(err.Error(), header)
	}
	out := strings.TrimRight(printed.String(), "\n")
	if out == "" {
		return "No output. Use print() to show the calculation.", nil
	}
	return out, nil
}
