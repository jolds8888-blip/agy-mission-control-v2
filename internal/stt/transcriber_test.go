package stt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
)

func TestCloudWhisperTranscription(t *testing.T) {
	var gotAuth string
	var gotModel string
	var gotAudio string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("ParseMultipartForm error: %v", err)
		}
		gotModel = r.FormValue("model")
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Fatalf("missing file form part: %v", err)
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		gotAudio = string(b)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"Create a new project billing-api and write Go unit tests"}`))
	}))
	defer srv.Close()

	cfg := config.Config{
		STTProvider: "groq",
		GroqAPIKey:  "gsk_test_123",
		STTBaseURL:  srv.URL,
		STTModel:    "whisper-large-v3-turbo",
		STTLanguage: "en",
	}

	tr := NewTranscriber(cfg)
	if !tr.Enabled() {
		t.Fatal("expected Transcriber to report Enabled=true")
	}
	text, err := tr.TranscribeBytes(context.Background(), "voice_01.ogg", []byte("OGG-MOCK-BYTES"))
	if err != nil {
		t.Fatalf("TranscribeBytes failed: %v", err)
	}
	if !strings.Contains(text, "billing-api") {
		t.Fatalf("unexpected transcript: %q", text)
	}
	if gotAuth != "Bearer gsk_test_123" || gotModel != "whisper-large-v3-turbo" || gotAudio != "OGG-MOCK-BYTES" {
		t.Fatalf("unexpected multipart fields: auth=%q model=%q audio=%q", gotAuth, gotModel, gotAudio)
	}
}
