package telegram

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/antigravity"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/director"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/stt"
)

type fakeFactory struct {
	done chan string
}

func (f *fakeFactory) Start(_ context.Context, _ string, _ string, args []string) (io.ReadCloser, func() error, error) {
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.WriteString(pw, `{"result":"Worker created project cleanly"}`+"\n")
		_ = pw.Close()
		if f.done != nil {
			f.done <- strings.Join(args, " ")
		}
	}()
	return pr, func() error { return nil }, nil
}

func TestDirectorBotRBACVoiceAndApprovalCallback(t *testing.T) {
	tmp := t.TempDir()

	var mu sync.Mutex
	var tgMessages []string

	// Mock combined Telegram Bot API + Cloud Whisper STT server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"voice/note_1.ogg"}}`))
		case strings.Contains(r.URL.Path, "/file/bot"):
			_, _ = w.Write([]byte("MOCK_OGG_VOICE_BYTES"))
		case strings.HasSuffix(r.URL.Path, "/v1/audio/transcriptions"):
			_, _ = w.Write([]byte(`{"text":"новый проект billing-service: build Go API"}`))
		case strings.HasSuffix(r.URL.Path, "/sendMessage"), strings.HasSuffix(r.URL.Path, "/editMessageText"):
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			if txt, ok := p["text"].(string); ok {
				mu.Lock()
				tgMessages = append(tgMessages, txt)
				mu.Unlock()
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":99}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()

	cfg := config.Config{
		BotToken:        "999:TESTTOKEN",
		APIBaseURL:      srv.URL,
		AllowedUserIDs:  map[int64]struct{}{1001: {}},
		DefaultChatID:   1001,
		ProjectsRoot:    filepath.Join(tmp, "Projects"),
		WorkDir:         tmp,
		DataDir:         filepath.Join(tmp, "data"),
		AgyBinary:       "agy",
		WorkerMode:      "accept-edits",
		MaxParallelJobs: 2,
		STTProvider:     "groq",
		GroqAPIKey:      "gsk_mock",
		STTBaseURL:      srv.URL + "/v1/audio/transcriptions",
		STTModel:        "whisper-large-v3-turbo",
	}

	store, err := state.NewStore(cfg.DataDir, cfg.WorkDir, true, cfg.STTProvider)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	client := NewClient(cfg)
	tr := stt.NewTranscriber(cfg)
	workerRan := make(chan string, 2)
	pool := director.NewPool(cfg, store, &fakeFactory{done: workerRan}, nil)
	bot := NewDirectorBot(cfg, client, store, tr, pool, antigravity.NewLSClient(), log.New(io.Discard, "", 0))

	ctx := context.Background()

	// 1. Unauthorized sender must be blocked cleanly.
	bot.HandleUpdate(ctx, Update{
		UpdateID: 1,
		Message: &Message{
			MessageID: 1,
			From:      &User{ID: 8888, Username: "stranger"},
			Chat:      Chat{ID: 8888},
			Text:      "/walkmode on",
		},
	})
	if bot.BlockedCount() != 1 || store.IsWalkModeEnabled() {
		t.Fatalf("expected stranger blocked and walkmode still false")
	}

	// 2. Authorized operator enables VoiceAutoRun and sends a Telegram voice message -> spawns new project worker.
	_, _ = store.SetVoiceAutoRun(true)
	bot.HandleUpdate(ctx, Update{
		UpdateID: 2,
		Message: &Message{
			MessageID: 2,
			From:      &User{ID: 1001, Username: "john"},
			Chat:      Chat{ID: 1001},
			Voice:     &Voice{FileID: "voice-file-id-1", Duration: 4},
		},
	})

	select {
	case args := <-workerRan:
		if !strings.Contains(args, "--new-project") || !strings.Contains(args, "billing-service") {
			t.Fatalf("expected worker launched for billing-service --new-project, got %q", args)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for voice-triggered worker")
	}

	// 3. Operator taps an approval button callback -> ApprovalRequest updates to "allow".
	_ = store.SaveApproval(state.ApprovalRequest{
		ID:             "ap555",
		Kind:           "pretool",
		ToolName:       "run_command",
		CommandSummary: "go test ./...",
		Status:         "pending",
	})
	bot.HandleUpdate(ctx, Update{
		UpdateID: 3,
		CallbackQuery: &CallbackQuery{
			ID:      "cb-555",
			From:    User{ID: 1001},
			Message: &Message{MessageID: 55, Chat: Chat{ID: 1001}},
			Data:    "ap:ap555:allow",
		},
	})
	gotApp, err := store.GetApproval("ap555")
	if err != nil || gotApp.Status != "allow" {
		t.Fatalf("expected approval status=allow, got %+v (err=%v)", gotApp, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(tgMessages) < 2 {
		t.Fatalf("expected Telegram replies, got %d", len(tgMessages))
	}
}
