package voice

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWAVAndAudibleAndMeasureLevel(t *testing.T) {
	pcm := make([]byte, Rate*2)
	if Audible(pcm) {
		t.Fatal("silence passed Audible gate")
	}
	if s := MeasureLevel(pcm); s.Level != 0 || s.Hot {
		t.Fatalf("expected zero level for silence, got %+v", s)
	}
	// Loud negative sample triggers both Audible and Hot.
	for i := 0; i < len(pcm); i += 2 {
		binary.LittleEndian.PutUint16(pcm[i:], 0x8000)
	}
	if !Audible(pcm) {
		t.Fatal("loud PCM failed Audible gate")
	}
	if s := MeasureLevel(pcm); s.Level < 0.9 || !s.Hot {
		t.Fatalf("expected loud hot level, got %+v", s)
	}
	wav := WAV(pcm)
	if string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " ||
		binary.LittleEndian.Uint32(wav[4:]) != uint32(len(wav)-8) ||
		binary.LittleEndian.Uint32(wav[24:]) != Rate ||
		binary.LittleEndian.Uint32(wav[40:]) != uint32(len(pcm)) ||
		!bytes.Equal(wav[44:], pcm) {
		t.Fatal("malformed WAV header")
	}
}

func TestCaptureSpecsForOS(t *testing.T) {
	specs, err := captureSpecsForOS("darwin", "")
	if err != nil || len(specs) != 1 || specs[0].format != "avfoundation" || specs[0].input != ":default" {
		t.Fatalf("unexpected darwin default specs: %+v err=%v", specs, err)
	}
	specs, err = captureSpecsForOS("darwin", "1")
	if err != nil || specs[0].input != ":1" {
		t.Fatalf("expected leading colon for darwin device index, got %+v err=%v", specs, err)
	}
	specs, err = captureSpecsForOS("linux", "")
	if err != nil || len(specs) != 2 || specs[0].format != "pulse" || specs[1].format != "alsa" {
		t.Fatalf("unexpected linux default specs: %+v err=%v", specs, err)
	}
	specs, err = captureSpecsForOS("linux", "alsa:hw:1,0")
	if err != nil || len(specs) != 1 || specs[0].format != "alsa" || specs[0].input != "hw:1,0" {
		t.Fatalf("unexpected linux alsa override: %+v err=%v", specs, err)
	}
	if _, err := captureSpecsForOS("plan9", ""); err == nil {
		t.Fatal("expected unsupported OS error")
	}
}

func TestFindToolsAndRecorderAndTranscribePCM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixtures")
	}
	dir := t.TempDir()
	modelPath := filepath.Join(dir, "whisper.bin")
	t.Setenv("DXH_WHISPER_MODEL", modelPath)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin:/bin")

	if _, err := FindTools(); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("expected missing tools error, got %v", err)
	}
	if Status() != "setup" {
		t.Fatalf("expected setup status, got %q", Status())
	}

	// Fake ffmpeg streams audible PCM frames until SIGINT, then flushes cleanly.
	ffmpegStub := `#!/bin/sh
trap 'exit 0' INT TERM
# Emit audible non-zero bytes in ~64ms bursts (2048 bytes each)
i=0
while [ "$i" -lt 40 ]; do
  dd if=/dev/zero bs=2048 count=1 2>/dev/null | tr '\000' '\040'
  sleep 0.02
  i=$((i + 1))
done
`
	whisperStub := `#!/bin/sh
header=$(dd bs=4 count=1 2>/dev/null)
/bin/cat >/dev/null
[ "$header" = RIFF ] || exit 1
echo '  hello from tui voice  '
`
	for name, body := range map[string]string{
		"whisper.bin": "fixture-model",
		"ffmpeg":      ffmpegStub,
		"whisper-cli": whisperStub,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if Status() != "ready" {
		t.Fatalf("expected ready status, got %q", Status())
	}

	rec, err := StartRecorder(t.Context())
	if err != nil {
		t.Fatalf("StartRecorder: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := rec.Snapshot()
		if snap.HasAudio && len(snap.Samples) >= 5 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	snap := rec.Snapshot()
	if !snap.HasAudio || len(snap.Samples) == 0 {
		rec.Cancel()
		t.Fatalf("expected live audio samples during recording, got %+v", snap)
	}

	pcm, err := rec.Stop()
	if err != nil {
		t.Fatalf("Recorder.Stop: %v", err)
	}
	if len(pcm) < minPCMBytes {
		t.Fatalf("expected at least %d PCM bytes, got %d", minPCMBytes, len(pcm))
	}
	text, err := TranscribePCM(t.Context(), pcm)
	if err != nil || text != "hello from tui voice" {
		t.Fatalf("TranscribePCM = (%q, %v), want (%q, nil)", text, err, "hello from tui voice")
	}

	// Cancel stops immediately and cleans up.
	rec2, err := StartRecorder(t.Context())
	if err != nil {
		t.Fatalf("StartRecorder(2): %v", err)
	}
	rec2.Cancel()
	if !rec2.Snapshot().Done {
		t.Fatal("expected cancelled recorder to finish promptly")
	}
}

func TestLiveHardwareVoiceSmoke(t *testing.T) {
	if os.Getenv("DXH_LIVE_VOICE_SMOKE") != "1" {
		t.Skip("set DXH_LIVE_VOICE_SMOKE=1 to exercise the local microphone and whisper-cli")
	}
	tools, err := FindTools()
	if err != nil {
		t.Fatalf("FindTools: %v", err)
	}
	t.Logf("tools: %+v", tools)

	rec, err := StartRecorder(t.Context())
	if err != nil {
		t.Fatalf("StartRecorder: %v", err)
	}
	time.Sleep(750 * time.Millisecond)
	snap := rec.Snapshot()
	pcmMic, err := rec.Stop()
	if err != nil {
		t.Fatalf("Recorder.Stop: %v", err)
	}
	t.Logf("live mic captured %d bytes (%d waveform bars, elapsed=%v)", len(pcmMic), len(snap.Samples), snap.Elapsed.Round(time.Millisecond))
	if len(pcmMic) < minPCMBytes {
		t.Fatalf("expected >= %d bytes from live mic, got %d", minPCMBytes, len(pcmMic))
	}
	if speechPath := os.Getenv("DXH_LIVE_VOICE_PCM"); speechPath != "" {
		pcmSpeech, err := os.ReadFile(speechPath)
		if err != nil {
			t.Fatalf("read speech pcm: %v", err)
		}
		t0 := time.Now()
		txt, err := TranscribePCM(t.Context(), pcmSpeech)
		if err != nil {
			t.Fatalf("TranscribePCM: %v", err)
		}
		t.Logf("real whisper-cli (%v): %q", time.Since(t0).Round(time.Millisecond), txt)
	}
}
