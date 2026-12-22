package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

// knownLosses are fields that deliberately don't cross the wire.
var knownLosses = map[string]bool{
	"discover.Options.CwdMatch":      true, // a func; rebuilt from ScopeDir by restoreArg
	"discover.Session.probedModTime": true, // a probe cache; costs one extra re-read when lost
	"manager.ForkRequest.LaunchEnv":  true, // the server fills it in from the window's hello (host.launchEnv)
}

// TestEveryBackendTypeSurvivesTheWire fills every parameter and result type of every Backend
// method with non-zero values and checks they come back equal after the encoding Client.call and
// Dispatcher.Handle use. It covers methods the TUI suite never calls, too.
func TestEveryBackendTypeSurvivesTheWire(t *testing.T) {
	for i := 0; i < backendType.NumMethod(); i++ {
		m := backendType.Method(i)
		var types []reflect.Type
		for j := 0; j < m.Type.NumIn(); j++ {
			if pt := m.Type.In(j); pt != contextType {
				types = append(types, pt)
			}
		}
		for j := 0; j < m.Type.NumOut(); j++ {
			if rt := m.Type.Out(j); rt != errorType && rt.Kind() != reflect.Chan {
				types = append(types, rt)
			}
		}
		for _, typ := range types {
			orig := reflect.New(typ).Elem()
			fill(orig, 1)
			raw, err := json.Marshal(orig.Interface())
			if err != nil {
				t.Errorf("%s: %s doesn't encode: %v", m.Name, typ, err)
				continue
			}
			back := reflect.New(typ)
			if err := json.Unmarshal(raw, back.Interface()); err != nil {
				t.Errorf("%s: %s doesn't decode: %v", m.Name, typ, err)
				continue
			}
			for _, diff := range compare(orig, back.Elem(), typ.String()) {
				t.Errorf("%s: %s", m.Name, diff)
			}
		}
	}
}

var timeType = reflect.TypeOf(time.Time{})

// fill sets v to a non-zero value, recursing into containers.
func fill(v reflect.Value, depth int) {
	if depth > 6 {
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Type() == reflect.TypeOf(time.Duration(0)) {
			v.SetInt(int64(90 * time.Second))
		} else {
			v.SetInt(7)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.String:
		v.SetString("s-" + v.Type().Name())
	case reflect.Slice:
		if v.Type() == reflect.TypeOf(json.RawMessage(nil)) {
			v.SetBytes([]byte(`{"k":"v"}`)) // must hold valid JSON
			return
		}
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fill(v.Index(i), depth+1)
		}
	case reflect.Map:
		mp := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		fill(k, depth+1)
		e := reflect.New(v.Type().Elem()).Elem()
		fill(e, depth+1)
		mp.SetMapIndex(k, e)
		v.Set(mp)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fill(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Struct:
		if v.Type() == timeType {
			v.Set(reflect.ValueOf(time.Date(2026, 12, 22, 9, 30, 15, 123456789, time.FixedZone("X", 3600))))
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if f := v.Field(i); f.CanSet() {
				fill(f, depth+1)
			}
		}
	}
}

// compare reports values in want that didn't survive into got. Times compare by instant.
func compare(want, got reflect.Value, path string) []string {
	if want.Type() == timeType {
		if !want.Interface().(time.Time).Equal(got.Interface().(time.Time)) {
			return []string{fmt.Sprintf("%s: time %v came back as %v", path, want.Interface(), got.Interface())}
		}
		return nil
	}
	switch want.Kind() {
	case reflect.Func, reflect.Chan, reflect.Interface:
		// fill can't make sample values of these, so fail on the kind itself: any such field
		// must be listed in knownLosses with how the server makes up for it.
		if !knownLosses[path] {
			return []string{fmt.Sprintf("%s: a %s can't cross the wire", path, want.Kind())}
		}
		return nil
	case reflect.Pointer:
		if want.IsNil() {
			return nil
		}
		if got.IsNil() {
			return []string{path + ": pointer came back nil"}
		}
		return compare(want.Elem(), got.Elem(), path)
	case reflect.Slice, reflect.Array:
		if want.Len() != got.Len() {
			return []string{fmt.Sprintf("%s: length %d came back as %d", path, want.Len(), got.Len())}
		}
		var out []string
		for i := 0; i < want.Len(); i++ {
			out = append(out, compare(want.Index(i), got.Index(i), path+"[]")...)
		}
		return out
	case reflect.Map:
		if want.Len() != got.Len() {
			return []string{fmt.Sprintf("%s: %d entries came back as %d", path, want.Len(), got.Len())}
		}
		var out []string
		for _, k := range want.MapKeys() {
			gv := got.MapIndex(k)
			if !gv.IsValid() {
				out = append(out, fmt.Sprintf("%s: key %v lost", path, k))
				continue
			}
			out = append(out, compare(want.MapIndex(k), gv, path+"{}")...)
		}
		return out
	case reflect.Struct:
		var out []string
		for i := 0; i < want.NumField(); i++ {
			f := want.Type().Field(i)
			fp := want.Type().String() + "." + f.Name
			if !f.IsExported() {
				if !knownLosses[fp] {
					out = append(out, fp+": unexported field is lost on the wire")
				}
				continue
			}
			if knownLosses[fp] {
				continue
			}
			out = append(out, compare(want.Field(i), got.Field(i), fp)...)
		}
		return out
	default:
		if want.Interface() != got.Interface() {
			return []string{fmt.Sprintf("%s: %v came back as %v", path, want.Interface(), got.Interface())}
		}
		return nil
	}
}

// stub is a Backend whose methods panic unless a test overrides them.
type stub struct {
	Backend
	cancelTurn func(string) error
	discover   func(context.Context, core.Harness, discover.Options) ([]discover.Session, error)
	setting    func(string) string
}

func (s stub) CancelTurn(id string) error { return s.cancelTurn(id) }
func (s stub) DiscoverProvider(ctx context.Context, h core.Harness, o discover.Options) ([]discover.Session, error) {
	return s.discover(ctx, h, o)
}
func (s stub) Setting(k string) string { return s.setting(k) }

func stubClient(s stub) *Client { return &Client{t: loopback{d: NewDispatcher(s)}} }

func TestSentinelErrorsKeepTheirIdentity(t *testing.T) {
	for _, tc := range []struct {
		err      error
		sentinel error
	}{
		{fmt.Errorf("task t1: %w", manager.ErrTurnRunning), manager.ErrTurnRunning},
		{fmt.Errorf("busy elsewhere: %w", manager.ErrExternalSessionActive), manager.ErrExternalSessionActive},
		{context.DeadlineExceeded, context.DeadlineExceeded},
	} {
		c := stubClient(stub{cancelTurn: func(string) error { return tc.err }})
		got := c.CancelTurn("t1")
		if !errors.Is(got, tc.sentinel) || got.Error() != tc.err.Error() {
			t.Errorf("%q came back as %q (errors.Is %v)", tc.err, got, errors.Is(got, tc.sentinel))
		}
	}
	c := stubClient(stub{cancelTurn: func(string) error { return errors.New("plain") }})
	if got := c.CancelTurn("t1"); got == nil || got.Error() != "plain" || errors.Is(got, manager.ErrTurnRunning) {
		t.Errorf("a plain error came back as %v", got)
	}
	if got := stubClient(stub{cancelTurn: func(string) error { return nil }}).CancelTurn("t1"); got != nil {
		t.Errorf("nil error came back as %v", got)
	}
}

func TestDiscoverKeepsContextAndFolderScope(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var gotErr error
	var match func(string) bool
	c := stubClient(stub{discover: func(ctx context.Context, _ core.Harness, o discover.Options) ([]discover.Session, error) {
		gotErr, match = ctx.Err(), o.CwdMatch
		return nil, ctx.Err()
	}})
	_, err := c.DiscoverProvider(ctx, core.HarnessClaude, discover.Options{ScopeDir: "/work/tllm"})
	if !errors.Is(gotErr, context.Canceled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation didn't reach the call: inside %v, returned %v", gotErr, err)
	}
	if match == nil {
		t.Fatal("folder scope predicate wasn't rebuilt from ScopeDir")
	}
	if !match("/work/tllm/sub") || match("/work/other") {
		t.Fatal("rebuilt predicate doesn't match like manager.MatchesDirScope")
	}
}

func TestReadFailuresAreReported(t *testing.T) {
	c := &Client{t: failing{}}
	var method string
	var got error
	c.OnError(func(m string, err error) { method, got = m, err })
	if v := c.Setting("theme"); v != "" {
		t.Fatalf("a failed read returned %q, want the zero value", v)
	}
	if method != "Setting" || got == nil {
		t.Fatalf("failure not reported: %q %v", method, got)
	}
	if err := c.CancelTurn("t1"); err == nil {
		t.Fatal("a failed command returned no error")
	}
}

type failing struct{}

func (failing) RoundTrip(context.Context, Call) (Result, error) {
	return Result{}, errors.New("connection lost")
}

func TestUnknownMethodAndBadArgs(t *testing.T) {
	d := NewDispatcher(stub{setting: func(string) string { return "x" }})
	if r := d.Handle(context.Background(), Call{Method: "Nope"}); r.Err == nil {
		t.Fatal("unknown method accepted")
	}
	if r := d.Handle(context.Background(), Call{Method: "Setting", Args: map[string]json.RawMessage{"key": json.RawMessage(`1`)}}); r.Err == nil {
		t.Fatal("wrongly typed argument accepted")
	}
	if r := d.Handle(context.Background(), Call{Method: "Setting", Args: map[string]json.RawMessage{"key": json.RawMessage(`"a"`), "extra": json.RawMessage(`"b"`)}}); r.Err == nil {
		t.Fatal("unknown argument accepted: a newer window's request would be half-applied")
	}
}

// TestMissingArgumentIsZero is what lets a method gain a parameter without breaking older
// windows: their calls simply leave it out.
func TestMissingArgumentIsZero(t *testing.T) {
	var got = "unset"
	d := NewDispatcher(stub{setting: func(k string) string { got = k; return "v" }})
	r := d.Handle(context.Background(), Call{Method: "Setting"})
	if r.Err != nil || got != "" {
		t.Fatalf("missing argument: err %v, method saw %q, want the zero value", r.Err, got)
	}
}

// TestEveryMethodHasWireNames keeps paramNames in step with the interface.
func TestEveryMethodHasWireNames(t *testing.T) {
	for i := 0; i < backendType.NumMethod(); i++ {
		m := backendType.Method(i)
		names, ok := paramNames[m.Name]
		if !ok {
			t.Errorf("%s has no wire names: run go generate ./internal/backend", m.Name)
			continue
		}
		want := 0
		for j := 0; j < m.Type.NumIn(); j++ {
			if m.Type.In(j) != contextType {
				want++
			}
		}
		if len(names) != want {
			t.Errorf("%s: %d wire names for %d parameters", m.Name, len(names), want)
		}
	}
}
