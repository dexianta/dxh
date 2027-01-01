package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The window must reach the session owner only through backend.Backend, so that the same TUI can
// later run against the dxh server (docs/server.md §11.1). These lists are a ratchet: they hold
// what still runs in the window's process today, and every later slice of the server work
// should shrink them. The test fails if anything is added, and also if something is removed
// without updating the list, so the list always matches the code.

// ownerSideImports lists the files that still import packages which belong with the session
// owner rather than the window. peer and remote stay for their wire types (stream frames, phone
// link status); remote_panel.go also checks a relay before saving it.
var ownerSideImports = map[string][]string{
	"store":   nil,
	"host":    nil,
	"peer":    {"app.go", "host_switch.go", "inline_panels.go", "peer_cmd.go"},
	"remote":  {"app.go", "remote_panel.go"},
	"adapter": {"app.go", "btw.go", "catalog_connection.go", "catalog_insights.go", "catalog_topics.go", "catalog_view.go"},
	// discover is fine for its static tables (model lists, profiles); scanning the harness
	// stores on disk belongs to the server. Each file here needs sorting into one or the other.
	"workspace": nil,
	"discover":  {"app.go", "btw.go", "catalog_brief_data.go", "catalog_cockpit.go", "catalog_folder_search.go", "catalog_insights.go", "catalog_insights_data.go", "catalog_view.go", "connection_picker.go", "harness_updates.go", "host_switch.go", "inline_panels.go", "peer_cmd.go", "permissions_panel.go", "prose.go", "review_cmd.go", "skills_panel.go", "slash_exec.go", "supervise_cmd.go", "usage_panel.go"},
}

// execFiles run processes. Clipboard, opening links and the native-CLI hand-off stay in the
// window; git, shell commands and notifications move to the server (docs/server.md §5.1).
var execFiles = []string{"attachments.go", "copy_find.go", "markdown.go", "notify.go", "review_cmd.go", "shell_live_unix.go", "update_cmd.go"}

// managerFuncs are package-level manager functions the window calls, by file. Pure helpers
// (parsing, names, path predicates) can stay; the ones that read the disk —
// ResolveProjectRootForCwd, WorktreeContainerDir — move behind backend.Backend.
var managerFuncs = map[string][]string{
	"DefaultForkName":          {"inline_panels.go"},
	"IsIsolatedRemoteForkPath": {"catalog_cockpit.go"},
	"IsNativeKilledAt":         {"catalog_insights_data.go", "host_switch.go"},
	"MatchesDirScope":          {"app.go"},
	"OutsideForkWorktreeRoot":  {"catalog_cockpit.go"},
	"ParseSubagentArgs":        {"slash_exec.go"},
	"ParseSubagentCommand":     {"app.go"},
	"ResolveProjectRootForCwd": {"catalog_cockpit.go"},
	"SubagentParents":          {"catalog_view.go", "hq.go", "hq_history.go"},
	"WorktreeContainerDir":     {"inline_panels.go"},
}

func TestTUIReachesOwnerOnlyThroughBackend(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	imports := map[string][]string{}
	execs := map[string]bool{}
	funcs := map[string]map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if pkg, ok := strings.CutPrefix(path, "github.com/dexianta/dxh/internal/"); ok {
				if _, tracked := ownerSideImports[pkg]; tracked {
					imports[pkg] = append(imports[pkg], name)
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "manager" && x.Sel.Name == "Manager" {
					t.Errorf("%s: names manager.Manager; use m.mgr (backend.Backend)", fset.Position(x.Pos()))
				}
				if x.Sel.Name == "LocalManager" {
					t.Errorf("%s: reaches the in-process manager; the window has only m.mgr (backend.Backend)", fset.Position(x.Pos()))
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				if id, ok := sel.X.(*ast.Ident); ok {
					switch {
					case id.Name == "exec" && strings.HasPrefix(sel.Sel.Name, "Command"):
						execs[name] = true
					case id.Name == "manager":
						if funcs[sel.Sel.Name] == nil {
							funcs[sel.Sel.Name] = map[string]bool{}
						}
						funcs[sel.Sel.Name][name] = true
					}
				}
			}
			return true
		})
	}

	var gotExec []string
	for f := range execs {
		gotExec = append(gotExec, f)
	}
	sort.Strings(gotExec)
	if strings.Join(gotExec, ",") != strings.Join(execFiles, ",") {
		t.Errorf("files running processes: got %v, list says %v. Work in the task folder belongs to the server; if a file stopped, update execFiles.", gotExec, execFiles)
	}
	for fn, files := range funcs {
		var got []string
		for f := range files {
			got = append(got, f)
		}
		sort.Strings(got)
		if want := managerFuncs[fn]; strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("manager.%s called from %v, list says %v. Disk-touching manager functions belong to the server; update managerFuncs if this is a pure helper or a file stopped calling it.", fn, got, want)
		}
	}
	for fn := range managerFuncs {
		if funcs[fn] == nil {
			t.Errorf("manager.%s is no longer called; remove it from managerFuncs", fn)
		}
	}
	for pkg, want := range ownerSideImports {
		got := imports[pkg]
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("files importing internal/%s: got %v, list says %v. The window shouldn't take on new owner-side work; if a file stopped importing it, update ownerSideImports.", pkg, got, want)
		}
	}
}
