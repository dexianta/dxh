package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
)

const oauthSecretsFileName = "oauth_secrets.json"

var oauthProviderKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

// OAuthProviderStatus is the non-secret summary returned to the bootstrap admin UI so it can
// show whether a provider (e.g. "google" or "slack") already has credentials saved on the server.
type OAuthProviderStatus struct {
	Configured   bool   `json:"configured"`
	HasSecret    bool   `json:"has_secret,omitempty"`
	ClientIDHint string `json:"client_id_hint,omitempty"`
	Source       string `json:"source,omitempty"` // "saved" | "env"
}

type storedOAuthClient struct {
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
}

type oauthSecretsFile struct {
	Version int                          `json:"version"`
	Clients map[string]storedOAuthClient `json:"clients,omitempty"`
}

var oauthSecretsMu sync.Mutex

func normalizeOAuthProviderKey(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	if !oauthProviderKeyRe.MatchString(k) {
		return ""
	}
	return k
}

func maskOAuthClientID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if len(id) < 2 {
		return "…"
	}
	if len(id) <= 14 {
		if len(id) <= 6 {
			return id[:2] + "…"
		}
		return id[:4] + "…" + id[len(id)-3:]
	}
	if suffixIdx := strings.Index(id, ".apps.googleusercontent.com"); suffixIdx > 6 {
		return id[:6] + "….apps.googleusercontent.com"
	}
	return id[:6] + "…" + id[len(id)-4:]
}

func envFallbackOAuthCredentials(provider string) (clientID, clientSecret string) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "google":
		for _, k := range []string{"GOOGLE_OAUTH_CLIENT_ID", "GOOGLE_CLIENT_ID"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				clientID = v
				break
			}
		}
		for _, k := range []string{"GOOGLE_OAUTH_CLIENT_SECRET", "GOOGLE_CLIENT_SECRET"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				clientSecret = v
				break
			}
		}
	case "slack":
		for _, k := range []string{"SLACK_OAUTH_CLIENT_ID", "SLACK_CLIENT_ID"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				clientID = v
				break
			}
		}
		for _, k := range []string{"SLACK_OAUTH_CLIENT_SECRET", "SLACK_CLIENT_SECRET"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				clientSecret = v
				break
			}
		}
	}
	return clientID, clientSecret
}

func readOAuthSecretsFileLocked(serverDataDir string) (oauthSecretsFile, error) {
	if strings.TrimSpace(serverDataDir) == "" {
		return oauthSecretsFile{Version: 1}, nil
	}
	root, err := os.OpenRoot(serverDataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return oauthSecretsFile{Version: 1}, nil
		}
		return oauthSecretsFile{}, err
	}
	defer root.Close()

	fi, err := root.Lstat(oauthSecretsFileName)
	if err != nil {
		if os.IsNotExist(err) {
			return oauthSecretsFile{Version: 1}, nil
		}
		return oauthSecretsFile{}, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
		return oauthSecretsFile{}, fmt.Errorf("%s must be a regular file", oauthSecretsFileName)
	}
	f, err := root.Open(oauthSecretsFileName)
	if err != nil {
		return oauthSecretsFile{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return oauthSecretsFile{}, err
	}
	var sf oauthSecretsFile
	if len(data) > 0 {
		if err := json.Unmarshal(data, &sf); err != nil {
			return oauthSecretsFile{}, fmt.Errorf("parse %s: %w", oauthSecretsFileName, err)
		}
	}
	if sf.Version == 0 {
		sf.Version = 1
	}
	if sf.Clients == nil {
		sf.Clients = make(map[string]storedOAuthClient)
	}
	return sf, nil
}

func loadStoredOAuthClient(serverDataDir, key string) (storedOAuthClient, bool) {
	key = normalizeOAuthProviderKey(key)
	if key == "" || strings.TrimSpace(serverDataDir) == "" {
		return storedOAuthClient{}, false
	}
	oauthSecretsMu.Lock()
	defer oauthSecretsMu.Unlock()
	sf, err := readOAuthSecretsFileLocked(serverDataDir)
	if err != nil {
		return storedOAuthClient{}, false
	}
	c, ok := sf.Clients[key]
	return c, ok
}

type oauthClientChange struct {
	dir, key      string
	before, after storedOAuthClient
}

func stageOAuthClient(dir, key, id, secret string) (*oauthClientChange, error) {
	key = normalizeOAuthProviderKey(key)
	if key == "" || strings.TrimSpace(dir) == "" {
		return nil, errors.New("invalid OAuth provider or server data directory")
	}
	oauthSecretsMu.Lock()
	defer oauthSecretsMu.Unlock()
	sf, err := readOAuthSecretsFileLocked(dir)
	if err != nil {
		return nil, err
	}
	c := &oauthClientChange{dir: dir, key: key, before: sf.Clients[key], after: sf.Clients[key]}
	if id = strings.TrimSpace(id); id != "" {
		c.after.ClientID = id
	}
	if secret = strings.TrimSpace(secret); secret != "" {
		c.after.ClientSecret = secret
	}
	return c, nil
}

// commit holds the provider lock across both atomic replacements. No reader
// can see temporary credentials if the catalog write fails.
func (c *oauthClientChange) commit(publish func() error) error {
	if c == nil {
		return publish()
	}
	oauthSecretsMu.Lock()
	defer oauthSecretsMu.Unlock()
	sf, err := readOAuthSecretsFileLocked(c.dir)
	if err != nil {
		return err
	}
	if sf.Clients[c.key] != c.before {
		return errors.New("OAuth credentials changed during setup; retry")
	}
	if sf.Clients == nil {
		sf.Clients = make(map[string]storedOAuthClient)
	}
	sf.Clients[c.key] = c.after
	payload, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	if len(payload)+1 > 256<<10 {
		return errors.New("OAuth credential store too large")
	}
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	original, err := root.ReadFile(oauthSecretsFileName)
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		return err
	}
	if err := writeRootFileAtomic(root, oauthSecretsFileName, append(payload, '\n'), 0600); err != nil {
		return err
	}
	if err := publish(); err != nil {
		var rollback error
		if missing {
			rollback = root.Remove(oauthSecretsFileName)
		} else {
			rollback = writeRootFileAtomic(root, oauthSecretsFileName, original, 0600)
		}
		if rollback != nil {
			return errors.Join(err, fmt.Errorf("restore OAuth credentials: %w", rollback))
		}
		return err
	}
	return nil
}

// OAuthProviderStatuses returns non-secret readiness hints for known and saved OAuth providers
// (e.g. "google", "slack") so the admin UI can reuse shared credentials with one click.
func (m *AdminManager) OAuthProviderStatuses() map[string]OAuthProviderStatus {
	out := make(map[string]OAuthProviderStatus)
	if m == nil {
		return out
	}
	serverDir := m.baseCfg.serverRootDataDir()
	oauthSecretsMu.Lock()
	sf, _ := readOAuthSecretsFileLocked(serverDir)
	oauthSecretsMu.Unlock()

	keys := map[string]bool{"google": true, "slack": true}
	for k := range sf.Clients {
		keys[k] = true
	}
	for k := range keys {
		saved := sf.Clients[k]
		envID, envSec := envFallbackOAuthCredentials(k)
		cid := saved.ClientID
		csec := saved.ClientSecret
		src := ""
		if cid != "" || csec != "" {
			src = "saved"
		}
		if cid == "" && envID != "" {
			cid = envID
			if src == "" {
				src = "env"
			}
		}
		if csec == "" && envSec != "" {
			csec = envSec
			if src == "" {
				src = "env"
			}
		}
		out[k] = OAuthProviderStatus{
			Configured:   cid != "" && csec != "",
			HasSecret:    csec != "",
			ClientIDHint: maskOAuthClientID(cid),
			Source:       src,
		}
	}
	return out
}
