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
	"peer_cmd.go":     21,
	"remote_panel.go": 1,
}

// ownerSideImports lists the files that still import packages which belong with the session
// owner rather than the window.
var ownerSideImports = map[string][]string{
	"store":   {"app.go", "local_owner.go", "peer_cmd.go"},
	"peer":    {"app.go", "peer_cmd.go", "peer_view.go", "remote_panel.go"},
	"remote":  {"app.go", "peer_cmd.go", "remote_panel.go"},
	"adapter": {"app.go", "btw.go", "catalog_connection.go", "catalog_insights.go", "catalog_topics.go"},
}

func TestTUIReachesManagerOnlyThroughLocalOwner(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	uses := map[string]int{}
	imports := map[string][]string{}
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
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "localManager" || sel.Sel.Name == "localStore") && len(x.Args) == 0 {
					uses[name]++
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
	for pkg, want := range ownerSideImports {
		got := imports[pkg]
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("files importing internal/%s: got %v, list says %v. The window shouldn't take on new owner-side work; if a file stopped importing it, update ownerSideImports.", pkg, got, want)
		}
	}
}
