package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/telegram"
)

func TestPreToolHookWalkModeAllowAndFastPass(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "data"), tmp, true, "none")
	if err != nil {
		t.Fatalf("NewStore error: %v", err)
	}

	var mu sync.Mutex
	var sentText string
	var callbackData string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text        string `json:"text"`
			ReplyMarkup struct {
				InlineKeyboard [][]struct {
					CallbackData string `json:"callback_data"`
				} `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sentText = body.Text
		if len(body.ReplyMarkup.InlineKeyboard) > 0 && len(body.ReplyMarkup.InlineKeyboard[0]) > 0 {
			callbackData = body.ReplyMarkup.InlineKeyboard[0][0].CallbackData // ap:<id>:allow
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer srv.Close()

	cfg := config.Config{
		BotToken:       "123:TEST",
		APIBaseURL:     srv.URL,
		AllowedUserIDs: map[int64]struct{}{777: {}},
		DefaultChatID:  777,
		HookTimeout:    3 * time.Second,
	}
	tg := telegram.NewClient(cfg)

	// 1. With WalkMode OFF, run_command passes through immediately with explicit {"decision":"allow"}.
	var out1 bytes.Buffer
	inJSON := `{"conversationId":"c1","cwd":"/tmp/proj","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"go test ./..."}}}`
	if err := HandlePreToolUse(context.Background(), cfg, store, tg, strings.NewReader(inJSON), &out1, 20*time.Millisecond); err != nil {
		t.Fatalf("HandlePreToolUse OFF error: %v", err)
	}
	var parsed1 PreToolOutput
	if err := json.Unmarshal(out1.Bytes(), &parsed1); err != nil || parsed1.Decision != "allow" {
		t.Fatalf("expected decision=allow when WalkMode is off, got %s", out1.String())
	}

	// 2. Enable WalkMode ON -> hook sends Telegram buttons and waits for approval resolution.
	if _, err := store.SetWalkMode(true); err != nil {
		t.Fatalf("SetWalkMode failed: %v", err)
	}

	go func() {
		// Simulate Director bot recording Telegram inline button click.
		for i := 0; i < 40; i++ {
			mu.Lock()
			cb := callbackData
			mu.Unlock()
			if cb != "" {
				parts := strings.Split(cb, ":")
				_, _ = store.ResolveApproval(parts[1], "allow", "Approved from Telegram test", "")
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	var out2 bytes.Buffer
	if err := HandlePreToolUse(context.Background(), cfg, store, tg, strings.NewReader(inJSON), &out2, 20*time.Millisecond); err != nil {
		t.Fatalf("HandlePreToolUse ON error: %v", err)
	}
	var parsed PreToolOutput
	if err := json.Unmarshal(out2.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid hook output JSON: %v (%s)", err, out2.String())
	}
	if parsed.Decision != "allow" {
		t.Fatalf("expected decision=allow, got %+v", parsed)
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(sentText, "go test ./...") {
		t.Fatalf("expected Telegram approval card to include command, got %q", sentText)
	}
}
