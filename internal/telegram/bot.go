package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/antigravity"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/director"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/stt"
)

// InlineKeyboardMarkup defines Telegram inline button grid.
type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

// InlineKeyboardButton defines one clickable Telegram callback button.
type InlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

// Update captures incoming Telegram messages (text, voice, audio) and inline callbacks.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

// Message models Telegram message payload.
type Message struct {
	MessageID int64  `json:"message_id"`
	From      *User  `json:"from,omitempty"`
	Chat      Chat   `json:"chat"`
	Text      string `json:"text,omitempty"`
	Voice     *Voice `json:"voice,omitempty"`
	Audio     *Voice `json:"audio,omitempty"`
}

// Voice models Telegram voice or audio attachment metadata.
type Voice struct {
	FileID   string `json:"file_id"`
	Duration int    `json:"duration"`
	MimeType string `json:"mime_type,omitempty"`
}

// CallbackQuery represents a user button click in Telegram.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data"`
}

// User identifies a Telegram account for RBAC enforcement.
type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
}

// Chat identifies the destination chat ID.
type Chat struct {
	ID int64 `json:"id"`
}

// Client is a pure Go stdlib Telegram Bot API client supporting keyboards and voice file downloads.
type Client struct {
	Cfg  config.Config
	HTTP *http.Client
}

// NewClient initializes a Telegram API client.
func NewClient(cfg config.Config) *Client {
	return &Client{
		Cfg:  cfg,
		HTTP: &http.Client{Timeout: 35 * time.Second},
	}
}

// Configured reports whether bot credentials and RBAC allowlist are available.
func (c *Client) Configured() bool {
	return c.Cfg.TelegramConfigured()
}

func (c *Client) endpoint(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", c.Cfg.APIBaseURL, c.Cfg.BotToken, method)
}

func (c *Client) postJSON(ctx context.Context, method string, payload any) (json.RawMessage, error) {
	if !c.Configured() {
		return nil, fmt.Errorf("telegram not configured (need TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_USER_IDS)")
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(method), bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var env struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description,omitempty"`
		Result      json.RawMessage `json:"result,omitempty"`
	}
	if err := json.Unmarshal(respBytes, &env); err != nil {
		return nil, fmt.Errorf("%s HTTP %d: %s", method, resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if !env.OK {
		return nil, fmt.Errorf("%s failed: %s", method, env.Description)
	}
	return env.Result, nil
}

// SendMessage sends an HTML message to chatID (defaults to Cfg.DefaultChatID if 0).
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, kb *InlineKeyboardMarkup) (int64, error) {
	if chatID == 0 {
		chatID = c.Cfg.DefaultChatID
	}
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if kb != nil {
		payload["reply_markup"] = kb
	}
	res, err := c.postJSON(ctx, "sendMessage", payload)
	if err != nil {
		return 0, err
	}
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	_ = json.Unmarshal(res, &sent)
	return sent.MessageID, nil
}

// EditMessage updates a Telegram message card in place.
func (c *Client) EditMessage(ctx context.Context, chatID, messageID int64, text string, kb *InlineKeyboardMarkup) error {
	payload := map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if kb != nil {
		payload["reply_markup"] = kb
	}
	_, err := c.postJSON(ctx, "editMessageText", payload)
	return err
}

// AnswerCallback closes the Telegram button spinner.
func (c *Client) AnswerCallback(ctx context.Context, callbackID, text string) error {
	payload := map[string]any{
		"callback_query_id": callbackID,
	}
	if text != "" {
		payload["text"] = text
	}
	_, err := c.postJSON(ctx, "answerCallbackQuery", payload)
	return err
}

// SendPhoto uploads an image preview to chatID.
func (c *Client) SendPhoto(ctx context.Context, chatID int64, imagePath, caption string) error {
	if !c.Configured() {
		return fmt.Errorf("telegram not configured")
	}
	if chatID == 0 {
		chatID = c.Cfg.DefaultChatID
	}
	f, err := os.Open(imagePath)
	if err != nil {
		return err
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("chat_id", strconv.FormatInt(chatID, 10))
	if caption != "" {
		_ = mw.WriteField("caption", caption)
	}
	fw, err := mw.CreateFormFile("photo", filepath.Base(imagePath))
	if err != nil {
		return err
	}
	if _, err := io.Copy(fw, f); err != nil {
		return err
	}
	_ = mw.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("sendPhoto"), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("sendPhoto status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// GetUpdates polls Telegram Bot API for new messages and callbacks.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	raw, err := c.postJSON(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	})
	if err != nil {
		return nil, err
	}
	var updates []Update
	if err := json.Unmarshal(raw, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// DownloadFile fetches a Telegram voice/audio file by file_id via getFile + file endpoint.
func (c *Client) DownloadFile(ctx context.Context, fileID string) (string, []byte, error) {
	raw, err := c.postJSON(ctx, "getFile", map[string]any{"file_id": fileID})
	if err != nil {
		return "", nil, err
	}
	var gf struct {
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal(raw, &gf); err != nil || gf.FilePath == "" {
		return "", nil, fmt.Errorf("getFile returned empty file_path")
	}

	dlURL := fmt.Sprintf("%s/file/bot%s/%s", c.Cfg.APIBaseURL, c.Cfg.BotToken, strings.TrimLeft(gf.FilePath, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", nil, fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
	if err != nil {
		return "", nil, err
	}
	return filepath.Base(gf.FilePath), data, nil
}

// DirectorBot handles interactive Telegram commands, voice-to-task orchestration, approvals, and parallel jobs.
type DirectorBot struct {
	Cfg         config.Config
	TG          *Client
	Store       *state.Store
	Transcriber *stt.Transcriber
	Pool        *director.Pool
	LS          *antigravity.LSClient
	Logger      *log.Logger

	mu            sync.Mutex
	pendingVoices map[string]string // voiceID -> transcribed task text
	blocked       uint64
}

// NewDirectorBot wires all Mission Control v2 subsystems into the Telegram orchestrator.
func NewDirectorBot(
	cfg config.Config,
	client *Client,
	store *state.Store,
	transcriber *stt.Transcriber,
	pool *director.Pool,
	ls *antigravity.LSClient,
	logger *log.Logger,
) *DirectorBot {
	if logger == nil {
		logger = log.Default()
	}
	if ls == nil {
		ls = antigravity.NewLSClient()
	}
	return &DirectorBot{
		Cfg:           cfg,
		TG:            client,
		Store:         store,
		Transcriber:   transcriber,
		Pool:          pool,
		LS:            ls,
		Logger:        logger,
		pendingVoices: make(map[string]string),
	}
}

// IsAuthorized verifies Telegram user ID against the configured RBAC allowlist.
func (d *DirectorBot) IsAuthorized(userID int64) bool {
	if userID == 0 {
		return false
	}
	_, ok := d.Cfg.AllowedUserIDs[userID]
	return ok
}

// BlockedCount reports rejected unauthorized updates.
func (d *DirectorBot) BlockedCount() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.blocked
}

// Run starts the long-polling loop until ctx is cancelled.
func (d *DirectorBot) Run(ctx context.Context) error {
	if !d.TG.Configured() {
		return fmt.Errorf("telegram bot token and TELEGRAM_ALLOWED_USER_IDS required for --director")
	}
	var offset int64
	for {
		if ctx.Err() != nil {
			return nil
		}
		updates, err := d.TG.GetUpdates(ctx, offset, 25)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			d.Logger.Printf("telegram poll error: %v", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, u := range updates {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1
			}
			d.HandleUpdate(ctx, u)
		}
	}
}

// HandleUpdate enforces RBAC and routes messages, voice notes, and callback clicks.
func (d *DirectorBot) HandleUpdate(ctx context.Context, u Update) {
	if u.CallbackQuery != nil {
		d.handleCallback(ctx, u.CallbackQuery)
		return
	}
	if u.Message == nil || u.Message.From == nil {
		return
	}
	if !d.IsAuthorized(u.Message.From.ID) {
		d.mu.Lock()
		d.blocked++
		d.mu.Unlock()
		d.Logger.Printf("RBAC_BLOCKED user_id=%d username=%q", u.Message.From.ID, u.Message.From.Username)
		return
	}

	chatID := u.Message.Chat.ID
	if u.Message.Voice != nil || u.Message.Audio != nil {
		v := u.Message.Voice
		if v == nil {
			v = u.Message.Audio
		}
		d.handleVoiceMessage(ctx, chatID, v)
		return
	}

	text := strings.TrimSpace(u.Message.Text)
	if text == "" {
		return
	}
	d.handleTextCommand(ctx, chatID, 0, text, false)
}

func (d *DirectorBot) handleVoiceMessage(ctx context.Context, chatID int64, v *Voice) {
	if d.Transcriber == nil || !d.Transcriber.Enabled() {
		_, _ = d.TG.SendMessage(ctx, chatID,
			"<b>Voice STT Disabled</b>\nSet <code>GROQ_API_KEY</code>, <code>OPENAI_API_KEY</code>, or <code>STT_LOCAL_CMD</code> in <code>.env</code> to dictate tasks by voice.",
			mainMenuKB(d.Store.Snapshot("").WalkMode))
		return
	}

	name, audio, err := d.TG.DownloadFile(ctx, v.FileID)
	if err != nil {
		_, _ = d.TG.SendMessage(ctx, chatID, fmt.Sprintf("<b>Voice Download Failed</b>\n<code>%s</code>", html.EscapeString(err.Error())), nil)
		return
	}

	transcript, err := d.Transcriber.TranscribeBytes(ctx, name, audio)
	if err != nil {
		_, _ = d.TG.SendMessage(ctx, chatID, fmt.Sprintf("<b>Transcription Error</b>\n<code>%s</code>", html.EscapeString(err.Error())), nil)
		return
	}

	snap := d.Store.Snapshot("")
	if snap.VoiceAutoRun {
		job, err := d.launchFromIntent(ctx, transcript)
		if err != nil {
			_, _ = d.TG.SendMessage(ctx, chatID, fmt.Sprintf("<b>Auto-Launch Error</b>\n<code>%s</code>", html.EscapeString(err.Error())), nil)
			return
		}
		_, _ = d.TG.SendMessage(ctx, chatID,
			fmt.Sprintf("<b>Voice Auto-Launched</b>\n<i>\"%s\"</i>\n\nJob: <code>%s</code> (%s)",
				html.EscapeString(transcript), html.EscapeString(job.ID), html.EscapeString(job.Title)),
			mainMenuKB(snap.WalkMode))
		return
	}

	vid := fmt.Sprintf("v%d", time.Now().UnixNano()%1000000)
	d.mu.Lock()
	if len(d.pendingVoices) > 30 {
		d.pendingVoices = make(map[string]string)
	}
	d.pendingVoices[vid] = transcript
	d.mu.Unlock()

	kb := &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{
			{
				{Text: "Run (Current Workspace)", CallbackData: "v:" + vid + ":run"},
				{Text: "New Project", CallbackData: "v:" + vid + ":newproj"},
			},
			{
				{Text: "Pick Project", CallbackData: "v:" + vid + ":pick"},
				{Text: "Cancel", CallbackData: "v:" + vid + ":cancel"},
			},
		},
	}
	_, _ = d.TG.SendMessage(ctx, chatID,
		fmt.Sprintf("<b>Voice Transcript Ready</b>\n<blockquote>%s</blockquote>\nChoose how the Director should execute this task:",
			html.EscapeString(transcript)),
		kb)
}

func (d *DirectorBot) handleCallback(ctx context.Context, cb *CallbackQuery) {
	if !d.IsAuthorized(cb.From.ID) {
		d.mu.Lock()
		d.blocked++
		d.mu.Unlock()
		_ = d.TG.AnswerCallback(ctx, cb.ID, "Unauthorized")
		return
	}
	_ = d.TG.AnswerCallback(ctx, cb.ID, "")
	if cb.Message == nil {
		return
	}
	chatID := cb.Message.Chat.ID
	msgID := cb.Message.MessageID
	data := strings.TrimSpace(cb.Data)

	switch {
	case strings.HasPrefix(data, "ap:"):
		// Format: ap:<reqID>:allow|deny|ask
		parts := strings.SplitN(data, ":", 3)
		if len(parts) == 3 {
			reqID, decision := parts[1], parts[2]
			reason := "Approved via Telegram"
			if decision == "deny" {
				reason = "Blocked via Telegram operator"
			} else if decision == "ask" {
				reason = "Delegated to IDE prompt"
			}
			req, err := d.Store.ResolveApproval(reqID, decision, reason, "")
			if err != nil {
				_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("<b>Approval Expired</b> (<code>%s</code>)", html.EscapeString(reqID)), nil)
				return
			}
			_ = d.TG.EditMessage(ctx, chatID, msgID,
				fmt.Sprintf("<b>Decision Recorded: %s</b>\nTool: <code>%s</code>\n<code>%s</code>",
					strings.ToUpper(decision), html.EscapeString(req.ToolName), html.EscapeString(req.CommandSummary)),
				nil)
		}

	case strings.HasPrefix(data, "ch:"):
		// Format: ch:<reqID>:<optionIndex>
		parts := strings.SplitN(data, ":", 3)
		if len(parts) == 3 {
			reqID := parts[1]
			idx, _ := strconv.Atoi(parts[2])
			req, err := d.Store.GetApproval(reqID)
			if err != nil || idx < 0 || idx >= len(req.Options) {
				_ = d.TG.EditMessage(ctx, chatID, msgID, "<b>Choice Expired</b>", nil)
				return
			}
			chosen := req.Options[idx]
			_, _ = d.Store.ResolveApproval(reqID, "chosen", "User selected option in Telegram", chosen)
			_ = d.TG.EditMessage(ctx, chatID, msgID,
				fmt.Sprintf("<b>Selected:</b> <code>%s</code>\nQuestion: %s",
					html.EscapeString(chosen), html.EscapeString(req.CommandSummary)),
				nil)
		}

	case strings.HasPrefix(data, "stop:"):
		// Format: stop:<reqID>:ok|cont
		parts := strings.SplitN(data, ":", 3)
		if len(parts) == 3 {
			reqID, act := parts[1], parts[2]
			status := "allow"
			label := "Completed"
			reason := ""
			if act == "cont" {
				status = "continue"
				label = "Continuing with verification check"
				reason = "Operator requested via Telegram: verify remaining checks, run tests cleanly, and summarize."
			}
			_, err := d.Store.ResolveApproval(reqID, status, reason, "")
			if err == nil {
				_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("<b>Turn Action:</b> %s", label), nil)
			}
		}

	case strings.HasPrefix(data, "v:"):
		// Format: v:<voiceID>:run|newproj|pick|cancel
		parts := strings.SplitN(data, ":", 3)
		if len(parts) == 3 {
			d.handleVoiceAction(ctx, chatID, msgID, parts[1], parts[2])
		}

	case strings.HasPrefix(data, "vp:"):
		// Format: vp:<voiceID>:<projName>
		parts := strings.SplitN(data, ":", 3)
		if len(parts) == 3 {
			d.handleVoiceProjectPick(ctx, chatID, msgID, parts[1], parts[2])
		}

	case strings.HasPrefix(data, "kill:"):
		jobID := strings.TrimPrefix(data, "kill:")
		if d.Pool != nil && d.Pool.KillJob(jobID) {
			_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("<b>Cancellation Requested:</b> <code>%s</code>", html.EscapeString(jobID)), mainMenuKB(d.Store.Snapshot("").WalkMode))
		} else {
			_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("Job <code>%s</code> is no longer active.", html.EscapeString(jobID)), mainMenuKB(d.Store.Snapshot("").WalkMode))
		}

	case strings.HasPrefix(data, "menu:"):
		sub := "/" + strings.TrimPrefix(data, "menu:")
		d.handleTextCommand(ctx, chatID, msgID, sub, true)
	}
}

func (d *DirectorBot) handleVoiceAction(ctx context.Context, chatID, msgID int64, vid, action string) {
	d.mu.Lock()
	transcript, ok := d.pendingVoices[vid]
	if ok && action != "pick" {
		delete(d.pendingVoices, vid)
	}
	d.mu.Unlock()

	if !ok {
		_ = d.TG.EditMessage(ctx, chatID, msgID, "<b>Voice request expired.</b> Please record again.", nil)
		return
	}

	switch action {
	case "cancel":
		_ = d.TG.EditMessage(ctx, chatID, msgID, "<b>Voice task cancelled.</b>", nil)
	case "run":
		job, err := d.Pool.SpawnJob(ctx, d.Cfg.WorkDir, transcript, false)
		if err != nil {
			_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("<b>Launch Error:</b> <code>%s</code>", html.EscapeString(err.Error())), nil)
			return
		}
		_ = d.TG.EditMessage(ctx, chatID, msgID,
			fmt.Sprintf("<b>Worker Dispatched</b>\nJob: <code>%s</code>\nWorkspace: <code>%s</code>\nTask: <i>%s</i>",
				html.EscapeString(job.ID), html.EscapeString(job.Title), html.EscapeString(transcript)),
			mainMenuKB(d.Store.Snapshot("").WalkMode))
	case "newproj":
		slug, task := DeriveProjectNameAndTask(transcript)
		job, err := d.Pool.CreateProject(ctx, slug, task)
		if err != nil {
			_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("<b>Create Project Error:</b> <code>%s</code>", html.EscapeString(err.Error())), nil)
			return
		}
		_ = d.TG.EditMessage(ctx, chatID, msgID,
			fmt.Sprintf("<b>New Project Initialized &amp; Agent Started</b>\nProject: <code>%s</code>\nJob: <code>%s</code>\nTask: <i>%s</i>",
				html.EscapeString(slug), html.EscapeString(job.ID), html.EscapeString(task)),
			mainMenuKB(d.Store.Snapshot("").WalkMode))
	case "pick":
		projects, err := d.Pool.ListProjects()
		if err != nil || len(projects) == 0 {
			_ = d.TG.EditMessage(ctx, chatID, msgID, "No projects found in PROJECTS_ROOT.", nil)
			return
		}
		var rows [][]InlineKeyboardButton
		for i := 0; i < len(projects) && i < 12; i += 2 {
			row := []InlineKeyboardButton{{Text: projects[i], CallbackData: "vp:" + vid + ":" + projects[i]}}
			if i+1 < len(projects) {
				row = append(row, InlineKeyboardButton{Text: projects[i+1], CallbackData: "vp:" + vid + ":" + projects[i+1]})
			}
			rows = append(rows, row)
		}
		_ = d.TG.EditMessage(ctx, chatID, msgID, "<b>Select Target Project for Voice Task:</b>", &InlineKeyboardMarkup{InlineKeyboard: rows})
	}
}

func (d *DirectorBot) handleVoiceProjectPick(ctx context.Context, chatID, msgID int64, vid, proj string) {
	d.mu.Lock()
	transcript, ok := d.pendingVoices[vid]
	delete(d.pendingVoices, vid)
	d.mu.Unlock()
	if !ok {
		_ = d.TG.EditMessage(ctx, chatID, msgID, "<b>Voice request expired.</b>", nil)
		return
	}
	dir, err := d.Pool.ResolveProjectDir(proj)
	if err != nil {
		_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("<b>Error:</b> <code>%s</code>", html.EscapeString(err.Error())), nil)
		return
	}
	job, err := d.Pool.SpawnJob(ctx, dir, transcript, false)
	if err != nil {
		_ = d.TG.EditMessage(ctx, chatID, msgID, fmt.Sprintf("<b>Launch Error:</b> <code>%s</code>", html.EscapeString(err.Error())), nil)
		return
	}
	_ = d.TG.EditMessage(ctx, chatID, msgID,
		fmt.Sprintf("<b>Parallel Worker Started</b>\nProject: <code>%s</code>\nJob: <code>%s</code>\nTask: <i>%s</i>",
			html.EscapeString(proj), html.EscapeString(job.ID), html.EscapeString(transcript)),
		mainMenuKB(d.Store.Snapshot("").WalkMode))
}

func (d *DirectorBot) handleTextCommand(ctx context.Context, chatID, msgID int64, text string, edit bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return
	}
	cmd := strings.ToLower(fields[0])
	if at := strings.IndexByte(cmd, '@'); at > 0 {
		cmd = cmd[:at]
	}

	snap := d.Store.Snapshot("")
	var out string
	kb := mainMenuKB(snap.WalkMode)

	switch cmd {
	case "/start", "/help", "/status":
		walkLabel := "OFF (Ask on PC)"
		if snap.WalkMode {
			walkLabel = "ON (Telegram Approvals)"
		}
		voiceLabel := "Confirm buttons"
		if snap.VoiceAutoRun {
			voiceLabel = "Auto-run immediately"
		}
		activeJobs := 0
		for _, j := range snap.Workers {
			if j.Status == "running" || j.Status == "queued" {
				activeJobs++
			}
		}
		out = fmt.Sprintf(
			"<b>AGY MISSION CONTROL v2.0 - DIRECTOR</b>\n"+
				"<b>Workspace:</b> <code>%s</code>\n"+
				"<b>Walk-Away Mode:</b> <code>%s</code>\n"+
				"<b>Voice STT:</b> <code>%s</code> (%s)\n"+
				"<b>Workers:</b> %d active / %d total | <b>Pending Approvals:</b> %d\n\n"+
				"<b>Commands:</b>\n"+
				"<code>/walkmode on|off</code> - Toggle remote hook approvals\n"+
				"<code>/voiceauto on|off</code> - Toggle instant voice launch\n"+
				"<code>/newproject &lt;name&gt; :: &lt;task&gt;</code> - Create repo + spawn agent\n"+
				"<code>/spawn &lt;project&gt; :: &lt;task&gt;</code> - Run parallel worker\n"+
				"<code>/jobs</code>, <code>/projects</code>, <code>/sessions</code>, <code>/tasks</code>, <code>/snapshot</code>\n"+
				"<i>Tip: Send any voice message to dictate a task hands-free.</i>",
			html.EscapeString(snap.ProjectName), walkLabel, html.EscapeString(snap.STTProvider), voiceLabel,
			activeJobs, len(snap.Workers), len(snap.PendingApprovals))

	case "/walk", "/walkmode":
		next := !snap.WalkMode
		if len(fields) >= 2 {
			arg := strings.ToLower(fields[1])
			next = (arg == "on" || arg == "true" || arg == "1")
		}
		updated, _ := d.Store.SetWalkMode(next)
		kb = mainMenuKB(updated.WalkMode)
		if updated.WalkMode {
			out = "<b>Walk-Away Mode ENABLED</b>\nMutating tool calls in Antigravity hooks will route approval buttons directly to Telegram."
		} else {
			out = "<b>Walk-Away Mode DISABLED</b>\nTools follow your normal IDE/CLI rules without pausing for Telegram."
		}

	case "/voiceauto":
		next := !snap.VoiceAutoRun
		if len(fields) >= 2 {
			arg := strings.ToLower(fields[1])
			next = (arg == "on" || arg == "true" || arg == "1")
		}
		updated, _ := d.Store.SetVoiceAutoRun(next)
		if updated.VoiceAutoRun {
			out = "<b>Voice Auto-Run ON</b>\nVoice messages will launch immediately in the current workspace or detected intent."
		} else {
			out = "<b>Voice Auto-Run OFF</b>\nVoice notes will display a transcript with action buttons before running."
		}

	case "/jobs":
		if len(snap.Workers) == 0 {
			out = "<b>Director Worker Pool</b>\nNo parallel workers executed yet."
		} else {
			var b strings.Builder
			b.WriteString("<b>Director Worker Pool</b>\n\n")
			var rows [][]InlineKeyboardButton
			for i, j := range snap.Workers {
				if i >= 6 {
					break
				}
				b.WriteString(fmt.Sprintf("<code>[%s]</code> <b>%s</b> (<code>%s</code>)\n<i>%s</i>\n\n",
					strings.ToUpper(j.Status), html.EscapeString(j.Title), html.EscapeString(j.ID), html.EscapeString(j.LastLine)))
				if j.Status == "running" || j.Status == "queued" {
					rows = append(rows, []InlineKeyboardButton{{Text: "Kill " + j.ID, CallbackData: "kill:" + j.ID}})
				}
			}
			rows = append(rows, mainMenuRow(snap.WalkMode))
			kb = &InlineKeyboardMarkup{InlineKeyboard: rows}
			out = strings.TrimSpace(b.String())
		}

	case "/projects":
		list, err := d.Pool.ListProjects()
		if err != nil {
			out = fmt.Sprintf("<b>Projects Error</b>\n<code>%s</code>", html.EscapeString(err.Error()))
		} else if len(list) == 0 {
			out = fmt.Sprintf("No projects found in <code>%s</code>.", html.EscapeString(d.Cfg.ProjectsRoot))
		} else {
			out = fmt.Sprintf("<b>Projects in</b> <code>%s</code>\n\n%s\n\nUse <code>/spawn &lt;name&gt; :: &lt;task&gt;</code>",
				html.EscapeString(d.Cfg.ProjectsRoot), html.EscapeString(strings.Join(list, ", ")))
		}

	case "/newproject":
		rest := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
		name, task := splitPair(rest)
		if name == "" || task == "" {
			out = "Usage: <code>/newproject my-api :: Create Go REST service with tests</code>"
		} else {
			job, err := d.Pool.CreateProject(ctx, name, task)
			if err != nil {
				out = fmt.Sprintf("<b>Create Project Error</b>\n<code>%s</code>", html.EscapeString(err.Error()))
			} else {
				out = fmt.Sprintf("<b>New Project Started</b>\nDir: <code>%s</code>\nJob: <code>%s</code>",
					html.EscapeString(job.ProjectDir), html.EscapeString(job.ID))
			}
		}

	case "/spawn":
		rest := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
		proj, task := splitPair(rest)
		if proj == "" || task == "" {
			out = "Usage: <code>/spawn tg-ops-commander :: Run tests and audit README</code>"
		} else {
			dir, err := d.Pool.ResolveProjectDir(proj)
			if err != nil {
				out = fmt.Sprintf("<b>Project Error</b>\n<code>%s</code>", html.EscapeString(err.Error()))
			} else {
				job, err := d.Pool.SpawnJob(ctx, dir, task, false)
				if err != nil {
					out = fmt.Sprintf("<b>Spawn Error</b>\n<code>%s</code>", html.EscapeString(err.Error()))
				} else {
					out = fmt.Sprintf("<b>Parallel Worker Queued</b>\nProject: <code>%s</code>\nJob: <code>%s</code>",
						html.EscapeString(proj), html.EscapeString(job.ID))
				}
			}
		}

	case "/kill":
		if len(fields) < 2 {
			out = "Usage: <code>/kill &lt;job_id&gt;</code>"
		} else if d.Pool.KillJob(fields[1]) {
			out = fmt.Sprintf("<b>Cancelled Job</b> <code>%s</code>", html.EscapeString(fields[1]))
		} else {
			out = fmt.Sprintf("Job <code>%s</code> not running.", html.EscapeString(fields[1]))
		}

	case "/sessions":
		ep, ok := d.Store.LoadLSEndpoint()
		if !ok {
			out = "<b>Antigravity IDE Sessions</b>\nNo active Language Server endpoint cached yet (runs automatically once a hook or MCP step executes inside Antigravity)."
		} else {
			convs, err := d.LS.ListConversations(ctx, ep.Address, ep.CSRFToken, 8)
			if err != nil {
				out = fmt.Sprintf("<b>IDE Sessions</b>\n<code>%s</code>", html.EscapeString(err.Error()))
			} else if len(convs) == 0 {
				out = "No active Antigravity conversations reported."
			} else {
				var b strings.Builder
				b.WriteString("<b>Antigravity Live Sessions</b>\n\n")
				for _, c := range convs {
					title := c.Annotations.Title
					if title == "" {
						title = c.State.Summary
					}
					if title == "" {
						title = c.ID
					}
					stateTag := strings.TrimPrefix(c.State.RunState, "RUN_STATE_")
					b.WriteString(fmt.Sprintf("<code>[%s]</code> <b>%s</b>\n", html.EscapeString(stateTag), html.EscapeString(title)))
				}
				out = strings.TrimSpace(b.String())
			}
		}

	case "/tasks":
		if len(snap.Tasks) == 0 {
			out = "No MCP mission tasks logged yet."
		} else {
			var b strings.Builder
			b.WriteString("<b>Mission Control Tasks</b>\n\n")
			for i, t := range snap.Tasks {
				if i >= 10 {
					break
				}
				b.WriteString(fmt.Sprintf("<code>[%s]</code> %s\n", strings.ToUpper(t.Status), html.EscapeString(t.Title)))
			}
			out = strings.TrimSpace(b.String())
		}

	case "/snapshot":
		if !snap.SentinelSnapshot.Found {
			out = "No <code>.agy_sentinel/SESSION_SNAPSHOT.md</code> found in current workspace."
		} else {
			out = fmt.Sprintf("<pre>%s</pre>", html.EscapeString(snap.SentinelSnapshot.RawText))
		}

	default:
		if strings.HasPrefix(cmd, "/") {
			out = fmt.Sprintf("Unknown command: <code>%s</code>", html.EscapeString(cmd))
		} else {
			// Plain text without slash acts as quick task prompt if unambiguous.
			job, err := d.launchFromIntent(ctx, text)
			if err != nil {
				out = fmt.Sprintf("<b>Dispatch Error</b>\n<code>%s</code>", html.EscapeString(err.Error()))
			} else {
				out = fmt.Sprintf("<b>Task Dispatched</b>\nJob: <code>%s</code> (%s)", html.EscapeString(job.ID), html.EscapeString(job.Title))
			}
		}
	}

	if edit && msgID > 0 {
		if err := d.TG.EditMessage(ctx, chatID, msgID, out, kb); err == nil {
			return
		}
	}
	_, _ = d.TG.SendMessage(ctx, chatID, out, kb)
}

func (d *DirectorBot) launchFromIntent(ctx context.Context, text string) (state.WorkerJob, error) {
	lower := strings.ToLower(strings.TrimSpace(text))
	if strings.HasPrefix(lower, "новый проект ") || strings.HasPrefix(lower, "new project ") {
		name, task := DeriveProjectNameAndTask(text)
		return d.Pool.CreateProject(ctx, name, task)
	}
	return d.Pool.SpawnJob(ctx, d.Cfg.WorkDir, text, false)
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9-]+`)

// DeriveProjectNameAndTask extracts a safe directory slug and task body from voice or text input.
func DeriveProjectNameAndTask(input string) (string, string) {
	trimmed := strings.TrimSpace(input)
	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{"новый проект ", "new project "} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(trimmed[len(prefix):])
			if left, right, ok := strings.Cut(rest, ":"); ok && strings.TrimSpace(right) != "" {
				slug := sanitizeSlug(left)
				if slug != "" {
					return slug, strings.TrimSpace(right)
				}
			}
			parts := strings.Fields(rest)
			if len(parts) >= 2 {
				slug := sanitizeSlug(parts[0])
				if slug != "" {
					return slug, strings.TrimSpace(strings.Join(parts[1:], " "))
				}
			}
		}
	}
	return fmt.Sprintf("voice-proj-%d", time.Now().Unix()%10000), trimmed
}

func sanitizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if len(s) < 2 {
		return ""
	}
	return s
}

func splitPair(raw string) (string, string) {
	if left, right, ok := strings.Cut(raw, "::"); ok {
		return strings.TrimSpace(left), strings.TrimSpace(right)
	}
	if left, right, ok := strings.Cut(raw, "|"); ok {
		return strings.TrimSpace(left), strings.TrimSpace(right)
	}
	parts := strings.Fields(raw)
	if len(parts) >= 2 {
		return parts[0], strings.TrimSpace(strings.Join(parts[1:], " "))
	}
	return "", ""
}

func mainMenuRow(walkOn bool) []InlineKeyboardButton {
	walkBtn := "WalkMode: OFF"
	if walkOn {
		walkBtn = "WalkMode: ON"
	}
	return []InlineKeyboardButton{
		{Text: walkBtn, CallbackData: "menu:walkmode"},
		{Text: "Jobs", CallbackData: "menu:jobs"},
		{Text: "Projects", CallbackData: "menu:projects"},
		{Text: "Sessions", CallbackData: "menu:sessions"},
	}
}

func mainMenuKB(walkOn bool) *InlineKeyboardMarkup {
	return &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{
			mainMenuRow(walkOn),
			{
				{Text: "Refresh Status", CallbackData: "menu:status"},
				{Text: "Tasks", CallbackData: "menu:tasks"},
				{Text: "Snapshot", CallbackData: "menu:snapshot"},
			},
		},
	}
}
