package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/telegram"
)

// PreToolInput follows the camelCase PreToolUse stdin contract from Antigravity hooks.json.
type PreToolInput struct {
	ConversationID string `json:"conversationId"`
	Cwd            string `json:"cwd"`
	LastUserInput  string `json:"lastUserInput"`
	ToolCall       struct {
		ID   string         `json:"id"`
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"toolCall"`
}

// PreToolOutput matches Antigravity's strict PreToolUse stdout schema.
type PreToolOutput struct {
	Decision string `json:"decision,omitempty"` // allow, deny, ask, force_ask
	Reason   string `json:"reason,omitempty"`
}

// StopInput follows the Stop hook stdin payload.
type StopInput struct {
	ConversationID     string `json:"conversationId"`
	Cwd                string `json:"cwd"`
	LastUserInput      string `json:"lastUserInput"`
	TerminationReason  string `json:"terminationReason"`
	Error              string `json:"error"`
	ContinuationActive bool   `json:"continuationActive"`
}

// StopOutput matches Antigravity's Stop stdout contract.
type StopOutput struct {
	Decision string `json:"decision,omitempty"` // continue
	Reason   string `json:"reason,omitempty"`
}

var readOnlySafeTools = map[string]bool{
	"read_file":            true,
	"list_resources":       true,
	"read_resource":        true,
	"update_focus":         true,
	"update_steps":         true,
	"open_mission_control": true,
	"log_task_event":       true,
}

// HandlePreToolUse evaluates tool risk and, when Walk-Away Mode is active, blocks for Telegram operator confirmation.
func HandlePreToolUse(
	ctx context.Context,
	cfg config.Config,
	store *state.Store,
	tg *telegram.Client,
	r io.Reader,
	w io.Writer,
	pollInterval time.Duration,
) error {
	if pollInterval <= 0 {
		pollInterval = 250 * time.Millisecond
	}
	raw, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return encodeJSON(w, PreToolOutput{Decision: "allow"})
	}

	var in PreToolInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return encodeJSON(w, PreToolOutput{Decision: "allow"})
	}

	// Opportunistically cache LS coordinates when Antigravity invokes this hook.
	cacheEnvEndpoint(store)

	if readOnlySafeTools[in.ToolCall.Name] {
		return encodeJSON(w, PreToolOutput{Decision: "allow"})
	}
	if !store.IsWalkModeEnabled() || tg == nil || !tg.Configured() {
		return encodeJSON(w, PreToolOutput{Decision: "allow"})
	}

	summary := SummarizeToolCall(in.ToolCall.Name, in.ToolCall.Args)
	reqID := fmt.Sprintf("ap%d", time.Now().UnixNano()%10000000)
	req := state.ApprovalRequest{
		ID:             reqID,
		Kind:           "pretool",
		ToolName:       in.ToolCall.Name,
		CommandSummary: summary,
		Cwd:            in.Cwd,
		ConversationID: in.ConversationID,
		Status:         "pending",
	}
	if err := store.SaveApproval(req); err != nil {
		return encodeJSON(w, PreToolOutput{Decision: "allow"})
	}

	msg := fmt.Sprintf(
		"<b>WALK-AWAY APPROVAL REQUEST</b>\n"+
			"<b>Tool:</b> <code>%s</code>\n"+
			"<b>Action:</b> <pre>%s</pre>\n"+
			"<b>Workspace:</b> <code>%s</code>\n"+
			"<i>Waiting up to %ds for your tap...</i>",
		html.EscapeString(in.ToolCall.Name),
		html.EscapeString(summary),
		html.EscapeString(in.Cwd),
		int(cfg.HookTimeout.Seconds()),
	)
	kb := &telegram.InlineKeyboardMarkup{
		InlineKeyboard: [][]telegram.InlineKeyboardButton{
			{
				{Text: "Allow", CallbackData: "ap:" + reqID + ":allow"},
				{Text: "Deny", CallbackData: "ap:" + reqID + ":deny"},
				{Text: "Ask on PC", CallbackData: "ap:" + reqID + ":ask"},
			},
		},
	}
	if _, err := tg.SendMessage(ctx, cfg.DefaultChatID, msg, kb); err != nil {
		_, _ = store.ResolveApproval(reqID, "ask", "Telegram send failed", "")
		return encodeJSON(w, PreToolOutput{Decision: "ask", Reason: "Telegram send failed"})
	}

	deadline := time.NewTimer(cfg.HookTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			_, _ = store.ResolveApproval(reqID, "ask", "Hook context cancelled", "")
			return encodeJSON(w, PreToolOutput{Decision: "ask", Reason: "Hook cancelled"})
		case <-deadline.C:
			_, _ = store.ResolveApproval(reqID, "timeout", "Telegram approval timed out", "")
			return encodeJSON(w, PreToolOutput{Decision: "ask", Reason: "Telegram approval timeout; falling back to IDE prompt"})
		case <-ticker.C:
			cur, err := store.GetApproval(reqID)
			if err != nil || cur.Status == "pending" {
				continue
			}
			switch cur.Status {
			case "allow", "deny", "ask", "force_ask":
				return encodeJSON(w, PreToolOutput{Decision: cur.Status, Reason: cur.Reason})
			default:
				return encodeJSON(w, PreToolOutput{Decision: "ask", Reason: cur.Reason})
			}
		}
	}
}

// HandleStop notifies Telegram when an agent execution loop completes and optionally supports remote continuation.
func HandleStop(
	ctx context.Context,
	store *state.Store,
	tg *telegram.Client,
	r io.Reader,
	w io.Writer,
	continueWindow time.Duration,
) error {
	raw, _ := io.ReadAll(io.LimitReader(r, 1<<20))
	var in StopInput
	_ = json.Unmarshal(raw, &in)
	cacheEnvEndpoint(store)

	if tg == nil || !tg.Configured() {
		return encodeJSON(w, StopOutput{})
	}

	reqID := fmt.Sprintf("st%d", time.Now().UnixNano()%10000000)
	var b strings.Builder
	b.WriteString("<b>ANTIGRAVITY TURN FINISHED</b>\n")
	b.WriteString(fmt.Sprintf("<b>Reason:</b> <code>%s</code>\n", html.EscapeString(in.TerminationReason)))
	if in.Error != "" {
		b.WriteString(fmt.Sprintf("<b>Error:</b> <code>%s</code>\n", html.EscapeString(in.Error)))
	}
	if in.LastUserInput != "" {
		prompt := in.LastUserInput
		if len(prompt) > 220 {
			prompt = prompt[:217] + "..."
		}
		b.WriteString(fmt.Sprintf("<b>Task:</b> <i>%s</i>\n", html.EscapeString(prompt)))
	}

	var kb *telegram.InlineKeyboardMarkup
	allowWindow := store.IsWalkModeEnabled() && !in.ContinuationActive && continueWindow > 0
	if allowWindow {
		_ = store.SaveApproval(state.ApprovalRequest{
			ID:             reqID,
			Kind:           "stop",
			CommandSummary: in.TerminationReason,
			Status:         "pending",
		})
		kb = &telegram.InlineKeyboardMarkup{
			InlineKeyboard: [][]telegram.InlineKeyboardButton{
				{
					{Text: "Done", CallbackData: "stop:" + reqID + ":ok"},
					{Text: "Continue & Verify Tests", CallbackData: "stop:" + reqID + ":cont"},
				},
			},
		}
	}

	_, _ = tg.SendMessage(ctx, tg.Cfg.DefaultChatID, b.String(), kb)
	if !allowWindow {
		return encodeJSON(w, StopOutput{})
	}

	timer := time.NewTimer(continueWindow)
	defer timer.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return encodeJSON(w, StopOutput{})
		case <-timer.C:
			_, _ = store.ResolveApproval(reqID, "allow", "", "")
			return encodeJSON(w, StopOutput{})
		case <-ticker.C:
			cur, err := store.GetApproval(reqID)
			if err != nil || cur.Status == "pending" {
				continue
			}
			if cur.Status == "continue" {
				return encodeJSON(w, StopOutput{Decision: "continue", Reason: cur.Reason})
			}
			return encodeJSON(w, StopOutput{})
		}
	}
}

// SummarizeToolCall creates a clean single-line human summary for Telegram cards.
func SummarizeToolCall(tool string, args map[string]any) string {
	switch tool {
	case "run_command":
		if cmd, ok := args["CommandLine"].(string); ok {
			if bypass, _ := args["BypassSandbox"].(bool); bypass {
				return "[BypassSandbox] " + cmd
			}
			return cmd
		}
	case "write_file", "edit_file":
		if p, ok := args["Path"].(string); ok {
			return p
		}
	}
	raw, _ := json.Marshal(args)
	s := string(raw)
	if len(s) > 240 {
		return s[:237] + "..."
	}
	return s
}

func cacheEnvEndpoint(store *state.Store) {
	addr := strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS"))
	csrf := strings.TrimSpace(os.Getenv("ANTIGRAVITY_CSRF_TOKEN"))
	proj := strings.TrimSpace(os.Getenv("ANTIGRAVITY_PROJECT_ID"))
	if addr != "" && csrf != "" {
		_ = store.SaveLSEndpoint(state.LSEndpoint{
			Address:   addr,
			CSRFToken: csrf,
			ProjectID: proj,
		})
	}
}

func encodeJSON(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}
