package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	montygo "github.com/fugue-labs/monty-go"
)

// Only the compiled WASM module is shared. Each Execute has its own heap.
var sharedMontyRunner = sync.OnceValues(montygo.New)

// Bound concurrent Monty WASM sandboxes so transient heap usage stays bounded
// across shared Work sessions even when processing multi-megabyte JSON reads.
var pythonSlots = make(chan struct{}, 8)

const (
	maxScriptReads       = 8
	maxSDKReadsPerTurn   = 24
	maxPythonMemoryBytes = 96 << 20
	maxPythonDuration    = 10 * time.Second
)

type pythonRun struct {
	agent          *Agent
	turn           *turnResults
	callID         string
	session, scope string
	tools          workTools
	gen            uint64
	calls          int
	receipts       []string
	rowsField      string
}

// All host calls, including a direct invocation of the internal bridge, pass
// through the same gate. Only the host chooses a result ID.
func (s *pythonRun) read(ctx context.Context, call *montygo.FunctionCall) (any, error) {
	name, _ := call.Args["name"].(string)
	raw, _ := call.Args["args_json"].(string)
	if !s.tools.allows(name) {
		return nil, errors.New("only available read-only dxh methods can be called from Python")
	}
	if len(raw) > 16<<10 || !strings.HasPrefix(raw, "{") || !json.Valid([]byte(raw)) {
		return nil, errors.New("invalid or oversized SDK arguments")
	}
	if s.gen != s.agent.reg.CatalogGeneration() {
		return nil, errors.New("integration catalog changed. Retry with the updated configuration")
	}
	if s.calls >= maxScriptReads {
		return nil, errors.New("Python read limit reached for this script")
	}
	if s.turn.sdkCalls >= maxSDKReadsPerTurn {
		return nil, errors.New("Python read limit reached for this turn")
	}
	s.calls++
	s.turn.sdkCalls++
	if name == "results" {
		return s.saved("", true)
	}
	if name == "result" {
		var args struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			return nil, errors.New("dxh.result expects a result_id string")
		}
		if strings.HasPrefix(args.ID, "e_") {
			return s.saved(args.ID, false)
		}
		return s.turn.load(args.ID, s.gen)
	}
	s.rowsField = ""
	id := fmt.Sprintf("%s.read%d", s.callID, s.turn.sdkCalls)
	out, err := s.agent.invokeTool(ctx, s.turn, id, name, raw, s)
	if err != nil {
		return nil, fmt.Errorf("dxh.%s: %w", name, err)
	}
	if err := validateRead(out, false); err != nil {
		return nil, err
	}
	receipt := s.turn.remember(out, s.gen, s.rowsField)
	s.receipts = append(s.receipts, "dxh."+name+" "+receipt)
	return pythonValue(out, json.Valid([]byte(out))), nil
}

func (t *turnResults) calculate(ctx context.Context, a *Agent, callID, code, label string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(code) == "" || len(code) > 16<<10 || strings.ContainsRune(code, 0) {
		return "", errors.New("python requires 1–16384 bytes of code without NUL characters")
	}
	select {
	case pythonSlots <- struct{}{}:
		defer func() { <-pythonSlots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	runner, err := sharedMontyRunner()
	if err != nil {
		return "", err
	}
	s := pythonRun{agent: a, turn: t, callID: callID, gen: a.reg.CatalogGeneration(), tools: a.reg.workTools()}
	s.session, s.scope = a.resultScope()
	t.bindThreadCache(a.cfg.SessionsRoot(), s.session, s.scope)
	header := s.tools.header()
	program := header + "    " + strings.ReplaceAll(code, "\n", "\n    ") + "\n_json.dumps(_work())"
	runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var printed limitedBuf
	printed.limit = 16 << 10
	var hostErr error
	read := func(ctx context.Context, c *montygo.FunctionCall) (any, error) {
		var value any
		value, hostErr = s.read(ctx, c)
		return value, hostErr
	}
	value, err := runner.Execute(runCtx, program, nil,
		montygo.WithExternalFunc(read, montygo.Func("_dxh_read", "name", "args_json")),
		montygo.WithLimits(montygo.Limits{MaxDuration: maxPythonDuration, MaxMemoryBytes: maxPythonMemoryBytes, MaxRecursionDepth: 100}),
		montygo.WithOsCallFunc(func(_ context.Context, _ *montygo.OsCall) (any, error) {
			hostErr = errors.New("Python cannot access the operating system")
			return nil, hostErr
		}),
		montygo.WithPrintFunc(func(text string) {
			if !printed.truncated {
				_, _ = printed.Write([]byte(text))
			}
		}))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if hostErr != nil {
		return "", hostErr
	}
	if sid, scope := a.resultScope(); sid != s.session || scope != s.scope || s.gen != a.reg.CatalogGeneration() {
		return "", errors.New("integration catalog changed during this script. Read the data again")
	}
	receipts := strings.Join(s.receipts, "\n")
	// A Python mistake after a successful read should not force another
	// request. Give the model the IDs, but never a partial calculation.
	fail := func(problem error) (string, error) {
		if receipts == "" {
			return "", problem
		}
		return "", fmt.Errorf("%w\nCompleted reads (reuse with dxh.result):\n%s", problem, receipts)
	}
	if runCtx.Err() != nil {
		return fail(errors.New("Python and its reads exceeded 45 seconds. Request fewer results"))
	}
	if err != nil {
		if strings.Contains(err.Error(), "TimeoutError: time limit exceeded") {
			return fail(errors.New("Python computation exceeded its time budget. Reduce iterations or input size"))
		}
		return fail(scriptError(err.Error(), header, code))
	}
	out := receipts
	if line := strings.TrimRight(strings.ToValidUTF8(printed.String(), ""), "\n"); line != "" {
		out += "\n" + line
	}
	if printed.truncated {
		out += "\n[Printed output clipped at 16 KiB. Reads and the return value are unaffected.]"
	}
	if result, ok := value.(string); !ok {
		return fail(errors.New("return a JSON value"))
	} else if result != "null" {
		reply, err := s.returned(label, result)
		if err != nil {
			return fail(err)
		}
		out += "\n" + reply
	}
	if out == "" {
		return "No output. Use print() to inspect a value or return a JSON result.", nil
	}
	return strings.TrimPrefix(out, "\n"), nil
}

var pythonFrame = regexp.MustCompile(`(?m)^  File "script\.py", line ([0-9]+)[^\n]*\n(?:    [^\n]*\n)*`)

// Hide the SDK and the wrapper call while preserving user frames and errors.
func scriptError(msg, header, code string) error {
	prefix := strings.Count(header, "\n")
	last := 1 + strings.Count(strings.TrimRight(code, " \t\r\n"), "\n")
	past, inBody := false, false
	msg = pythonFrame.ReplaceAllStringFunc(msg, func(frame string) string {
		num := pythonFrame.FindStringSubmatch(frame)[1]
		line, _ := strconv.Atoi(num)
		line -= prefix
		if line <= 0 {
			return ""
		}
		if line > last {
			past = true
			return ""
		}
		inBody = true
		return strings.Replace(frame, "line "+num, "line "+strconv.Itoa(line), 1)
	})
	if past && !inBody && strings.Contains(msg, "SyntaxError:") {
		return fmt.Errorf("SyntaxError: incomplete input at line %d", last)
	}
	msg, _ = truncateTextPreview(msg, 2048)
	return errors.New(msg)
}
