package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTUIFlags_ScopeDirVariants(t *testing.T) {
	base := t.TempDir()
	proj := filepath.Join(base, "my-repo")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(base, "not-a-dir.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	wdClean := filepath.Clean(wd)

	cases := []struct {
		name      string
		args      []string
		wantScope string
		wantNoAtt bool
		wantDB    string
		wantErr   bool
	}{
		{name: "no args", args: nil, wantScope: ""},
		{name: "positional dot", args: []string{"."}, wantScope: wdClean},
		{name: "positional path", args: []string{proj}, wantScope: filepath.Clean(proj)},
		{name: "positional path with trailing flag", args: []string{proj, "--no-attach"}, wantScope: filepath.Clean(proj), wantNoAtt: true},
		{name: "flag before positional", args: []string{"--no-attach", proj}, wantScope: filepath.Clean(proj), wantNoAtt: true},
		{name: "dir flag defaults to cwd", args: []string{"--dir"}, wantScope: wdClean},
		{name: "dir flag before another flag defaults to cwd", args: []string{"--dir", "--no-attach"}, wantScope: wdClean, wantNoAtt: true},
		{name: "dir flag with path", args: []string{"--dir", proj}, wantScope: filepath.Clean(proj)},
		{name: "dir equals path", args: []string{"--dir=" + proj}, wantScope: filepath.Clean(proj)},
		{name: "short C flag with path", args: []string{"-C", proj}, wantScope: filepath.Clean(proj)},
		{name: "short C flag defaults to cwd", args: []string{"-C"}, wantScope: wdClean},
		{name: "dir with custom db", args: []string{"--dir", proj, "--db", "/tmp/custom.db"}, wantScope: filepath.Clean(proj), wantDB: "/tmp/custom.db"},
		{name: "file rejected", args: []string{filePath}, wantErr: true},
		{name: "missing dir rejected", args: []string{filepath.Join(base, "does-not-exist")}, wantErr: true},
		{name: "cannot combine dir flag and positional", args: []string{"--dir", proj, "."}, wantErr: true},
		{name: "duplicate dir flag rejected", args: []string{"--dir", proj, "--dir", base}, wantErr: true},
		{name: "unknown flag rejected", args: []string{"--bogus"}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseTUIFlags(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for args %v, got %+v", tc.args, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseTUIFlags(%v) error: %v", tc.args, err)
			}
			if got.scopeDir != tc.wantScope {
				t.Fatalf("scopeDir = %q, want %q", got.scopeDir, tc.wantScope)
			}
			if got.noAttach != tc.wantNoAtt {
				t.Fatalf("noAttach = %v, want %v", got.noAttach, tc.wantNoAtt)
			}
			if got.dbPath != tc.wantDB {
				t.Fatalf("dbPath = %q, want %q", got.dbPath, tc.wantDB)
			}
		})
	}
}

func TestIsTUILaunchArg(t *testing.T) {
	dir := t.TempDir()
	if !isTUILaunchArg(".") || !isTUILaunchArg("..") || !isTUILaunchArg(dir) || !isTUILaunchArg("--dir") {
		t.Fatalf("expected directory and TUI flags to launch TUI")
	}
	for _, sub := range []string{"sessions", "ps", "discover", "status", "version", "-h", "--help", "-v", "--version", "nonexistent-typo-cmd"} {
		if isTUILaunchArg(sub) {
			t.Fatalf("expected %q NOT to launch TUI", sub)
		}
	}
}

func TestScopedDBPath_IsolatedAndDeterministic(t *testing.T) {
	defaultDB := "/Users/demo/.dxh/dxh.db"
	a := scopedDBPath(defaultDB, "/Users/demo/code/dxh")
	a2 := scopedDBPath(defaultDB, "/Users/demo/code/dxh/")
	b := scopedDBPath(defaultDB, "/Users/demo/code/other")
	if a != a2 {
		t.Fatalf("expected clean paths to share DB: %q vs %q", a, a2)
	}
	if a == b {
		t.Fatalf("expected distinct folders to get distinct DBs: %q", a)
	}
	if !strings.HasPrefix(a, "/Users/demo/.dxh/scoped/dxh-") || !strings.HasSuffix(a, "/dxh.db") {
		t.Fatalf("unexpected scoped DB path: %q", a)
	}
}
