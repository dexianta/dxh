package remote

import (
	"context"

	"github.com/dexianta/dxh/internal/voice"
)

// A 1 MiB recording fits MaxClientFrameBytes even with two layers of base64
// (JSON audio, then the encrypted envelope). Keep both ends in sync.
const (
	maxVoiceBytes = voice.MaxBytes
	voiceRate     = voice.Rate
	voiceTimeout  = voice.TranscribeTimeout
)

type voiceJob struct {
	clientID, reqID string
	cancel          context.CancelFunc
}

func voiceStatus() string {
	return voice.Status()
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

func transcribe(ctx context.Context, kind string, audio []byte) (string, error) {
	return voice.TranscribeEncoded(ctx, kind, audio)
}

func audible(pcm []byte) bool {
	return voice.Audible(pcm)
}

func voiceWAV(pcm []byte) []byte {
	return voice.WAV(pcm)
}
