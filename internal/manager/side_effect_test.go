package manager

import (
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func TestSideEffectGuardTokenAware(t *testing.T) {
	shouldMatch := []struct {
		name       string
		req        *core.InputRequest
		wantReason string
	}{
		{"rm -rf path", &core.InputRequest{Title: "Bash", Details: "rm -rf ./build"}, "rm -rf"},
		{"rm -fr variant", &core.InputRequest{Title: "Bash", Details: "rm -fr ./src"}, "rm -rf"},
		{"rm -r -f split", &core.InputRequest{Title: "Bash", Details: "rm -r -f /var/data"}, "rm -rf"},
		{"sudo rm -rf", &core.InputRequest{Title: "Bash", Details: "sudo rm -rf /etc/foo"}, "rm -rf"},
		{"rm --recursive --force", &core.InputRequest{Title: "Bash", Details: "rm --recursive --force ./dist"}, "rm -rf"},
		{"git push --force", &core.InputRequest{Title: "Bash", Details: "git -C repo push --force origin main"}, "git push --force"},
		{"git push -f", &core.InputRequest{Title: "Bash", Details: "git push -f origin main"}, "git push --force"},
		{"drop table SQL", &core.InputRequest{Title: "Bash", Details: "psql -c 'DROP TABLE users;'"}, "drop table"},
		{"send_email tool", &core.InputRequest{Title: "mcp: send_email", Details: "{}"}, "send_email"},
		{"commerce checkout title", &core.InputRequest{Title: "browser: checkout cart", Details: ""}, "checkout"},
	}
	for _, tc := range shouldMatch {
		reason, ok := sideEffectMatchReason(tc.req)
		if !ok || reason == "" {
			t.Errorf("%s: expected side-effect match, got ok=%v reason=%q", tc.name, ok, reason)
		}
		if tc.wantReason != "" && reason != tc.wantReason {
			t.Errorf("%s: reason=%q, want %q", tc.name, reason, tc.wantReason)
		}
	}

	shouldAllow := []struct {
		name string
		req  *core.InputRequest
	}{
		{"safe mktemp cleanup", &core.InputRequest{Title: "Bash", Details: `D=$(mktemp -d); trap 'rm -rf "$D"' EXIT; ssh host ls`}},
		{"safe /tmp subdir cleanup", &core.InputRequest{Title: "Bash", Details: "rm -rf /tmp/dxh-test-123"}},
		{"safe $TMPDIR cleanup", &core.InputRequest{Title: "Bash", Details: "rm -rf $TMPDIR/build-cache"}},
		{"file path with checkout", &core.InputRequest{Title: "Read", Details: "internal/checkout/handler.go"}},
		{"git checkout branch", &core.InputRequest{Title: "Bash", Details: "git checkout -b feat/foo"}},
		{"normal rm single file", &core.InputRequest{Title: "Bash", Details: "rm -f foo.tmp"}},
		{"normal git push", &core.InputRequest{Title: "Bash", Details: "git push origin feature"}},
	}
	for _, tc := range shouldAllow {
		if reason, ok := sideEffectMatchReason(tc.req); ok {
			t.Errorf("%s: unexpected side-effect false positive (reason=%q) on %+v", tc.name, reason, tc.req)
		}
	}
}

// TestSideEffectGuardSeesThroughWrappers: a destructive command wrapped in a shell, a
// wrapper or a substitution still prompts (codex runs every command as /bin/zsh -lc '…'),
// while the same wrappers around harmless or temp-cleanup commands don't.
func TestSideEffectGuardSeesThroughWrappers(t *testing.T) {
	prompt := map[string]string{
		`/bin/zsh -lc 'rm -rf ~/proj'`:                                    "rm -rf",
		`bash -c "rm -rf src"`:                                            "rm -rf",
		`find . -name '*.o' | xargs rm -rf`:                               "rm -rf",
		`timeout 5 rm -rf build`:                                          "rm -rf",
		`(rm -rf build)`:                                                  "rm -rf",
		`{ rm -rf build; }`:                                               "rm -rf",
		`find . -exec rm -rf {} +`:                                        "rm -rf",
		`find . -type d -execdir rm -rf {} \;`:                            "rm -rf",
		`echo $(rm -rf build)`:                                            "rm -rf",
		"echo `rm -rf build`":                                             "rm -rf",
		`bash -lc 'git push --force origin main'`:                         "git push --force",
		`sudo -u root bash -c 'rm -rf /srv/app'`:                          "rm -rf",
		`nice -n 10 rm -rf build`:                                         "rm -rf",
		`eval "rm -rf build"`:                                             "rm -rf",
		`ssh deploy@host 'rm -rf /srv/app'`:                               "rm -rf",
		`if true; then rm -rf build; fi`:                                  "rm -rf",
		`/bin/zsh -lc 'rm -rf build' — Clean the build`:                   "rm -rf",
		`bash -c "sh -c 'git push -f origin main'"`:                       "git push --force",
		`python3 -c "import os; os.system('rm -rf build')"`:               "rm -rf",           // backstop
		`node -e "require('child_process').execSync('git push --force')"`: "git push --force", // backstop
	}
	for cmd, want := range prompt {
		reason, ok := sideEffectMatchReason(&core.InputRequest{Title: "Approve command", Details: cmd})
		if !ok || reason != want {
			t.Errorf("%s: got ok=%v reason=%q, want %q", cmd, ok, reason, want)
		}
	}
	allow := []string{
		`/bin/zsh -lc 'ls -la'`,
		`bash -c 'rm -rf /tmp/dxh-x'`,
		`D=$(mktemp -d) && bash -c "rm -rf $D"`,
		`timeout 5 go test ./...`,
		`find . -name '*.go' -exec gofmt -l {} +`,
		`git ls-files | xargs wc -l`,
		`(cd web && npm run build)`,
		`echo $(git rev-parse HEAD)`,
		`/bin/zsh -lc 'git push origin feature'`,
	}
	for _, cmd := range allow {
		if reason, ok := sideEffectMatchReason(&core.InputRequest{Title: "Approve command", Details: cmd}); ok {
			t.Errorf("%s: unexpected prompt (reason %q)", cmd, reason)
		}
	}
}

// TestShellScanUnwraps checks the parser on its own, without the literal backstop, so each
// wrapper is really read (and `rm -r -f`, which the backstop's literal misses, is caught).
func TestShellScanUnwraps(t *testing.T) {
	for _, cmd := range []string{
		`/bin/zsh -lc 'rm -r -f ~/proj'`,
		`find . -name '*.o' | xargs -0 rm -r -f`,
		`timeout -s KILL 5 rm -r -f build`,
		`(rm -r -f build)`,
		`{ rm -r -f build; }`,
		`find . -exec rm -r -f {} +`,
		`echo $(rm -r -f build)`,
		"echo `rm -r -f build`",
		`diff <(rm -r -f build) other`,
		`ssh -p 22 deploy@host 'rm -r -f /srv/app'`,
		`eval "rm -r -f build"`,
		`if true; then rm -r -f build; fi`,
		`nice -n 10 rm -r -f build`,
		`git -C repo push --force-with-lease`,
	} {
		sc := &shellScan{vars: map[string]bool{}}
		if _, ok := sc.scan(cmd); !ok {
			t.Errorf("the parser should see the destructive command in %s", cmd)
		}
		if _, ok := sideEffectMatchReason(&core.InputRequest{Title: "Approve command", Details: cmd}); !ok {
			t.Errorf("the guard should prompt for %s", cmd)
		}
	}
}

func TestRedactEventForPersistence(t *testing.T) {
	ev := core.Event{
		Type:     core.EventToolActivity,
		ToolInfo: `OPENAI_API_KEY=sk-proj-1234567890abcdefghij123456 curl -H "Authorization: Bearer super_secret_token_987654321" https://alice:myS3cr3t@api.example.com`,
		InputReq: &core.InputRequest{
			ID:      "p1",
			Title:   "Bash",
			Details: "GITHUB_TOKEN=ghp_1234567890abcdefghijklmnop\n-----BEGIN RSA PRIVATE KEY-----\nabc123\n-----END RSA PRIVATE KEY-----",
		},
	}
	red := redactEventForPersistence(ev)
	for _, leaked := range []string{"sk-proj-1234567890abcdefghij123456", "super_secret_token_987654321", "myS3cr3t", "ghp_1234567890abcdefghijklmnop", "abc123"} {
		if strings.Contains(red.ToolInfo, leaked) || strings.Contains(red.InputReq.Details, leaked) {
			t.Fatalf("secret %q leaked after redaction:\nToolInfo=%s\nDetails=%s", leaked, red.ToolInfo, red.InputReq.Details)
		}
	}
	// Original event must not be mutated in place.
	if !strings.Contains(ev.InputReq.Details, "ghp_1234567890") {
		t.Fatal("redactEventForPersistence mutated original InputReq")
	}
}
