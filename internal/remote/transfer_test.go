package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
)

func TestFileUpload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var uploads fileUploads
	defer uploads.cancelAll()
	msg := ClientEnvelope{ItemID: "1", Name: "../../Q3 budget.pdf", Chunk: &FileChunk{Size: 6, Data: []byte("%PDF")}}
	if path, err := uploads.write("a", msg); err != nil || path != "" {
		t.Fatalf("premature upload result %q: %v", path, err)
	}
	msg.Chunk = &FileChunk{Offset: 4, Size: 6, Data: []byte{0, 255}}
	if _, err := uploads.write("b", msg); err == nil {
		t.Fatal("resumed a different client's upload")
	}
	msg.Chunk.Offset = 3
	if _, err := uploads.write("a", msg); err == nil {
		t.Fatal("overlapping ranges accepted")
	}
	msg.Chunk.Offset = 4
	path, err := uploads.write("a", msg)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != filepath.Join(home, ".dxh", "remote-uploads") || !strings.HasSuffix(path, "-Q3_budget.pdf") {
		t.Fatalf("wrong upload path %q", path)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file permissions: %v, %v", info, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "%PDF\x00\xff" {
		t.Fatalf("upload contents %q: %v", b, err)
	}
	for _, c := range []*FileChunk{nil, {Size: maxTransferBytes + 1, Data: []byte{0}}, {Size: 2, Data: []byte{0, 1, 2}}, {Size: transferChunkBytes + 1, Data: make([]byte, transferChunkBytes+1)}} {
		if _, err := uploads.write("a", ClientEnvelope{ItemID: "2", Chunk: c}); err == nil {
			t.Fatal("bad chunk accepted")
		}
	}
	msg.Chunk = &FileChunk{Size: 3, Data: []byte("ab")}
	if _, err := uploads.write("a", msg); err != nil {
		t.Fatal(err)
	}
	uploads.cancel("a")
	remaining, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(remaining) != 1 || remaining[0].Name() != filepath.Base(path) {
		t.Fatalf("partial upload left behind: %v, %v", remaining, err)
	}
}

func TestDownloadOriginal(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	roots := []string{root}
	path := filepath.Join(root, "long.txt")
	raw := bytes.Repeat([]byte("line\r\n"), 100000)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := readFileForRemote(t.Context(), path, root, roots, nil)
	if err != nil || !preview.Truncated {
		t.Fatalf("expected partial preview: %v", err)
	}
	var got []byte
	revision := ""
	for int64(len(got)) < preview.Size {
		part, err := downloadChunk(path, roots, &FileChunk{Offset: int64(len(got)), Size: preview.Size, Revision: revision})
		if err != nil {
			t.Fatal(err)
		}
		if len(part.Data) == 0 {
			t.Fatal("empty chunk before the end of the file")
		}
		revision = part.Revision
		got = append(got, part.Data...)
	}
	if !bytes.Equal(got, raw) {
		t.Fatal("download changed original bytes")
	}
	if _, err := downloadChunk(path, roots, &FileChunk{Size: preview.Size, Offset: 1, Revision: "stale"}); err == nil {
		t.Fatal("stale revision accepted")
	}
	outside := filepath.Join(t.TempDir(), "outside")
	private := filepath.Join(root, ".dxh", "private")
	if err := os.MkdirAll(filepath.Dir(private), 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{outside, private} {
		if err := os.WriteFile(p, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{outside, private, link} {
		if _, err := downloadChunk(p, roots, &FileChunk{Size: preview.Size}); err == nil {
			t.Fatalf("unexpected download of %s", p)
		}
	}
}

// Full encrypted chunks must fit every frame limit between the phone and host.
func TestFileTransferThroughRelay(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	mgr := newTestManager(t)
	cwd := t.TempDir()
	task, err := mgr.CreateTask("files", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	agent, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL, DefaultTaskID: task.ID, DefaultCwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()
	tunnelID, secret := parseShareURL(t, waitConnected(t, agent).ShareURL)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURLFor(ts, "/ws/client?tunnel="+tunnelID), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(MaxClientFrameBytes)
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret), E2E: true}); err != nil {
		t.Fatal(err)
	}
	if ok := waitForClientType(t, conn, "auth_ok", nil); !ok.E2E {
		t.Fatal("relay did not negotiate encryption")
	}
	key := DeriveE2EKey(secret)
	request := func(msg ClientEnvelope) ClientEnvelope {
		t.Helper()
		plain, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		iv, ct, err := EncryptE2E(key, plain)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "e2e", IV: iv, CT: ct}); err != nil {
			t.Fatal(err)
		}
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var env ClientEnvelope
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Fatal(err)
			}
			if env.Type != "e2e" {
				continue
			}
			if plain, err = DecryptE2E(key, env.IV, env.CT); err != nil {
				t.Fatal(err)
			}
			env = ClientEnvelope{}
			if err := json.Unmarshal(plain, &env); err != nil {
				t.Fatal(err)
			}
			if env.Type == "file_result" && env.ReqID == msg.ReqID {
				if !env.OK {
					t.Fatalf("%s: %s", msg.Type, env.Error)
				}
				return env
			}
		}
	}

	raw := bytes.Repeat([]byte{0, 0xff, '\r', '\n', 'x'}, (transferChunkBytes+1000)/5)
	size := int64(len(raw))
	first := request(ClientEnvelope{Type: "upload_file", ReqID: "u1", ItemID: "up", Name: "a.bin", Chunk: &FileChunk{Size: size, Data: raw[:transferChunkBytes]}})
	if first.Path != "" {
		t.Fatalf("path returned before the upload finished: %q", first.Path)
	}
	done := request(ClientEnvelope{Type: "upload_file", ReqID: "u2", ItemID: "up", Name: "a.bin", Chunk: &FileChunk{Size: size, Offset: transferChunkBytes, Data: raw[transferChunkBytes:]}})
	if got, err := os.ReadFile(done.Path); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("uploaded bytes differ: %v", err)
	}

	path := filepath.Join(cwd, "a.bin")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	a := request(ClientEnvelope{Type: "download_file", ReqID: "d1", TaskID: task.ID, Path: path, Chunk: &FileChunk{Size: size}})
	b := request(ClientEnvelope{Type: "download_file", ReqID: "d2", TaskID: task.ID, Path: path, Chunk: &FileChunk{Size: size, Offset: int64(len(a.Chunk.Data)), Revision: a.Chunk.Revision}})
	if len(a.Chunk.Data) != transferChunkBytes || !bytes.Equal(append(a.Chunk.Data, b.Chunk.Data...), raw) {
		t.Fatal("downloaded bytes differ")
	}
}
