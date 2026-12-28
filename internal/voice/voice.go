// Package voice provides shared local microphone capture and Whisper transcription
// (ffmpeg + whisper-cli) used by both the phone remote agent and the TUI composer.
package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// Rate is Whisper's native 16 kHz mono signed-16-bit PCM sample rate.
	Rate = 16000
	// MaxBytes caps encoded audio frames accepted from remote clients (fits MaxClientFrameBytes).
	MaxBytes = 1 << 20
	// MaxRecordDuration caps one TUI dictation clip (matching the PWA's 2:00 limit).
	MaxRecordDuration = 120 * time.Second
	// MaxRecordPCMBytes is 2 minutes of 16 kHz mono s16le PCM (~3.84 MiB in memory).
	MaxRecordPCMBytes = 120 * Rate * 2
	// MaxPCMBytes allows a slight trailing buffer flush past 2 minutes.
	MaxPCMBytes = 121 * Rate * 2
	// TranscribeTimeout bounds a single whisper-cli run.
	TranscribeTimeout = 150 * time.Second

	minPCMBytes     = Rate / 2 // 0.25s minimum so short commands ("yes", "ship it") work
	meterChunkBytes = 2048     // 1024 samples = 64ms per waveform bar
	maxWaveSamples  = 64
)

// Tools holds resolved paths for the local voice pipeline.
type Tools struct {
	FFmpeg  string
	Whisper string
	Model   string
}

// FindTools locates ffmpeg, whisper-cli, and the Whisper GGML model file, returning a
// user-facing error explaining which piece still needs setup if anything is missing.
func FindTools() (Tools, error) {
	model := strings.TrimSpace(os.Getenv("DXH_WHISPER_MODEL"))
	if model == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return Tools{}, errors.New("Set up FFmpeg, whisper-cli and a Whisper model at ~/.dxh/models/whisper.bin.")
		}
		model = filepath.Join(home, ".dxh", "models", "whisper.bin")
	}
	info, err := os.Stat(model)
	modelOK := err == nil && info.Mode().IsRegular() && info.Size() > 0
	ffmpeg, ffErr := exec.LookPath("ffmpeg")
	whisper, whErr := exec.LookPath("whisper-cli")

	var missing []string
	if ffErr != nil {
		missing = append(missing, "ffmpeg")
	}
	if whErr != nil {
		missing = append(missing, "whisper-cli")
	}
	if !modelOK {
		missing = append(missing, "Whisper model ("+model+")")
	}
	if len(missing) > 0 {
		return Tools{}, fmt.Errorf("Voice setup needed: missing %s.", strings.Join(missing, ", "))
	}
	return Tools{FFmpeg: ffmpeg, Whisper: whisper, Model: model}, nil
}

// Status reports "ready" when local voice transcription tools are installed, else "setup".
func Status() string {
	if _, err := FindTools(); err == nil {
		return "ready"
	}
	return "setup"
}

// TranscribeEncoded decodes a browser-recorded WebM/MP4/OGG clip via ffmpeg and runs whisper-cli.
// Both subprocesses use pipes only: no user-supplied paths, network inputs, or temp files.
func TranscribeEncoded(ctx context.Context, kind string, audio []byte) (string, error) {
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
	if len(audio) == 0 || len(audio) > MaxBytes {
		return "", errors.New("Empty or oversized recording.")
	}
	tools, err := FindTools()
	if err != nil {
		return "", errors.New("Set up FFmpeg, whisper-cli and a Whisper model on this host.")
	}
	// Allow for a final partial recorder chunk, and reject recordings longer than 2 minutes.
	decode := exec.CommandContext(ctx, tools.FFmpeg, "-nostdin", "-v", "error",
		"-protocol_whitelist", "pipe", "-f", format, "-threads", "1", "-i", "pipe:0",
		"-map", "0:a:0", "-ac", "1", "-ar", "16000", "-t", "122", "-f", "s16le", "pipe:1")
	decode.Stdin = bytes.NewReader(audio)
	pcm, err := decode.Output()
	if err != nil || len(pcm) == 0 || len(pcm) > MaxPCMBytes {
		return "", errors.New("Couldn't decode the recording. Try a shorter clip.")
	}
	if len(pcm) < Rate || !Audible(pcm) {
		return "", errors.New("No speech detected. Try speaking closer to the microphone.")
	}
	return runWhisper(ctx, tools, pcm)
}

// TranscribePCM runs whisper-cli directly on 16 kHz mono signed-16-bit PCM bytes captured locally.
func TranscribePCM(ctx context.Context, pcm []byte) (string, error) {
	if len(pcm) == 0 || len(pcm) > MaxPCMBytes {
		return "", errors.New("Empty or oversized recording.")
	}
	tools, err := FindTools()
	if err != nil {
		return "", err
	}
	if len(pcm) < minPCMBytes || !Audible(pcm) {
		return "", errors.New("No speech detected. Try speaking closer to the microphone.")
	}
	return runWhisper(ctx, tools, pcm)
}

func runWhisper(ctx context.Context, tools Tools, pcm []byte) (string, error) {
	// Override the output basename: whisper.cpp 1.8 treats "-" as a request
	// to suppress normal stdout. No output file flags are set.
	cmd := exec.CommandContext(ctx, tools.Whisper, "-m", tools.Model, "-l", "auto", "-nt", "-np", "-of", "stdout", "-f", "-")
	cmd.Stdin = bytes.NewReader(WAV(pcm))
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("Transcription failed. Check the Whisper model on this host.")
	}
	text := strings.Join(strings.Fields(string(out)), " ")
	low := strings.ToLower(text)
	if text == "" || low == "[blank_audio]" || low == "(silence)" || low == "[silence]" {
		return "", errors.New("No speech detected. Try again.")
	}
	return text, nil
}

// Audible reports whether pcm contains samples above the silent noise floor.
func Audible(pcm []byte) bool {
	for len(pcm) >= 2 {
		s := int16(binary.LittleEndian.Uint16(pcm))
		if s > 128 || s < -128 {
			return true
		}
		pcm = pcm[2:]
	}
	return false
}

// WAV prepends a 44-byte RIFF/WAVE header (16 kHz, mono, 16-bit signed LE) to pcm so
// whisper-cli can read exact lengths from stdin without temp files.
func WAV(pcm []byte) []byte {
	wav := make([]byte, 44+len(pcm))
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], Rate)
	binary.LittleEndian.PutUint32(wav[28:], Rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(pcm)))
	copy(wav[44:], pcm)
	return wav
}

// LevelSample is one ~64ms audio amplitude bar for the live TUI waveform.
type LevelSample struct {
	Level float64 // normalized 0..1 visual height
	Hot   bool    // peak >= 0.92 (clipping indicator)
}

// MeasureLevel computes the normalized RMS level and clipping state for an s16le PCM chunk.
func MeasureLevel(pcm []byte) LevelSample {
	n := len(pcm) / 2
	if n == 0 {
		return LevelSample{}
	}
	var sumSq float64
	var peak float64
	for i := 0; i+1 < len(pcm); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[i:]))) / 32768.0
		sumSq += v * v
		if a := math.Abs(v); a > peak {
			peak = a
		}
	}
	rms := math.Sqrt(sumSq / float64(n))
	scaled := math.Min(1, rms*4.5)
	level := math.Min(1, math.Pow(scaled, 0.72))
	return LevelSample{Level: level, Hot: peak >= 0.92}
}

// RecorderSnapshot is a lock-free view of an active or finished Recorder for UI rendering.
type RecorderSnapshot struct {
	Elapsed      time.Duration
	Samples      []LevelSample
	Done         bool
	ReachedLimit bool
	HasAudio     bool
	Err          error
}

// Recorder captures 16 kHz mono s16le PCM directly from the local microphone into memory
// via ffmpeg, maintaining a live rolling amplitude meter and zero temporary files on disk.
type Recorder struct {
	startedAt time.Time
	cancelCtx context.CancelFunc
	done      chan struct{}

	mu           sync.Mutex
	cmd          *exec.Cmd
	pcm          []byte
	samples      []LevelSample
	stopping     bool
	cancelled    bool
	reachedLimit bool
	err          error
}

type captureSpec struct {
	format string
	input  string
}

func captureSpecsForOS(goos, envDev string) ([]captureSpec, error) {
	dev := strings.TrimSpace(envDev)
	switch goos {
	case "darwin":
		if dev == "" {
			dev = ":default"
		} else if !strings.Contains(dev, ":") {
			dev = ":" + dev
		}
		return []captureSpec{{format: "avfoundation", input: dev}}, nil
	case "linux":
		if dev != "" {
			if rest, ok := strings.CutPrefix(dev, "alsa:"); ok && rest != "" {
				return []captureSpec{{format: "alsa", input: rest}}, nil
			}
			if rest, ok := strings.CutPrefix(dev, "pulse:"); ok && rest != "" {
				return []captureSpec{{format: "pulse", input: rest}}, nil
			}
			return []captureSpec{{format: "pulse", input: dev}}, nil
		}
		return []captureSpec{
			{format: "pulse", input: "default"},
			{format: "alsa", input: "default"},
		}, nil
	default:
		return nil, fmt.Errorf("Microphone recording is not supported on %s.", goos)
	}
}

// StartRecorder checks that local voice tools are ready and starts capturing from the
// default system microphone (or DXH_VOICE_DEVICE).
func StartRecorder(ctx context.Context) (*Recorder, error) {
	tools, err := FindTools()
	if err != nil {
		return nil, err
	}
	specs, err := captureSpecsForOS(runtime.GOOS, os.Getenv("DXH_VOICE_DEVICE"))
	if err != nil {
		return nil, err
	}
	recCtx, cancel := context.WithCancel(ctx)
	r := &Recorder{
		startedAt: time.Now(),
		cancelCtx: cancel,
		done:      make(chan struct{}),
	}
	go r.run(recCtx, tools.FFmpeg, specs)
	return r, nil
}

func (r *Recorder) run(ctx context.Context, ffmpegPath string, specs []captureSpec) {
	defer close(r.done)
	defer r.cancelCtx()

	var lastErr error
	for idx, spec := range specs {
		if ctx.Err() != nil {
			return
		}
		captured, err := r.runOne(ctx, ffmpegPath, spec)
		if captured || err == nil {
			if err != nil {
				r.mu.Lock()
				if !r.stopping && !r.cancelled && !r.reachedLimit {
					r.err = err
				}
				r.mu.Unlock()
			}
			return
		}
		lastErr = err
		// On Linux, if pulse fails immediately with 0 bytes captured, fall back to alsa.
		if idx+1 < len(specs) {
			r.mu.Lock()
			stop := r.stopping || r.cancelled
			r.mu.Unlock()
			if stop {
				return
			}
		}
	}
	if lastErr != nil {
		r.mu.Lock()
		if !r.stopping && !r.cancelled {
			r.err = lastErr
		}
		r.mu.Unlock()
	}
}

func (r *Recorder) runOne(ctx context.Context, ffmpegPath string, spec captureSpec) (captured bool, err error) {
	cmd := exec.CommandContext(ctx, ffmpegPath,
		"-nostdin", "-v", "error",
		"-f", spec.format, "-i", spec.input,
		"-ac", "1", "-ar", "16000",
		"-t", "121",
		"-f", "s16le", "pipe:1",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	var stderr cappedBuffer
	stderr.limit = 1024
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("Couldn't start microphone capture: %v", err)
	}

	r.mu.Lock()
	r.cmd = cmd
	alreadyStopping := r.stopping || r.cancelled
	r.mu.Unlock()
	if alreadyStopping && cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
	}

	buf := make([]byte, meterChunkBytes)
	var carry []byte
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			captured = true
			chunk := buf[:n]
			r.mu.Lock()
			if r.cancelled {
				r.mu.Unlock()
				break
			}
			rem := MaxRecordPCMBytes - len(r.pcm)
			hitLimit := false
			if rem > 0 {
				if len(chunk) >= rem {
					r.pcm = append(r.pcm, chunk[:rem]...)
					r.reachedLimit = true
					hitLimit = true
				} else {
					r.pcm = append(r.pcm, chunk...)
				}
			} else {
				r.reachedLimit = true
				hitLimit = true
			}
			carry = append(carry, chunk...)
			for len(carry) >= meterChunkBytes {
				sample := MeasureLevel(carry[:meterChunkBytes])
				r.samples = append(r.samples, sample)
				if len(r.samples) > maxWaveSamples {
					r.samples = r.samples[len(r.samples)-maxWaveSamples:]
				}
				carry = carry[meterChunkBytes:]
			}
			proc := cmd.Process
			r.mu.Unlock()

			if hitLimit {
				if proc != nil {
					_ = proc.Signal(os.Interrupt)
				}
				break
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && !errors.Is(readErr, os.ErrClosed) {
				err = readErr
			}
			break
		}
	}
	// Drain stdout briefly if we broke early on hitLimit/cancel so Wait completes promptly.
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()

	r.mu.Lock()
	if r.cmd == cmd {
		r.cmd = nil
	}
	expectedExit := r.stopping || r.cancelled || r.reachedLimit
	r.mu.Unlock()

	if expectedExit {
		return captured, nil
	}
	if waitErr != nil {
		return captured, translateMicError(stderr.String(), waitErr)
	}
	return captured, err
}

// Stop signals ffmpeg to flush any buffered trailing speech and returns the captured PCM.
func (r *Recorder) Stop() ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	r.mu.Lock()
	r.stopping = true
	cmd := r.cmd
	r.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
	}
	select {
	case <-r.done:
	case <-time.After(1500 * time.Millisecond):
		r.cancelCtx()
		<-r.done
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pcm) == 0 {
		if r.err != nil {
			return nil, r.err
		}
		return nil, errors.New("No audio captured. Try again.")
	}
	out := make([]byte, len(r.pcm))
	copy(out, r.pcm)
	return out, nil
}

// Cancel immediately aborts recording and discards any captured audio.
func (r *Recorder) Cancel() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cancelled = true
	cmd := r.cmd
	r.pcm = nil
	r.mu.Unlock()

	r.cancelCtx()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	select {
	case <-r.done:
	case <-time.After(500 * time.Millisecond):
	}
}

// Snapshot returns the current elapsed time, rolling level meter, and status safely.
func (r *Recorder) Snapshot() RecorderSnapshot {
	if r == nil {
		return RecorderSnapshot{Done: true}
	}
	done := false
	select {
	case <-r.done:
		done = true
	default:
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	samples := make([]LevelSample, len(r.samples))
	copy(samples, r.samples)
	elapsed := time.Since(r.startedAt)
	if len(r.pcm) > 0 && done {
		elapsed = time.Duration(len(r.pcm)) * time.Second / (Rate * 2)
	}
	if elapsed > MaxRecordDuration {
		elapsed = MaxRecordDuration
	}
	return RecorderSnapshot{
		Elapsed:      elapsed,
		Samples:      samples,
		Done:         done,
		ReachedLimit: r.reachedLimit,
		HasAudio:     len(r.pcm) > 0,
		Err:          r.err,
	}
}

func translateMicError(stderr string, fallback error) error {
	low := strings.ToLower(strings.TrimSpace(stderr))
	switch {
	case strings.Contains(low, "not authorized"),
		strings.Contains(low, "permission"),
		strings.Contains(low, "operation not permitted"):
		if runtime.GOOS == "darwin" {
			return errors.New("Allow Microphone access for your terminal in System Settings → Privacy & Security → Microphone.")
		}
		return errors.New("Microphone permission denied. Check your audio permissions and try again.")
	case strings.Contains(low, "no audio"), strings.Contains(low, "input/output error"),
		strings.Contains(low, "no such file"), strings.Contains(low, "connection refused"):
		if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
			return errors.New("No microphone available over SSH. Run dxh locally (or use the phone PWA) for voice.")
		}
		return errors.New("Couldn't open the microphone. Check your default input device (or set DXH_VOICE_DEVICE).")
	}
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return errors.New("No microphone available over SSH. Run dxh locally (or use the phone PWA) for voice.")
	}
	if s := strings.TrimSpace(stderr); s != "" {
		first, _, _ := strings.Cut(s, "\n")
		if len(first) > 120 {
			first = first[:120] + "…"
		}
		return errors.New("Microphone error: " + first)
	}
	if fallback != nil {
		return fmt.Errorf("Couldn't capture audio: %v", fallback)
	}
	return errors.New("Couldn't capture audio. Try again.")
}

type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	return b.buf.String()
}
