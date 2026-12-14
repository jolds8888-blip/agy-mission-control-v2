package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/director"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/telegram"
)

const (
	AppResourceURI = "ui://mission-control-v2/dashboard.html"
	AppMimeType    = "text/html;profile=mcp-app"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server dispatches Antigravity MCP JSON-RPC tools, MCP App HTML resources, Telegram interactive choices, and Director workers.
type Server struct {
	store   *state.Store
	tg      *telegram.Client
	pool    *director.Pool
	htmlFn  func() string
	version string
}

// NewServer builds an MCP Server instance.
func NewServer(store *state.Store, tg *telegram.Client, pool *director.Pool, htmlFn func() string, version string) *Server {
	return &Server{
		store:   store,
		tg:      tg,
		pool:    pool,
		htmlFn:  htmlFn,
		version: version,
	}
}

// ServeStdio processes line-delimited JSON-RPC requests on stdio.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		if err := enc.Encode(s.Handle(ctx, req)); err != nil {
			return err
		}
	}
	return scanner.Err()
}

// Handle routes one JSON-RPC request.
func (s *Server) Handle(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools":     map[string]any{},
					"resources": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "agy-mission-control-v2",
					"version": s.version,
				},
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "resources/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"resources": []map[string]any{
					{
						"uri":      AppResourceURI,
						"name":     "AGY Mission Control v2 Dashboard",
						"mimeType": AppMimeType,
						"_meta": map[string]any{
							"ui": map[string]any{"prefersBorder": false},
						},
					},
				},
			},
		}
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.URI != AppResourceURI {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "unknown resource uri"},
			}
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"contents": []map[string]any{
					{
						"uri":      AppResourceURI,
						"mimeType": AppMimeType,
						"text":     s.htmlFn(),
					},
				},
			},
		}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": toolDefinitions()},
		}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}}
		}
		res, err := s.callTool(ctx, p.Name, p.Arguments)
		if err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]any{{"type": "text", "text": err.Error()}},
				},
			}
		}
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found"},
		}
	}
}

func toolDefinitions() []map[string]any {
	paneMeta := map[string]any{
		"ui": map[string]any{"resourceUri": AppResourceURI},
		"com.google.antigravity/ui": map[string]any{
			"entrypoints": []map[string]any{
				{"type": "aux_pane", "title": "Mission Control v2"},
				{"type": "global", "title": "Mission Control v2"},
			},
		},
	}
	inlineMeta := map[string]any{
		"ui": map[string]any{"resourceUri": AppResourceURI},
	}
	appOnlyMeta := map[string]any{
		"ui": map[string]any{"visibility": []string{"app"}},
	}

	return []map[string]any{
		{
			"name":        "open_mission_control",
			"description": "Open the interactive Mission Control v2 dashboard showing tasks, parallel workers, Walk-Away mode, and pending approvals.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"cwd": map[string]any{"type": "string", "description": "Optional workspace path to inspect .agy_sentinel snapshots."},
				},
			},
			"_meta": paneMeta,
		},
		{
			"name":        "log_task_event",
			"description": "Create or update a mission task and optionally send a Telegram notification.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"title", "status"},
				"properties": map[string]any{
					"id":     map[string]any{"type": "string"},
					"title":  map[string]any{"type": "string"},
					"status": map[string]any{"type": "string", "enum": []string{"pending", "running", "done", "failed"}},
					"detail": map[string]any{"type": "string"},
					"notify": map[string]any{"type": "boolean"},
				},
			},
			"_meta": inlineMeta,
		},
		{
			"name":        "notify_telegram",
			"description": "Send a formatted text alert or image attachment to the authorized Telegram operator.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"message"},
				"properties": map[string]any{
					"message":   map[string]any{"type": "string"},
					"imagePath": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "ask_telegram_choice",
			"description": "Send an interactive question with Inline buttons to the operator in Telegram and wait for their selection while working in Walk-Away Mode.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"question", "options"},
				"properties": map[string]any{
					"question":       map[string]any{"type": "string"},
					"options":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"timeoutSeconds": map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "spawn_worker_job",
			"description": "Launch a parallel agy CLI worker in an existing project or a newly initialized directory.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"prompt"},
				"properties": map[string]any{
					"project":    map[string]any{"type": "string", "description": "Existing project folder name under PROJECTS_ROOT (default current)."},
					"newProject": map[string]any{"type": "string", "description": "Optional brand-new project folder name to initialize and run inside."},
					"prompt":     map[string]any{"type": "string"},
				},
			},
			"_meta": inlineMeta,
		},
		{
			"name":        "set_walk_mode",
			"description": "Enable or disable Walk-Away Mode (routing PreToolUse approvals and Stop alerts to Telegram).",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"enabled"},
				"properties": map[string]any{
					"enabled": map[string]any{"type": "boolean"},
				},
			},
			"_meta": inlineMeta,
		},
		{
			"name":        "app_get_state",
			"description": "App-only tool to fetch live MissionState for dashboard refreshes.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			"_meta":       appOnlyMeta,
		},
		{
			"name":        "app_toggle_task",
			"description": "App-only tool to toggle a task status.",
			"inputSchema": map[string]any{
				"type":       "object",
				"required":   []string{"id"},
				"properties": map[string]any{"id": map[string]any{"type": "string"}},
			},
			"_meta": appOnlyMeta,
		},
		{
			"name":        "app_toggle_walkmode",
			"description": "App-only tool to toggle Walk-Away Mode from the side-pane UI.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			"_meta":       appOnlyMeta,
		},
		{
			"name":        "app_clear_done",
			"description": "App-only tool to clear completed tasks.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			"_meta":       appOnlyMeta,
		},
		{
			"name":        "app_test_telegram",
			"description": "App-only tool to trigger a live Telegram ping.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			"_meta":       appOnlyMeta,
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	switch name {
	case "open_mission_control":
		snap := s.store.Snapshot(strArg(args, "cwd"))
		summary := fmt.Sprintf("Mission Control v2 (%s): WalkMode=%v, Workers=%d, Tasks=%d.",
			snap.ProjectName, snap.WalkMode, len(snap.Workers), len(snap.Tasks))
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": summary}},
			"structuredContent": snap,
		}, nil

	case "log_task_event":
		item, err := s.store.UpsertTask(strArg(args, "id"), strArg(args, "title"), strArg(args, "status"), strArg(args, "detail"))
		if err != nil {
			return nil, err
		}
		if boolArg(args, "notify") && s.tg != nil && s.tg.Configured() {
			note := fmt.Sprintf("<b>[%s]</b> %s", strings.ToUpper(item.Status), html.EscapeString(item.Title))
			if item.Detail != "" {
				note += "\n<i>" + html.EscapeString(item.Detail) + "</i>"
			}
			_, err := s.tg.SendMessage(ctx, 0, note, nil)
			if err != nil {
				_ = s.store.RecordAlert("Telegram error: " + err.Error())
			} else {
				_ = s.store.RecordAlert("Sent: " + item.Title)
			}
		}
		snap := s.store.Snapshot("")
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": fmt.Sprintf("Logged task %s [%s]", item.Title, item.Status)}},
			"structuredContent": snap,
		}, nil

	case "notify_telegram":
		msg := strArg(args, "message")
		if msg == "" {
			return nil, fmt.Errorf("message is required")
		}
		if s.tg == nil || !s.tg.Configured() {
			return nil, fmt.Errorf("telegram not configured (set TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_USER_IDS)")
		}
		img := strArg(args, "imagePath")
		if img != "" {
			if _, statErr := os.Stat(img); statErr != nil {
				return nil, statErr
			}
			if err := s.tg.SendPhoto(ctx, 0, img, msg); err != nil {
				return nil, err
			}
		} else {
			if _, err := s.tg.SendMessage(ctx, 0, html.EscapeString(msg), nil); err != nil {
				return nil, err
			}
		}
		_ = s.store.RecordAlert("Sent: " + msg)
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": "Telegram notification delivered."}},
		}, nil

	case "ask_telegram_choice":
		if s.tg == nil || !s.tg.Configured() {
			return nil, fmt.Errorf("telegram not configured")
		}
		question := strArg(args, "question")
		options := strSliceArg(args, "options")
		if question == "" || len(options) == 0 {
			return nil, fmt.Errorf("question and at least one option are required")
		}
		timeoutSec := intArg(args, "timeoutSeconds", 180)
		if timeoutSec <= 0 || timeoutSec > 600 {
			timeoutSec = 180
		}

		reqID := fmt.Sprintf("ch%d", time.Now().UnixNano()%10000000)
		_ = s.store.SaveApproval(state.ApprovalRequest{
			ID:             reqID,
			Kind:           "choice",
			CommandSummary: question,
			Options:        options,
			Status:         "pending",
		})

		var rows [][]telegram.InlineKeyboardButton
		for i, opt := range options {
			rows = append(rows, []telegram.InlineKeyboardButton{
				{Text: opt, CallbackData: "ch:" + reqID + ":" + strconv.Itoa(i)},
			})
		}
		kb := &telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
		promptText := fmt.Sprintf("<b>AGENT DECISION NEEDED</b>\n\n%s\n\n<i>Tap an option below (timeout %ds):</i>",
			html.EscapeString(question), timeoutSec)
		if _, err := s.tg.SendMessage(ctx, 0, promptText, kb); err != nil {
			return nil, err
		}

		deadline := time.NewTimer(time.Duration(timeoutSec) * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-deadline.C:
				_, _ = s.store.ResolveApproval(reqID, "timeout", "Timed out waiting for Telegram button", "")
				return map[string]any{
					"content": []map[string]any{{"type": "text", "text": "Timed out waiting for Telegram operator response."}},
				}, nil
			case <-ticker.C:
				cur, err := s.store.GetApproval(reqID)
				if err == nil && cur.Status == "chosen" {
					return map[string]any{
						"content":           []map[string]any{{"type": "text", "text": "Operator selected: " + cur.ChosenOption}},
						"structuredContent": map[string]any{"chosen": cur.ChosenOption, "requestId": reqID},
					}, nil
				}
			}
		}

	case "spawn_worker_job":
		if s.pool == nil {
			return nil, fmt.Errorf("worker pool unavailable")
		}
		prompt := strArg(args, "prompt")
		newProj := strArg(args, "newProject")
		proj := strArg(args, "project")
		var (
			job state.WorkerJob
			err error
		)
		if newProj != "" {
			job, err = s.pool.CreateProject(ctx, newProj, prompt)
		} else {
			dir, rerr := s.pool.ResolveProjectDir(proj)
			if rerr != nil {
				return nil, rerr
			}
			job, err = s.pool.SpawnJob(ctx, dir, prompt, false)
		}
		if err != nil {
			return nil, err
		}
		snap := s.store.Snapshot("")
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": fmt.Sprintf("Started worker %s in %s", job.ID, job.ProjectDir)}},
			"structuredContent": snap,
		}, nil

	case "set_walk_mode":
		enabled := boolArg(args, "enabled")
		snap, err := s.store.SetWalkMode(enabled)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": fmt.Sprintf("Walk-Away Mode set to %v", enabled)}},
			"structuredContent": snap,
		}, nil

	case "app_get_state":
		snap := s.store.Snapshot("")
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": "ok"}},
			"structuredContent": snap,
		}, nil

	case "app_toggle_task":
		ok, err := s.store.ToggleTask(strArg(args, "id"))
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("task not found")
		}
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": "toggled"}},
			"structuredContent": s.store.Snapshot(""),
		}, nil

	case "app_toggle_walkmode":
		cur := s.store.IsWalkModeEnabled()
		snap, err := s.store.SetWalkMode(!cur)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": fmt.Sprintf("walkmode=%v", snap.WalkMode)}},
			"structuredContent": snap,
		}, nil

	case "app_clear_done":
		n, err := s.store.ClearDone()
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": fmt.Sprintf("cleared %d", n)}},
			"structuredContent": s.store.Snapshot(""),
		}, nil

	case "app_test_telegram":
		if s.tg == nil || !s.tg.Configured() {
			return nil, fmt.Errorf("Set TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_USER_IDS in .env.")
		}
		if _, err := s.tg.SendMessage(ctx, 0, "<b>AGY Mission Control v2.0</b> ping: Director &amp; Hooks active.", nil); err != nil {
			return nil, err
		}
		_ = s.store.RecordAlert("Sent v2 test ping to Telegram.")
		return map[string]any{
			"content":           []map[string]any{{"type": "text", "text": "ping delivered"}},
			"structuredContent": s.store.Snapshot(""),
		}, nil

	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func strArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func boolArg(args map[string]any, key string) bool {
	if args == nil {
		return false
	}
	v, _ := args[key].(bool)
	return v
}

func intArg(args map[string]any, key string, def int) int {
	if args == nil {
		return def
	}
	if v, ok := args[key].(float64); ok && v > 0 {
		return int(v)
	}
	return def
}

func strSliceArg(args map[string]any, key string) []string {
	if args == nil {
		return nil
	}
	arr, ok := args[key].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, x := range arr {
		if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}
