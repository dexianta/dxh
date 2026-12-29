package host

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// envAdapter is a harness that records what it was started with and ends each turn at once.
type envAdapter struct {
	events   chan core.Event
	launched chan<- adapter.StartOptions
}

func (a *envAdapter) Harness() core.Harness { return core.HarnessClaude }
func (a *envAdapter) Start(_ context.Context, opts adapter.StartOptions) (string, error) {
	a.launched <- opts
	return "native-" + envOf(opts.Env, "DXH_TASK_ID"), nil
}
func (a *envAdapter) Resume(_ context.Context, _ string, opts adapter.StartOptions) error {
	a.launched <- opts
	return nil
}
func (a *envAdapter) Prompt(context.Context, string) error {
	a.events <- core.Event{Harness: core.HarnessClaude, Type: core.EventTurnDone, Timestamp: time.Now()}
	return nil
}
func (a *envAdapter) Cancel(context.Context) error                      { return nil }
func (a *envAdapter) Respond(context.Context, core.InputDecision) error { return nil }
func (a *envAdapter) Events() <-chan core.Event                         { return a.events }
func (a *envAdapter) Close() error                                      { return nil }

func envOf(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v
		}
	}
	return ""
}

// envServer serves l over a fresh socket, handing each window's hello env to its connection as
// the dxh server does, and returns a dialer for windows with a given env.
func envServer(t *testing.T, l *Local) func(env []string) *backend.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "dxh") // short: t.TempDir paths overflow a socket path on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ln, err := backend.ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := backend.NewServer(backend.ServerOptions{DxhVersion: "test", Open: func(h backend.Hello) (backend.Backend, func(), error) {
		c := l.ConnectRemote(h.Env)
		return c, c.Close, nil
	}})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return func(env []string) *backend.Client {
		c, _, err := backend.Dial(context.Background(), path, backend.Hello{DxhVersion: "test", Env: env})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
}

// envHarness sets mgr up with envAdapters and returns the launch for a session, waiting for it.
func envHarness(t *testing.T, mgr *manager.Manager) func(step, taskID string) adapter.StartOptions {
	launched := make(chan adapter.StartOptions, 64)
	mgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) {
		return &envAdapter{events: make(chan core.Event, 16), launched: launched}, nil
	})
	var early []adapter.StartOptions
	return func(step, taskID string) adapter.StartOptions {
		t.Helper()
		for i, o := range early {
			if envOf(o.Env, "DXH_TASK_ID") == taskID {
				early = slices.Delete(early, i, i+1)
				return o
			}
		}
		deadline := time.After(5 * time.Second)
		for {
			select {
			case o := <-launched:
				if envOf(o.Env, "DXH_TASK_ID") == taskID {
					return o
				}
				early = append(early, o)
			case <-deadline:
				t.Fatalf("%s: the session's harness never started", step)
			}
		}
	}
}

// TestEachWindowsHarnessesGetItsEnv: a harness runs with the environment of the window that
// drove its session, not the server's. Two windows with different environments each get their
// own; a session keeps its window's after the window has gone; a sub-agent a session spawns
// runs like the session; a fork asked for with a first prompt starts with the asking window's;
// and a window in the server's own process leaves its harnesses the server's environment.
func TestEachWindowsHarnessesGetItsEnv(t *testing.T) {
	mgr := newTestManager(t)
	launch := envHarness(t, mgr)
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	dial := envServer(t, l)
	dir := t.TempDir()

	a := dial([]string{"FOO=a", "PATH=/from/a"})
	b := dial([]string{"FOO=b"})
	ta, err := a.CreateTask("a's", core.HarnessClaude, dir)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := b.CreateTask("b's", core.HarnessClaude, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SendPrompt(ta.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if err := b.SendPrompt(tb.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if o := launch("window a", ta.ID); envOf(o.BaseEnv, "FOO") != "a" || envOf(o.BaseEnv, "PATH") != "/from/a" {
		t.Fatalf("window a's session started with %q, want window a's environment", o.BaseEnv)
	}
	if o := launch("window b", tb.ID); envOf(o.BaseEnv, "FOO") != "b" {
		t.Fatalf("window b's session started with %q, want window b's environment", o.BaseEnv)
	}

	// A sub-agent the session spawns through the bridge, with no window involved.
	child, err := mgr.SpawnSession(manager.SpawnRequest{CallerTaskID: ta.ID, ParentTaskID: ta.ID, Name: "child", Harness: core.HarnessClaude, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(child.ID, "help"); err != nil {
		t.Fatal(err)
	}
	if o := launch("sub-agent", child.ID); envOf(o.BaseEnv, "FOO") != "a" {
		t.Fatalf("a sub-agent of window a's session started with %q, want window a's environment", o.BaseEnv)
	}

	// A session window b made, first prompted after window b has gone (as the phone would).
	later, err := b.CreateTask("later", core.HarnessClaude, dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
	if err := mgr.SendPrompt(later.ID, "now"); err != nil {
		t.Fatal(err)
	}
	if o := launch("window gone", later.ID); envOf(o.BaseEnv, "FOO") != "b" {
		t.Fatalf("window b's session, prompted after window b left, started with %q", o.BaseEnv)
	}

	// A fork with a first prompt starts before ForkTask returns.
	res, err := a.ForkTask(context.Background(), manager.ForkRequest{Cwd: dir, Name: "fork", Harness: core.HarnessClaude, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if o := launch("fork", res.Task.ID); envOf(o.BaseEnv, "FOO") != "a" {
		t.Fatalf("window a's fork started with %q, want window a's environment", o.BaseEnv)
	}

	// A window in the server's own process has the server's environment already.
	local := l.Connect()
	defer local.Close()
	tl, err := local.CreateTask("local", core.HarnessClaude, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := local.SendPrompt(tl.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if o := launch("in-process window", tl.ID); o.BaseEnv != nil {
		t.Fatalf("an in-process window's session started with %q, want the server's own environment", o.BaseEnv)
	}
}

// TestAWindowsLargeEnvironmentArrives: an environment of a few megabytes, far past what any
// shell holds, crosses the hello whole.
func TestAWindowsLargeEnvironmentArrives(t *testing.T) {
	mgr := newTestManager(t)
	launch := envHarness(t, mgr)
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	big := strings.Repeat("x", 3<<20)
	w := envServer(t, l)([]string{"BIG=" + big})
	task, err := w.CreateTask("big", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SendPrompt(task.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if o := launch("big", task.ID); envOf(o.BaseEnv, "BIG") != big {
		t.Fatalf("the window's 3 MB variable arrived as %d bytes", len(envOf(o.BaseEnv, "BIG")))
	}
}

// notLaunching are the window commands that can't start or relaunch a harness, so they leave
// the window's environment off the session.
var notLaunching = map[string]string{
	"QueuedDraft":            "reads the selected draft",
	"StopSupervise":          "stops the supervisor",
	"RemoveQueuedPrompt":     "takes a specific queued prompt back",
	"PopQueuedPrompt":        "takes a queued prompt back",
	"CancelTurn":             "stops a turn",
	"RespondInput":           "answers the running harness",
	"SyncHistory":            "reads the transcript",
	"SaveSetting":            "global setting",
	"SetTheme":               "global setting",
	"SetBackgroundFirst":     "global setting",
	"SetSubagentGCHours":     "global setting",
	"SetProviderPermissions": "global setting, applied at each session's next launch",
	"SetRemoteConfig":        "global setting",
	"RenameTask":             "organising",
	"KillTask":               "stops a session",
	"SaveNote":               "organising",
	"UpdateNote":             "organising",
	"AddSystemNote":          "organising",
	"QuickPark":              "organising",
	"ParkTask":               "organising",
	"DeleteParked":           "organising",
	"MarkSessionSeen":        "organising",
	"MarkSessionUnread":      "organising",
	"DismissSessionQuestion": "organising",
	"UpsertHQTopic":          "writes a topic",
	"DeleteHQTopic":          "deletes a topic",
	"LinkTaskToHQTopic":      "writes a topic link",
	"AddHQEntry":             "appends a ledger entry",
	"RefreshHQTopics":        "refreshes background project topics",
	"ReparentTask":           "changes the session tree",
	"ClearHQFresh":           "archives sessions and creates an idle HQ",
	"CronCreate":             "saves a scheduled job",
	"CronUpdate":             "saves a scheduled job",
	"CronSetEnabled":         "saves a scheduled job",
	"CronDelete":             "deletes a scheduled job",
	"ToggleSessionPin":       "organising",
	"ToggleFolderPin":        "organising",
	"ToggleFolderArchive":    "organising",
	"GCWorktrees":            "cleans up worktrees",
	"DetachForNative":        "hands the session to the native CLI",
	"RefreshUsage":           "reads usage",
	"UploadAttachments":      "saves uploaded images on disk",
}

// TestEveryLaunchingCommandRecordsTheEnv: each window command is either declared on launchEnv,
// recording the window's environment, or listed in notLaunching. A command added to
// backend.Commands without a decision fails here instead of quietly running harnesses with the
// server's environment.
func TestEveryLaunchingCommandRecordsTheEnv(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "launch_env.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || !fn.Name.IsExported() {
			continue
		}
		if id, ok := fn.Recv.List[0].Type.(*ast.Ident); ok && id.Name == "launchEnv" {
			declared[fn.Name.Name] = true
		}
	}
	commands := reflect.TypeOf((*backend.Commands)(nil)).Elem()
	known := map[string]bool{}
	for i := 0; i < commands.NumMethod(); i++ {
		name := commands.Method(i).Name
		known[name] = true
		switch {
		case declared[name] && notLaunching[name] != "":
			t.Errorf("%s is declared on launchEnv and listed as not launching", name)
		case !declared[name] && notLaunching[name] == "":
			t.Errorf("backend.Commands.%s: declare it on launchEnv if it can start or relaunch a harness, else list it in notLaunching", name)
		}
	}
	for name := range notLaunching {
		if !known[name] {
			t.Errorf("notLaunching lists %s, which backend.Commands no longer has", name)
		}
	}
	for name := range declared {
		if !known[name] {
			t.Errorf("launchEnv declares %s, which backend.Commands doesn't have", name)
		}
	}
}
