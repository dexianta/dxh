package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func authServer(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	t.Cleanup(server.Close)
	return server, &seen
}

func typeInto(m *Model, text string) {
	if text != "" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
}

// A key entered in the form is kept in dxh's database: not on screen, not in connections.json,
// and it's what the connection sends. $NAME reads an environment variable instead.
func TestAddedConnectionKeepsItsKeyInTheDatabase(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 110, 30
	t.Cleanup(m.Close)
	server, seen := authServer(t)
	path := filepath.Join(t.TempDir(), "connections.json")
	t.Setenv("DXH_CATALOG_CONNECTIONS", path)

	m.openConnectionPicker(catalogConnectionSetting)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	typeInto(m, "Local")
	typeInto(m, server.URL+"/v1")
	typeInto(m, "small")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("sk-secret-123")})
	if view := stripANSI(m.View()); strings.Contains(view, "sk-secret-123") || !strings.Contains(view, "•••••••••••••") {
		t.Fatalf("the key should be masked while typed:\n%s", view)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	file, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(file), "sk-secret") || strings.Contains(string(file), "api_key_env") {
		t.Fatalf("connections.json should hold no key: %s (%v)", file, err)
	}
	if got := m.mgr.Setting(connectionKeySetting("Local")); got != "sk-secret-123" {
		t.Fatalf("the key should be saved in dxh's database, got %q", got)
	}
	_, conn, err := m.selectedLLMProvider(catalogConnectionSetting)
	if err != nil || conn.Name != "Local" {
		t.Fatalf("the new connection should be selected: %+v %v", conn, err)
	}
	if _, err := conn.synthesize(context.Background(), "hi"); err != nil || (*seen)[0] != "Bearer sk-secret-123" {
		t.Fatalf("the saved key should be sent: %v %v", *seen, err)
	}

	m.openConnectionPicker(catalogConnectionSetting)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	typeInto(m, "FromEnv")
	typeInto(m, server.URL+"/v1")
	typeInto(m, "small")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("$DXH_FORM_TEST_KEY")})
	if view := stripANSI(m.View()); !strings.Contains(view, "$DXH_FORM_TEST_KEY") {
		t.Fatalf("an environment variable name isn't secret and should show:\n%s", view)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	list, err := catalogConnections()
	if err != nil || len(list) != 2 || list[1].APIKeyEnv != "DXH_FORM_TEST_KEY" || m.mgr.Setting(connectionKeySetting("FromEnv")) != "" {
		t.Fatalf("$NAME should be saved as api_key_env, with no key in the database: %+v %v", list, err)
	}
}

// An environment variable named in connections.json wins over a saved key; without it, the
// saved key is used, so a dxh started before the variable was set still works.
func TestConnectionKeyPrefersTheEnvironmentThenTheDatabase(t *testing.T) {
	m := newSearchTestModel(t)
	t.Cleanup(m.Close)
	server, seen := authServer(t)
	t.Setenv("DXH_CATALOG_CONNECTIONS", writeCatalogFixture(t, "connections.json",
		`[{"name":"Remote","base_url":"`+server.URL+`/v1","model":"m","api_key_env":"DXH_ENV_FIRST_KEY"}]`))
	if err := m.mgr.SaveSetting(catalogConnectionSetting+"_choice", `{"connection":"Remote"}`); err != nil {
		t.Fatal(err)
	}
	call := func() error {
		_, conn, err := m.selectedLLMProvider(catalogConnectionSetting)
		if err != nil {
			return err
		}
		_, err = conn.synthesize(context.Background(), "hi")
		return err
	}
	t.Setenv("DXH_ENV_FIRST_KEY", "")
	if err := call(); err == nil || !strings.Contains(err.Error(), "no API key is saved for Remote") {
		t.Fatalf("with neither, the error should say so: %v", err)
	}
	if err := m.mgr.SaveSetting(connectionKeySetting("Remote"), "saved-key"); err != nil {
		t.Fatal(err)
	}
	if err := call(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DXH_ENV_FIRST_KEY", "env-key")
	if err := call(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*seen, ","); got != "Bearer saved-key,Bearer env-key" {
		t.Fatalf("expected the saved key, then the environment's, got %s", got)
	}
}
