package remote

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVoiceLimits(t *testing.T) {
	msg := ClientEnvelope{Type: "transcribe", Kind: "webm", ReqID: strings.Repeat("x", 128), Audio: make([]byte, maxVoiceBytes)}
	body, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	iv, ct, err := EncryptE2E(DeriveE2EKey("sample"), body)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := json.Marshal(ClientEnvelope{Type: "e2e", IV: iv, CT: ct})
	if err != nil || len(frame) > MaxClientFrameBytes {
		t.Fatalf("encrypted frame %d bytes: %v", len(frame), err)
	}

	for _, bad := range []ClientEnvelope{
		{Kind: "webm"}, {Kind: "mp4", Audio: make([]byte, maxVoiceBytes+1)},
		{Kind: "-anything", Audio: []byte("file")},
	} {
		if _, err := transcribe(t.Context(), bad.Kind, bad.Audio); err == nil {
			t.Fatal("invalid voice request accepted")
		}
	}
}

func TestVoicePCM(t *testing.T) {
	pcm := make([]byte, voiceRate*2)
	if audible(pcm) {
		t.Fatal("silence passed the audio gate")
	}
	binary.LittleEndian.PutUint16(pcm[128:], 0x8000)
	if !audible(pcm) {
		t.Fatal("negative sample ignored")
	}
	wav := voiceWAV(pcm)
	if string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " ||
		binary.LittleEndian.Uint32(wav[4:]) != uint32(len(wav)-8) ||
		binary.LittleEndian.Uint32(wav[24:]) != 16000 ||
		binary.LittleEndian.Uint32(wav[40:]) != uint32(len(pcm)) || !bytes.Equal(wav[44:], pcm) {
		t.Fatal("malformed whisper input")
	}
}

func TestVoiceJobOwnership(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := &Agent{
		ctx: t.Context(), voice: &voiceJob{"phone", "clip", cancel},
		e2eClients: map[string]bool{"phone": true, "other": true},
		wsSendQ:    newBoundedQueue(4, 4096),
	}
	a.handleVoice("other", ClientEnvelope{Type: "cancel_transcription", ReqID: "clip"})
	a.handleVoice("phone", ClientEnvelope{Type: "cancel_transcription", ReqID: "old"})
	a.handleVoice("legacy", ClientEnvelope{Type: "transcribe", ReqID: "unencrypted"})
	if ctx.Err() != nil || a.wsSendQ.Len() != 0 {
		t.Fatal("unrelated or insecure request affected the job")
	}
	a.handleVoice("other", ClientEnvelope{Type: "transcribe", ReqID: "busy"})
	if a.wsSendQ.Len() != 1 || ctx.Err() != nil {
		t.Fatal("busy host should decline second request")
	}
	a.handleVoice("phone", ClientEnvelope{Type: "cancel_transcription", ReqID: "clip"})
	if ctx.Err() == nil {
		t.Fatal("own request did not cancel")
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	a.voice = &voiceJob{"phone", "next", cancel}
	a.forgetClientLocked("phone")
	if ctx.Err() == nil || a.sendToClient("phone", ClientEnvelope{Type: "transcription_result", Text: "private"}) {
		t.Fatal("disconnected device kept its job or downgraded its reply")
	}
}

func TestVoicePrivateReplies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixtures")
	}
	dir := t.TempDir()
	t.Setenv("DXH_WHISPER_MODEL", filepath.Join(dir, "model"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin:/bin")
	if voiceStatus() != "setup" {
		t.Fatal("no model should require setup")
	}
	for name, contents := range map[string]string{
		"model":       "fixture",
		"ffmpeg":      "#!/bin/sh\n/bin/cat\n",
		"whisper-cli": "#!/bin/sh\nheader=$(dd bs=4 count=1 2>/dev/null)\n/bin/cat >/dev/null\n[ \"$header\" = RIFF ] || exit 1\necho '  test transcript  '\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if voiceStatus() != "ready" {
		t.Fatal("host should be ready")
	}
	a := &Agent{
		ctx: t.Context(), clientSecret: "test-secret", e2eClients: map[string]bool{"phone": true},
		wsSendQ: newBoundedQueue(4, 4096),
	}
	key := DeriveE2EKey(a.clientSecret)
	body, err := json.Marshal(ClientEnvelope{
		Type: "transcribe", ReqID: "clip", Kind: "webm", Audio: bytes.Repeat([]byte{42}, voiceRate),
	})
	if err != nil {
		t.Fatal(err)
	}
	iv, ct, err := EncryptE2E(key, body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(ClientEnvelope{Type: "e2e", IV: iv, CT: ct})
	if err != nil {
		t.Fatal(err)
	}
	a.handleClientPayload("phone", raw)
	a.wg.Wait()
	frame, ok := a.wsSendQ.Pop()
	var env HostEnvelope
	var encrypted, reply ClientEnvelope
	if !ok || json.Unmarshal(frame, &env) != nil || env.ClientID != "phone" ||
		json.Unmarshal(env.Payload, &encrypted) != nil || encrypted.Type != "e2e" || a.wsSendQ.Len() != 0 {
		t.Fatal("expected a single private reply")
	}
	plain, err := DecryptE2E(key, encrypted.IV, encrypted.CT)
	if err != nil || json.Unmarshal(plain, &reply) != nil || reply.Type != "transcription_result" ||
		!reply.OK || reply.ReqID != "clip" || reply.Text != "test transcript" || len(reply.Audio) != 0 {
		t.Fatalf("unexpected result %+v (%v)", reply, err)
	}

	// A direct TLS client's result belongs only on its own socket.
	direct := &directClient{id: "ts:direct", sendQ: newBoundedQueue(4, 4096)}
	a.directClients = map[string]*directClient{direct.id: direct}
	a.handleClientPayload(direct.id, body)
	a.wg.Wait()
	raw, ok = direct.sendQ.Pop()
	var local ClientEnvelope
	if !ok || json.Unmarshal(raw, &local) != nil || !local.OK || local.Text != reply.Text || a.wsSendQ.Len() != 0 {
		t.Fatal("expected a direct reply without a copy on the relay")
	}
}
