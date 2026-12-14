package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
)

// ErrSTTNotConfigured is returned when no Whisper API key or local STT command is configured.
var ErrSTTNotConfigured = errors.New("voice STT is not configured: set GROQ_API_KEY, OPENAI_API_KEY, or STT_LOCAL_CMD")

// Transcriber converts Telegram voice notes (.ogg/.oga/.mp3/.wav) into plain text.
type Transcriber struct {
	Cfg  config.Config
	HTTP *http.Client
}

// NewTranscriber constructs an STT engine from runtime config.
func NewTranscriber(cfg config.Config) *Transcriber {
	return &Transcriber{
		Cfg:  cfg,
		HTTP: &http.Client{Timeout: 60 * time.Second},
	}
}

// Enabled reports whether voice transcription can run.
func (t *Transcriber) Enabled() bool {
	if t.Cfg.STTProvider == "local" {
		return strings.TrimSpace(t.Cfg.STTLocalCmd) != ""
	}
	return (t.Cfg.STTProvider == "groq" || t.Cfg.STTProvider == "openai") && t.Cfg.STTKey() != ""
}

// TranscribeBytes writes audio bytes safely to a temporary file or uploads multipart directly.
func (t *Transcriber) TranscribeBytes(ctx context.Context, filename string, audio []byte) (string, error) {
	if len(audio) == 0 {
		return "", fmt.Errorf("empty audio payload")
	}
	if !t.Enabled() {
		return "", ErrSTTNotConfigured
	}
	if filename == "" {
		filename = "voice.ogg"
	}

	if t.Cfg.STTProvider == "local" {
		return t.transcribeLocal(ctx, filename, audio)
	}
	return t.transcribeCloudWhisper(ctx, filename, audio)
}

func (t *Transcriber) transcribeCloudWhisper(ctx context.Context, filename string, audio []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	_ = mw.WriteField("model", t.Cfg.STTModel)
	_ = mw.WriteField("response_format", "json")
	if t.Cfg.STTLanguage != "" {
		_ = mw.WriteField("language", t.Cfg.STTLanguage)
	}

	part, err := mw.CreateFormFile("file", filepath.Base(filename))
	if err != nil {
		return "", err
	}
	if _, err := part.Write(audio); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Cfg.STTBaseURL, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+t.Cfg.STTKey())
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := t.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s STT HTTP %d: %s", t.Cfg.STTProvider, resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("invalid STT JSON response: %w", err)
	}
	text := strings.TrimSpace(parsed.Text)
	if text == "" {
		return "", fmt.Errorf("empty transcript returned by %s", t.Cfg.STTProvider)
	}
	return text, nil
}

func (t *Transcriber) transcribeLocal(ctx context.Context, filename string, audio []byte) (string, error) {
	tmpDir, err := os.MkdirTemp("", "agy-stt-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	audioPath := filepath.Join(tmpDir, filepath.Base(filename))
	if err := os.WriteFile(audioPath, audio, 0o600); err != nil {
		return "", err
	}

	// Tokenize STT_LOCAL_CMD safely without passing user audio filenames through sh -c.
	fields := strings.Fields(t.Cfg.STTLocalCmd)
	if len(fields) == 0 {
		return "", ErrSTTNotConfigured
	}
	replaced := false
	args := make([]string, 0, len(fields))
	for _, a := range fields[1:] {
		if strings.Contains(a, "{file}") {
			a = strings.ReplaceAll(a, "{file}", audioPath)
			replaced = true
		}
		args = append(args, a)
	}
	if !replaced {
		args = append(args, audioPath)
	}

	cmd := exec.CommandContext(ctx, fields[0], args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("local STT command failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	txt := strings.TrimSpace(string(out))
	// Support local CLIs returning JSON {"text": "..."} or plain text lines.
	if strings.HasPrefix(txt, "{") {
		var js struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(txt), &js); err == nil && strings.TrimSpace(js.Text) != "" {
			return strings.TrimSpace(js.Text), nil
		}
	}
	if txt == "" {
		return "", fmt.Errorf("local STT command produced empty output")
	}
	return txt, nil
}
