// Monty + wazero embedded Python runtime for DXH Work's VSH harness.
// Compiles Pydantic Monty's 4.8 MB WASM module once per process (pure Go, zero CGO)
// and instantiates an isolated WASM sandbox per exec call with hard memory, CPU,
// recursion, and host-suspension limits.

package work

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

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

// vshPythonPrelude injects the ergonomic VSH namespace objects (vfs, ops, work, check, help)
// mapped onto the host-verified external functions.
const vshPythonPrelude = `class _VSH_VFS:
    def ls(self, path="/", cursor="", limit=50):
        return _vsh_vfs_ls(path=path, cursor=cursor, limit=limit)
    def read(self, path, start_line=0, end_line=0):
        return _vsh_vfs_read(path=path, start_line=start_line, end_line=end_line)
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
        return _vsh_ops_http(integration=integration, endpoint=endpoint, params={} if params is None else dict(params))
    def parse_csv(self, source, delimiter=","):
        return _vsh_ops_parse_csv(source=source, delimiter=delimiter)
    def parse_json(self, source):
        return _vsh_ops_parse_json(source=source)
    def query_rows(self, evidence_id, spec=None):
        return _vsh_ops_query_rows(evidence_id=evidence_id, spec={} if spec is None else dict(spec))
    def diff(self, path):
        return _vsh_ops_diff(path=path)
    def prepare_changes(self, items):
        return _vsh_ops_prepare_changes(items=list(items))

class _VSH_Check:
    def ok(self, cond, label=""):
        return _vsh_check(kind="ok", passed=bool(cond), label=label, detail="")
    def equal(self, actual, expected, label=""):
        return _vsh_check(kind="equal", passed=(actual == expected), label=label, detail="actual=" + repr(actual) + " expected=" + repr(expected))
    def row_count(self, target, expected, label=""):
        return _vsh_check_rows(kind="row_count", target=target, expected=expected, key="", label=label)
    def unique(self, target, key="", label=""):
        return _vsh_check_rows(kind="unique", target=target, expected=0, key=key, label=label)
    def complete(self, target, label=""):
        return _vsh_check_rows(kind="complete", target=target, expected=0, key="", label=label)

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
	montygo.Func("_vsh_vfs_find", "path", "query", "cursor", "limit"),
	montygo.Func("_vsh_work_ls"),
	montygo.Func("_vsh_work_read", "path"),
	montygo.Func("_vsh_work_write", "path", "content"),
	montygo.Func("_vsh_work_rm", "path"),
	montygo.Func("_vsh_ops_cli", "integration", "args"),
	montygo.Func("_vsh_ops_http", "integration", "endpoint", "params"),
	montygo.Func("_vsh_ops_parse_csv", "source", "delimiter"),
	montygo.Func("_vsh_ops_parse_json", "source"),
	montygo.Func("_vsh_ops_query_rows", "evidence_id", "spec"),
	montygo.Func("_vsh_ops_diff", "path"),
	montygo.Func("_vsh_ops_prepare_changes", "items"),
	montygo.Func("_vsh_check", "kind", "passed", "label", "detail"),
	montygo.Func("_vsh_check_rows", "kind", "target", "expected", "key", "label"),
	montygo.Func("_vsh_help", "topic"),
}

func runMontyVSH(ctx context.Context, code string, dispatch montygo.ExternalFunc, onPrint func(string)) (any, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("exec code is required")
	}
	if len(code) > vshMaxScriptBytes {
		return nil, fmt.Errorf("exec code exceeds %d bytes", vshMaxScriptBytes)
	}
	if strings.ContainsRune(code, '\x00') {
		return nil, errors.New("exec code contains invalid NUL byte")
	}
	runner, err := sharedMontyRunner()
	if err != nil {
		return nil, fmt.Errorf("initialize VSH Python runtime: %w", err)
	}
	fullScript := vshPythonPrelude + "\n" + code + "\n"
	return runner.Execute(ctx, fullScript, nil,
		montygo.WithExternalFunc(dispatch, vshExternalFuncs...),
		montygo.WithOsCallFunc(func(_ context.Context, call *montygo.OsCall) (any, error) {
			return nil, fmt.Errorf("direct OS call %q is blocked in VSH; use vfs.read('/files/...') or work.read('/work/...')", call.Function)
		}),
		montygo.WithLimits(montygo.Limits{
			MaxMemoryBytes:    vshMaxWasmMemoryBytes,
			MaxDuration:       vshMaxWasmCPUTime,
			MaxRecursionDepth: vshMaxRecursionDepth,
			MaxSuspensions:    vshMaxHostCallsPerExec + 4,
		}),
		montygo.WithPrintFunc(onPrint),
	)
}
