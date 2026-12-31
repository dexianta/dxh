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
	maxScriptReads       = 16
	maxSDKReadsPerTurn   = 48
	maxPythonMemoryBytes = 96 << 20
	maxPythonDuration    = 10 * time.Second
	maxPythonWallTimeout = 120 * time.Second
	maxPythonSuspensions = 64
	maxErrorPrintPreview = 2048
)

// fatalPythonReadError marks host errors that must abort the Monty VM immediately
// rather than being surfaced as catchable Python RuntimeErrors.
type fatalPythonReadError struct {
	err error
}

func (e fatalPythonReadError) Error() string { return e.err.Error() }
func (e fatalPythonReadError) Unwrap() error { return e.err }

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
// Host results are returned to Monty in a [true, value] envelope (or [false, err]
// for recoverable errors) so Monty decodes JSON once in Rust (preserving 64-bit
// integers without double-allocating multi-megabyte strings) and Python try/except
// works cleanly without colliding with valid payloads.
func (s *pythonRun) read(ctx context.Context, call *montygo.FunctionCall) (any, error) {
	name, _ := call.Args["name"].(string)
	raw, _ := call.Args["args_json"].(string)
	if !s.tools.allows(name) {
		return nil, fatalPythonReadError{err: errors.New("only available read-only dxh methods can be called from Python")}
	}
	if len(raw) > 16<<10 || !strings.HasPrefix(raw, "{") || !json.Valid([]byte(raw)) {
		return nil, errors.New("invalid or oversized SDK arguments")
	}
	if s.gen != s.agent.reg.CatalogGeneration() {
		return nil, fatalPythonReadError{err: errors.New("integration catalog changed. Retry with the updated configuration")}
	}
	if s.calls >= maxScriptReads {
		return nil, fmt.Errorf("Python read limit reached for this script (max %d); earlier reads in this script were kept — continue in the next script", maxScriptReads)
	}
	if s.turn.sdkCalls >= maxSDKReadsPerTurn {
		return nil, fmt.Errorf("Python read limit reached for this turn (max %d)", maxSDKReadsPerTurn)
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
		if ctx.Err() != nil || errors.Is(err, errUserDenied) {
			return nil, fatalPythonReadError{err: fmt.Errorf("dxh.%s: %w", name, err)}
		}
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
	program := header + "    " + strings.ReplaceAll(code, "\n", "\n    ") + "\n_raw_dumps(_work())"
	runCtx, cancel := context.WithTimeout(ctx, maxPythonWallTimeout)
	defer cancel()
	var printed limitedBuf
	printed.limit = 16 << 10
	var fatalErr error
	read := func(ctx context.Context, c *montygo.FunctionCall) (any, error) {
		val, err := s.read(ctx, c)
		if err == nil {
			return []any{true, val}, nil
		}
		var fatal fatalPythonReadError
		if ctx.Err() != nil || errors.As(err, &fatal) || errors.Is(err, errUserDenied) {
			fatalErr = err
			return nil, err
		}
		return []any{false, err.Error()}, nil
	}
	value, err := runner.Execute(runCtx, program, nil,
		montygo.WithExternalFunc(read, montygo.Func("_dxh_host_read", "name", "args_json")),
		montygo.WithLimits(montygo.Limits{
			MaxDuration:       maxPythonDuration,
			MaxMemoryBytes:    maxPythonMemoryBytes,
			MaxRecursionDepth: 100,
			MaxSuspensions:    maxPythonSuspensions,
		}),
		montygo.WithOsCallFunc(func(_ context.Context, _ *montygo.OsCall) (any, error) {
			fatalErr = fatalPythonReadError{err: errors.New("Python cannot access the operating system")}
			return nil, fatalErr
		}),
		montygo.WithPrintFunc(func(text string) {
			if !printed.truncated {
				_, _ = printed.Write([]byte(text))
			}
		}))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	receipts := strings.Join(s.receipts, "\n")
	printedLine := strings.TrimRight(strings.ToValidUTF8(printed.String(), ""), "\n")
	// A Python mistake, recoverable read error, or wall-clock timeout after
	// successful reads should not force re-fetching. Preserve completed read IDs
	// and a bounded preview of printed observations, never a partial return.
	fail := func(problem error) (string, error) {
		var parts []string
		parts = append(parts, problem.Error())
		if printedLine != "" {
			preview, short := truncateTextPreview(printedLine, maxErrorPrintPreview)
			if short {
				preview += "\n…[printed output clipped]"
			}
			parts = append(parts, "Printed output before error:\n"+preview)
		}
		if receipts != "" {
			parts = append(parts, "Completed reads (reuse with dxh.result):\n"+receipts)
		}
		if len(parts) == 1 {
			return "", problem
		}
		return "", errors.New(strings.Join(parts, "\n"))
	}
	if runCtx.Err() != nil {
		return fail(fmt.Errorf("Python and its reads exceeded %d seconds. Request fewer results", int(maxPythonWallTimeout.Seconds())))
	}
	if fatalErr != nil {
		var fatal fatalPythonReadError
		if errors.As(fatalErr, &fatal) {
			return "", fatal.err
		}
		return "", fatalErr
	}
	if sid, scope := a.resultScope(); sid != s.session || scope != s.scope || s.gen != a.reg.CatalogGeneration() {
		return "", errors.New("integration catalog changed during this script. Read the data again")
	}
	if err != nil {
		if strings.Contains(err.Error(), "TimeoutError: time limit exceeded") {
			return fail(errors.New("Python computation exceeded its time budget. Reduce iterations or input size"))
		}
		if strings.Contains(err.Error(), "host suspensions") || strings.Contains(err.Error(), "suspension limit") || strings.Contains(err.Error(), "MaxSuspensions") {
			return fail(fmt.Errorf("Python exceeded the %d host-call limit for one script. Break the work into smaller steps", maxPythonSuspensions))
		}
		return fail(scriptError(err.Error(), header, code))
	}
	out := receipts
	if printedLine != "" {
		out += "\n" + printedLine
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
	if strings.Contains(msg, "JSONEncoder.__init__() got an unexpected keyword argument 'default'") {
		msg += " (json is pre-imported with default= support; omit 'import json' or omit default=)"
	} else if strings.Contains(msg, "unsupported operand type(s) for %: 'str'") {
		msg += " (Monty Python does not support % string formatting; use f-strings)"
	}
	msg, _ = truncateTextPreview(msg, 2048)
	return errors.New(msg)
}
