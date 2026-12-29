package work

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// Models can live on different servers; each server only ever sees its own key and models.
func TestModelsOnTwoServers(t *testing.T) {
	t.Setenv("CLOUD_KEY", "cloud-key")
	t.Setenv("LOCAL_KEY", "local-key")
	seen := map[string][]string{}
	serve := func(name string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Model string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			seen[name] = append(seen[name], body.Model+" "+r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"from %s"}}]}`, name)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	cloud, local := serve("cloud"), serve("local")
	cfg := Config{
		DataDir: t.TempDir(),
		LLM:     LLMConfig{BaseURL: cloud.URL + "/v1", Model: "big", APIKeyEnv: "CLOUD_KEY"},
		Models: []ModelSpec{
			{ID: "big", Label: "Big"},
			{ID: "big-fast"},
			{ID: "home", Label: "Home", BaseURL: local.URL + "/v1/", APIKeyEnv: "LOCAL_KEY"},
			{ID: "home-open", BaseURL: local.URL},
			{ID: "home-unset", BaseURL: local.URL, APIKeyEnv: "MISSING_KEY"},
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := cfg.SelectableModels(); len(got) != 5 || got[0].Label != "Big" || got[2].Label != "Home" {
		t.Fatalf("selectable = %+v", got)
	}
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	ctx := context.Background()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projects[0]}); err != nil {
		t.Fatal(err)
	}
	// One chat, switching between them.
	for _, model := range []string{"", "home", "home-open", "home-unset", "big-fast"} {
		if err := ag.SetModelEffort(ctx, model, ""); err != nil {
			t.Fatal(err)
		}
		if err := ag.Prompt(ctx, "hi"); err != nil {
			t.Fatal(err)
		}
		for done := false; !done; {
			select {
			case ev := <-ag.Events():
				if done = ev.Type == core.EventTurnDone; done && ev.Error != "" {
					t.Fatal(ev.Error)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("timed out")
			}
		}
	}
	if got := strings.Join(seen["cloud"], ","); got != "big Bearer cloud-key,big-fast Bearer cloud-key" {
		t.Errorf("cloud saw %q", got)
	}
	if got := strings.Join(seen["local"], ","); got != "home Bearer local-key,home-open ,home-unset " {
		t.Errorf("local saw %q", got)
	}

	for _, bad := range []ModelSpec{
		{ID: "x", APIKeyEnv: "LOCAL_KEY"},
		{ID: "x", BaseURL: "ftp://example.com"},
		{ID: "x", BaseURL: local.URL, APIKeyEnv: "not a name"},
		{ID: "big", BaseURL: local.URL},
	} {
		c := cfg
		c.Models = []ModelSpec{bad}
		if c.Validate() == nil {
			t.Errorf("%+v should be rejected", bad)
		}
	}
}
