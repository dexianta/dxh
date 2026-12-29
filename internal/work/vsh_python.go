// Monty + wazero embedded Python runtime for DXH Work's VSH harness.
// Compiles Pydantic Monty's 4.8 MB WASM module once per process (pure Go, zero CGO)
// and instantiates an isolated WASM sandbox per exec call with hard memory, real Go
// active-CPU watchdog, recursion, and host-suspension limits.

package work

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	montygo "github.com/fugue-labs/monty-go"
)

var (
	vshMontyOnce   sync.Once
	vshMontyRunner *montygo.Runner
	vshMontyErr    error
)

func sharedMontyRunner() (*montygo.Runner, error) {
	vshMontyOnce.Do(func() {
		vshMontyRunner, vshMontyErr = montygo.New()
	})
	return vshMontyRunner, vshMontyErr
}

// vshPythonPrelude injects the ergonomic VSH namespace objects (vfs, ops, work, check, emit, help)
// mapped onto the host-verified external functions. Structured payloads serialize via json.dumps
// in Python so 64-bit integers >= 2^53 are never corrupted by monty-go's float64 JSON decoding.
const vshPythonPrelude = `import json
import math
import json as _vsh_json
import math as _vsh_math

class _VSH_VFS:
    def ls(self, path="/", cursor="", limit=50):
        return _vsh_vfs_ls(path=path, cursor=cursor, limit=limit)
    def read(self, path, start_line=0, end_line=0):
        return _vsh_vfs_read(path=path, start_line=start_line, end_line=end_line)
    def json(self, path):
        return _vsh_vfs_read(path=path, start_line=0, end_line=0)
    def text(self, path, start_line=0, end_line=0):
        return _vsh_vfs_text(path=path, start_line=start_line, end_line=end_line)
    def show(self, path, start_line=0, end_line=0, max_rows=20):
        return _vsh_vfs_show(path=path, start_line=start_line, end_line=end_line, max_rows=max_rows)
    def read_many(self, paths):
        return _vsh_vfs_read_many(paths_json=_vsh_json.dumps(list(paths)))
    def find(self, path="/files", query="", cursor="", limit=50):
        return _vsh_vfs_find(path=path, query=query, cursor=cursor, limit=limit)

class _VSH_Work:
    def ls(self):
        return _vsh_work_ls()
    def read(self, path):
        return _vsh_work_read(path=path)
    def write(self, path, content):
        return _vsh_work_write(path=path, content=content)
    def rm(self, path):
        return _vsh_work_rm(path=path)

class _VSH_Ops:
    def cli(self, integration, args=None):
        return _vsh_ops_cli(integration=integration, args=[] if args is None else list(args))
    def http(self, integration, endpoint, params=None):
        return _vsh_ops_http(integration=integration, endpoint=endpoint, params_json=_vsh_json.dumps({} if params is None else dict(params)))
    def parse_csv(self, source, delimiter=","):
        return _vsh_ops_parse_csv(source=source, delimiter=delimiter)
    def parse_json(self, source):
        return _vsh_ops_parse_json(source=source)
    def query_rows(self, evidence_id, spec=None):
        return _vsh_ops_query_rows(evidence_id=evidence_id, spec_json=_vsh_json.dumps({} if spec is None else dict(spec)))
    def diff(self, path):
        return _vsh_ops_diff(path=path)
    def prepare_changes(self, items):
        return _vsh_ops_prepare_changes(items_json=_vsh_json.dumps(list(items)))

def _vsh_within_tol(a, b, tol):
    if tol <= 0:
        return a == b
    if isinstance(a, bool) or isinstance(b, bool):
        return a == b
    if isinstance(a, int) and isinstance(b, int):
        return abs(a - b) <= tol
    if isinstance(a, (int, float)) and isinstance(b, (int, float)):
        if isinstance(a, int) and isinstance(b, float):
            bi = int(b)
            bf = b - bi
            diff_i = a - bi
            if abs(diff_i) > tol + 2:
                return False
            return abs(diff_i - bf) <= tol
        if isinstance(b, int) and isinstance(a, float):
            ai = int(a)
            af = a - ai
            diff_i = ai - b
            if abs(diff_i) > tol + 2:
                return False
            return abs(diff_i + af) <= tol
        return abs(a - b) <= tol
    return a == b

class _VSH_Check:
    def ok(self, cond, label=""):
        return _vsh_check(kind="ok", passed=bool(cond), label=label, detail="")
    def equal(self, actual, expected, label="", tol=0):
        passed = _vsh_within_tol(actual, expected, tol)
        a_repr = repr(actual)
        if len(a_repr) > 160:
            a_repr = a_repr[:160] + "..."
        e_repr = repr(expected)
        if len(e_repr) > 160:
            e_repr = e_repr[:160] + "..."
        return _vsh_check(kind="equal", passed=passed, label=label, detail="actual=" + a_repr + " expected=" + e_repr)
    def row_count(self, target, expected, label=""):
        return _vsh_check_rows(kind="row_count", target_json=_vsh_json.dumps(target), expected=expected, key="", label=label)
    def unique(self, target, key="", label=""):
        return _vsh_check_rows(kind="unique", target_json=_vsh_json.dumps(target), expected=0, key=key, label=label)
    def complete(self, target, label=""):
        return _vsh_check_rows(kind="complete", target_json=_vsh_json.dumps(target), expected=0, key="", label=label)

def emit(value):
    return _vsh_emit(value_json=_vsh_json.dumps(value))

def help(topic=""):
    return _vsh_help(topic=topic)

vfs = _VSH_VFS()
work = _VSH_Work()
ops = _VSH_Ops()
check = _VSH_Check()
`

var vshExternalFuncs = []montygo.FuncDef{
	montygo.Func("_vsh_vfs_ls", "path", "cursor", "limit"),
	montygo.Func("_vsh_vfs_read", "path", "start_line", "end_line"),
	montygo.Func("_vsh_vfs_text", "path", "start_line", "end_line"),
	montygo.Func("_vsh_vfs_show", "path", "start_line", "end_line", "max_rows"),
	montygo.Func("_vsh_vfs_read_many", "paths_json"),
	montygo.Func("_vsh_vfs_find", "path", "query", "cursor", "limit"),
	montygo.Func("_vsh_work_ls"),
	montygo.Func("_vsh_work_read", "path"),
	montygo.Func("_vsh_work_write", "path", "content"),
	montygo.Func("_vsh_work_rm", "path"),
	montygo.Func("_vsh_ops_cli", "integration", "args"),
	montygo.Func("_vsh_ops_http", "integration", "endpoint", "params_json"),
	montygo.Func("_vsh_ops_parse_csv", "source", "delimiter"),
	montygo.Func("_vsh_ops_parse_json", "source"),
	montygo.Func("_vsh_ops_query_rows", "evidence_id", "spec_json"),
	montygo.Func("_vsh_ops_diff", "path"),
	montygo.Func("_vsh_ops_prepare_changes", "items_json"),
	montygo.Func("_vsh_check", "kind", "passed", "label", "detail"),
	montygo.Func("_vsh_check_rows", "kind", "target_json", "expected", "key", "label"),
	montygo.Func("_vsh_emit", "value_json"),
	montygo.Func("_vsh_help", "topic"),
}

func runMontyVSH(ctx context.Context, code string, dispatch montygo.ExternalFunc, onPrint func(string)) (any, error) {
	return runMontyVSHWithCPUBudget(ctx, code, vshMaxWasmCPUTime, dispatch, onPrint)
}

// runMontyVSHWithCPUBudget runs code in a fresh isolated Monty WASM instance guarded by a real
// Go wall-clock CPU watchdog for active (non-suspended) bytecode execution, independent of
// wazero's synthetic monotonic clock.
func runMontyVSHWithCPUBudget(
	ctx context.Context,
	code string,
	cpuBudget time.Duration,
	dispatch montygo.ExternalFunc,
	onPrint func(string),
) (any, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("exec code is required")
	}
	if len(code) > vshMaxScriptBytes {
		return nil, fmt.Errorf("exec code exceeds %d bytes", vshMaxScriptBytes)
	}
	if strings.ContainsRune(code, '\x00') {
		return nil, errors.New("exec code contains invalid NUL byte")
	}
	if cpuBudget <= 0 {
		cpuBudget = vshMaxWasmCPUTime
	}
	runner, err := sharedMontyRunner()
	if err != nil {
		return nil, fmt.Errorf("initialize VSH Python runtime: %w", err)
	}

	// Real Go active-bytecode CPU watchdog: runs only while Python is executing in WASM
	// and pauses while suspended inside host callbacks (which have their own wall-time cap).
	execCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wdMu        sync.Mutex
		remaining   = cpuBudget
		resumedAt   = time.Now()
		running     = true
		cpuExceeded atomic.Bool
	)
	timer := time.AfterFunc(cpuBudget, func() {
		cpuExceeded.Store(true)
		cancel()
	})
	defer timer.Stop()

	pauseCPU := func() {
		wdMu.Lock()
		defer wdMu.Unlock()
		if !running {
			return
		}
		timer.Stop()
		remaining -= time.Since(resumedAt)
		running = false
	}
	resumeCPU := func() bool {
		wdMu.Lock()
		defer wdMu.Unlock()
		if cpuExceeded.Load() || remaining <= 0 {
			cpuExceeded.Store(true)
			cancel()
			return false
		}
		resumedAt = time.Now()
		running = true
		timer.Reset(remaining)
		return true
	}

	wrappedDispatch := func(callCtx context.Context, call *montygo.FunctionCall) (any, error) {
		pauseCPU()
		res, derr := dispatch(callCtx, call)
		if derr != nil {
			return nil, derr
		}
		if !resumeCPU() {
			return nil, fmt.Errorf("Python CPU time limit exceeded (max %s)", cpuBudget)
		}
		return res, nil
	}

	fullScript := vshPythonPrelude + "\n" + code + "\n"
	val, runErr := runner.Execute(execCtx, fullScript, nil,
		montygo.WithExternalFunc(wrappedDispatch, vshExternalFuncs...),
		montygo.WithOsCallFunc(func(_ context.Context, call *montygo.OsCall) (any, error) {
			pauseCPU()
			return nil, fmt.Errorf("direct OS call %q is blocked in VSH; use vfs.read('/files/...') or work.read('/work/...')", call.Function)
		}),
		montygo.WithLimits(montygo.Limits{
			MaxMemoryBytes:    vshMaxWasmMemoryBytes,
			MaxRecursionDepth: vshMaxRecursionDepth,
			MaxSuspensions:    vshMaxHostCallsPerExec + 4,
		}),
		montygo.WithPrintFunc(onPrint),
	)
	pauseCPU()
	if cpuExceeded.Load() {
		return nil, fmt.Errorf("Python CPU time limit exceeded (max %s)", cpuBudget)
	}
	return val, runErr
}
