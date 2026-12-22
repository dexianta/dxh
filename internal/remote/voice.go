package remote

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// A 1 MiB recording fits MaxClientFrameBytes even with two layers of base64
// (JSON audio, then the encrypted envelope). Keep both ends in sync.
const (
	maxVoiceBytes = 1 << 20
	voiceRate     = 16000
	voiceTimeout  = 150 * time.Second
)

type voiceJob struct {
	clientID, reqID string
	cancel          context.CancelFunc
}

type voiceTools struct {
	ffmpeg, whisper, model string
}

func findVoiceTools() (voiceTools, bool) {
	model := os.Getenv("DXH_WHISPER_MODEL")
	if model == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return voiceTools{}, false
		}
		model = filepath.Join(home, ".dxh", "models", "whisper.bin")
	}
	info, err := os.Stat(model)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return voiceTools{}, false
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return voiceTools{}, false
	}
	whisper, err := exec.LookPath("whisper-cli")
	return voiceTools{ffmpeg, whisper, model}, err == nil
}

func voiceStatus() string {
	if _, ok := findVoiceTools(); ok {
		return "ready"
	}
	return "setup"
}

func (a *Agent) handleVoice(clientID string, msg ClientEnvelope) {
	if msg.ReqID == "" || len(msg.ReqID) > 128 {
		return
	}
	reply := func(text, problem string) {
		a.sendToClient(clientID, ClientEnvelope{
			Type: "transcription_result", ReqID: msg.ReqID, OK: problem == "", Text: text, Error: problem,
		})
	}
	a.connMu.Lock()
	// handleClientPayload already enforces encrypted frames on E2E clients.
	// The only other allowed path is a directly authenticated Tailscale TLS socket.
	if a.stopping || (!a.e2eClients[clientID] && a.directClients[clientID] == nil) {
		a.connMu.Unlock()
		return
	}
	if msg.Type == "cancel_transcription" {
		if j := a.voice; j != nil && j.clientID == clientID && j.reqID == msg.ReqID {
			j.cancel()
		}
		a.connMu.Unlock()
		return
	}
	if a.voice != nil {
		a.connMu.Unlock()
		reply("", "This host is already transcribing. Try again shortly.")
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, voiceTimeout)
	a.voice = &voiceJob{clientID, msg.ReqID, cancel}
	a.connMu.Unlock()

	a.spawn(func() {
		defer func() {
			cancel()
			a.connMu.Lock()
			a.voice = nil
			a.connMu.Unlock()
		}()
		text, err := transcribe(ctx, msg.Kind, msg.Audio)
		switch ctx.Err() {
		case context.Canceled:
			return
		case context.DeadlineExceeded:
			reply("", "Transcription timed out. Try a shorter recording.")
		default:
			if err != nil {
				reply("", err.Error())
			} else {
				reply(text, "")
			}
		}
	})
}

// Only allow the MediaRecorder containers we request. Both subprocesses use
// pipes, with no user-supplied paths, network inputs or persisted recordings.
func transcribe(ctx context.Context, kind string, audio []byte) (string, error) {
	var format string
	switch kind {
	case "webm":
		format = "webm"
	case "mp4":
		format = "mov"
	case "ogg":
		format = "ogg"
	default:
		return "", errors.New("Unsupported recording format.")
	}
	if len(audio) == 0 || len(audio) > maxVoiceBytes {
		return "", errors.New("Empty or oversized recording.")
	}
	tools, ok := findVoiceTools()
	if !ok {
		return "", errors.New("Set up FFmpeg, whisper-cli and a Whisper model on this host.")
	}
	// Allow for a final partial recorder chunk, and reject recordings longer than 2 minutes.
	decode := exec.CommandContext(ctx, tools.ffmpeg, "-nostdin", "-v", "error",
		"-protocol_whitelist", "pipe", "-f", format, "-threads", "1", "-i", "pipe:0",
		"-map", "0:a:0", "-ac", "1", "-ar", "16000", "-t", "122", "-f", "s16le", "pipe:1")
	decode.Stdin = bytes.NewReader(audio)
	pcm, err := decode.Output()
	if err != nil || len(pcm) == 0 || len(pcm) > 121*voiceRate*2 {
		return "", errors.New("Couldn't decode the recording. Try a shorter clip.")
	}
	if len(pcm) < voiceRate || !audible(pcm) {
		return "", errors.New("No speech detected. Try speaking closer to the microphone.")
	}
	// Override the output basename: whisper.cpp 1.8 treats "-" as a request
	// to suppress normal stdout. No output file flags are set.
	cmd := exec.CommandContext(ctx, tools.whisper, "-m", tools.model, "-l", "auto", "-nt", "-np", "-of", "stdout", "-f", "-")
	cmd.Stdin = bytes.NewReader(voiceWAV(pcm))
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("Transcription failed. Check the Whisper model on this host.")
	}
	text := strings.Join(strings.Fields(string(out)), " ")
	if text == "" || text == "[BLANK_AUDIO]" {
		return "", errors.New("No speech detected. Try again.")
	}
	return text, nil
}

// Avoid asking Whisper to guess words for a silent microphone.
func audible(pcm []byte) bool {
	for len(pcm) >= 2 {
		s := int16(binary.LittleEndian.Uint16(pcm))
		if s > 128 || s < -128 {
			return true
		}
		pcm = pcm[2:]
	}
	return false
}

// A WAV streamed directly from ffmpeg has unknown sizes. Provide exact
// lengths for whisper-cli's stdin reader (16 kHz, mono, signed 16-bit).
func voiceWAV(pcm []byte) []byte {
	wav := make([]byte, 44+len(pcm))
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], voiceRate)
	binary.LittleEndian.PutUint32(wav[28:], voiceRate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(pcm)))
	copy(wav[44:], pcm)
	return wav
}
