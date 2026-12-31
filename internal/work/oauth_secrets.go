package work

import (
	"crypto/rand"
	"encoding/hex"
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

func saveStoredOAuthClient(serverDataDir, key, clientID, clientSecret string) error {
	key = normalizeOAuthProviderKey(key)
	if key == "" {
		return errors.New("invalid OAuth provider key")
	}
	if strings.TrimSpace(serverDataDir) == "" {
		return errors.New("server data_dir unavailable")
	}
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	if clientID == "" && clientSecret == "" {
		return nil
	}

	oauthSecretsMu.Lock()
	defer oauthSecretsMu.Unlock()

	if err := os.MkdirAll(serverDataDir, 0o700); err != nil {
		return fmt.Errorf("create server data dir: %w", err)
	}
	sf, err := readOAuthSecretsFileLocked(serverDataDir)
	if err != nil {
		return err
	}
	if sf.Clients == nil {
		sf.Clients = make(map[string]storedOAuthClient)
	}
	cur := sf.Clients[key]
	if clientID != "" {
		cur.ClientID = clientID
	}
	if clientSecret != "" {
		cur.ClientSecret = clientSecret
	}
	sf.Clients[key] = cur

	payload, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	root, err := os.OpenRoot(serverDataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if fi, err := root.Lstat(oauthSecretsFileName); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
			return fmt.Errorf("refusing to overwrite non-regular %s", oauthSecretsFileName)
		}
	}

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return err
	}
	tmpName := ".oauth_secrets.tmp." + hex.EncodeToString(rnd[:])
	f, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create temp %s: %w", oauthSecretsFileName, err)
	}
	if _, err := f.Write(payload); err != nil {
		_ = f.Close()
		_ = root.Remove(tmpName)
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpName)
		return err
	}
	if err := root.Rename(tmpName, oauthSecretsFileName); err != nil {
		_ = root.Remove(tmpName)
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
