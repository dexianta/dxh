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

// localOwnerUses counts calls to localManager()/localStore(), the only way to the concrete
// manager, per file.
var localOwnerUses = map[string]int{
	"local_owner.go":  3, // the helpers themselves
	"peer_cmd.go":     15,
	"remote_panel.go": 1,
}

// ownerSideImports lists the files that still import packages which belong with the session
// owner rather than the window.
var ownerSideImports = map[string][]string{
	"store":   {"app.go", "local_owner.go", "peer_cmd.go"},
	"peer":    {"app.go", "peer_cmd.go", "peer_view.go", "remote_panel.go"},
	"remote":  {"app.go", "peer_cmd.go", "remote_panel.go"},
	"adapter": {"app.go", "btw.go", "catalog_connection.go", "catalog_insights.go", "catalog_topics.go"},
	// discover is fine for its static tables (model lists, profiles); scanning the harness
	// stores on disk belongs to the server. Each file here needs sorting into one or the other.
	"discover": {"app.go", "btw.go", "catalog_brief_data.go", "catalog_cockpit.go", "catalog_connection.go", "catalog_folder_search.go", "catalog_insights.go", "catalog_insights_data.go", "connection_picker.go", "harness_updates.go", "peer_cmd.go", "permissions_panel.go", "prose.go", "review_cmd.go", "skills_panel.go", "usage_panel.go"},
}

// execFiles run processes. Clipboard, opening links and the native-CLI hand-off stay in the
// window; git, shell commands and notifications move to the server (docs/server.md §5.1).
var execFiles = []string{"attachments.go", "copy_find.go", "diff_panel.go", "file_picker.go", "git_status.go", "markdown.go", "notify.go", "review_cmd.go", "shell_cmd.go", "update_cmd.go"}

// managerFuncs are package-level manager functions the window calls, by file. Pure helpers
// (parsing, names, path predicates) can stay; the ones that read the disk — PreflightFork,
// ResolveProjectRootForCwd, WorktreeContainerDir — move behind backend.Backend.
var managerFuncs = map[string][]string{
	"DefaultForkName":          {"app.go"},
	"IsIsolatedRemoteForkPath": {"catalog_cockpit.go"},
	"MatchesDirScope":          {"app.go"},
	"OutsideForkWorktreeRoot":  {"catalog_cockpit.go"},
	"ParseSubagentArgs":        {"app.go"},
	"ParseSubagentCommand":     {"app.go"},
	"PreflightFork":            {"fork_cmd.go", "peer_cmd.go"},
	"ResolveProjectRootForCwd": {"catalog_cockpit.go"},
	"WorktreeContainerDir":     {"app.go"},
}

func TestTUIReachesManagerOnlyThroughLocalOwner(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	uses := map[string]int{}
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
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "manager" && x.Sel.Name == "Manager" && name != "local_owner.go" {
					t.Errorf("%s: names manager.Manager; use m.mgr (backend.Backend), or localManager() for a feature that must run next to the manager", fset.Position(x.Pos()))
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				if (sel.Sel.Name == "localManager" || sel.Sel.Name == "localStore") && len(x.Args) == 0 {
					uses[name]++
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
			case *ast.FuncDecl:
				if x.Name.Name == "localManager" || x.Name.Name == "localStore" {
					uses[name]++ // count the definitions too, so local_owner.go is pinned like the rest
				}
			}
			return true
		})
	}

	for name, got := range uses {
		if want := localOwnerUses[name]; got != want {
			t.Errorf("%s: %d uses of localManager()/localStore(), the list says %d. New features must go through backend.Backend; if you removed uses, lower the count in localOwnerUses.", name, got, want)
		}
	}
	for name, want := range localOwnerUses {
		if _, ok := uses[name]; !ok && want != 0 {
			t.Errorf("%s: no longer uses localManager()/localStore(); remove it from localOwnerUses", name)
		}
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
