package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

var (
	backendType = reflect.TypeOf((*Backend)(nil)).Elem()
	contextType = reflect.TypeOf((*context.Context)(nil)).Elem()
	errorType   = reflect.TypeOf((*error)(nil)).Elem()
)

// Dispatcher runs wire Calls against a Backend: the server side of the protocol.
type Dispatcher struct {
	b Backend
}

// NewDispatcher serves calls against b.
func NewDispatcher(b Backend) *Dispatcher { return &Dispatcher{b: b} }

// retiredMethods are methods older windows still call, and what to tell their user.
var retiredMethods = map[string]string{
	"SwitchHarness": "this window runs an older dxh: /reload it, then /fork <harness> --shared continues on another harness",
}

// Handle decodes call's arguments, invokes the named Backend method with ctx for any
// context.Context parameter, and encodes what it returns.
func (d *Dispatcher) Handle(ctx context.Context, call Call) Result {
	res := Result{ID: call.ID}
	fail := func(format string, a ...any) Result {
		res.Err = &WireError{Message: fmt.Sprintf(format, a...)}
		return res
	}
	if why := retiredMethods[call.Method]; why != "" {
		return fail("%s", why)
	}
	m, ok := backendType.MethodByName(call.Method)
	if !ok {
		return fail("backend: unknown method %q", call.Method)
	}
	names, ok := paramNames[call.Method]
	if !ok {
		return fail("backend: %s: no parameter names (regenerate client_gen.go)", call.Method)
	}
	known := make(map[string]bool, len(names))
	for _, n := range names {
		known[n] = true
	}
	for n := range call.Args {
		if !known[n] {
			return fail("backend: %s: unknown argument %q", call.Method, n)
		}
	}
	recv := reflect.ValueOf(d.b).MethodByName(call.Method)
	ft := m.Type
	in := make([]reflect.Value, ft.NumIn())
	argi := 0
	for i := 0; i < ft.NumIn(); i++ {
		pt := ft.In(i)
		if pt == contextType {
			in[i] = reflect.ValueOf(ctx)
			continue
		}
		if argi >= len(names) {
			return fail("backend: %s: parameter names out of date (regenerate client_gen.go)", call.Method)
		}
		v := reflect.New(pt)
		if raw, present := call.Args[names[argi]]; present {
			if err := json.Unmarshal(raw, v.Interface()); err != nil {
				return fail("backend: %s: argument %s: %v", call.Method, names[argi], err)
			}
		} // a missing argument stays its zero value (see Call)
		in[i] = restoreArg(v.Elem())
		argi++
	}
	if argi != len(names) {
		return fail("backend: %s: parameter names out of date (regenerate client_gen.go)", call.Method)
	}
	out := recv.Call(in)
	for i, v := range out {
		if i == len(out)-1 && ft.Out(i) == errorType {
			if !v.IsNil() {
				res.Err = toWireError(v.Interface().(error))
			}
			break
		}
		raw, err := json.Marshal(v.Interface())
		if err != nil {
			return fail("backend: %s: result %d: %v", call.Method, i, err)
		}
		res.Results = append(res.Results, raw)
	}
	return res
}

// restoreArg puts back what a value loses on the wire. discover.Options carries its folder scope
// as data (ScopeDir); the predicate a window would have set from it is rebuilt here.
func restoreArg(v reflect.Value) reflect.Value {
	if opts, ok := v.Interface().(discover.Options); ok && opts.CwdMatch == nil && opts.ScopeDir != "" {
		scope := opts.ScopeDir
		opts.CwdMatch = func(cwd string) bool { return manager.MatchesDirScope(scope, cwd) }
		return reflect.ValueOf(opts)
	}
	return v
}
