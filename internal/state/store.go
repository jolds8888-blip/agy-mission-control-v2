package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// TaskItem represents a tracked IDE or CLI mission item.
type TaskItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"` // pending, running, done, failed
	Detail    string `json:"detail,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

// WorkerJob represents a parallel `agy` worker launched by the Director daemon or MCP.
type WorkerJob struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	ProjectDir string `json:"projectDir"`
	Prompt     string `json:"prompt"`
	Status     string `json:"status"` // queued, running, done, failed, killed
	LastLine   string `json:"lastLine,omitempty"`
	Summary    string `json:"summary,omitempty"`
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

// ApprovalRequest coordinates remote Telegram decisions for PreToolUse, Stop, or MCP choice prompts.
type ApprovalRequest struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"` // pretool, stop, choice
	ToolName       string   `json:"toolName,omitempty"`
	CommandSummary string   `json:"commandSummary"`
	Cwd            string   `json:"cwd,omitempty"`
	ConversationID string   `json:"conversationId,omitempty"`
	Options        []string `json:"options,omitempty"`
	Status         string   `json:"status"` // pending, allow, deny, ask, continue, chosen, timeout
	Reason         string   `json:"reason,omitempty"`
	ChosenOption   string   `json:"chosenOption,omitempty"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

// SnapshotSummary captures .agy_sentinel/SESSION_SNAPSHOT.md digest when present.
type SnapshotSummary struct {
	Found   bool   `json:"found"`
	RawText string `json:"rawText,omitempty"`
}

// LSEndpoint caches the live Antigravity Language Server address for ConversationService bridge calls.
type LSEndpoint struct {
	Address   string `json:"address"`
	CSRFToken string `json:"csrfToken"`
	ProjectID string `json:"projectId,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

// MissionState is the unified control-plane payload rendered in the MCP App UI and Telegram bot.
type MissionState struct {
	ProjectName      string            `json:"projectName"`
	WorkDir          string            `json:"workDir"`
	WalkMode         bool              `json:"walkMode"`
	VoiceAutoRun     bool              `json:"voiceAutoRun"`
	STTProvider      string            `json:"sttProvider"`
	TelegramEnabled  bool              `json:"telegramEnabled"`
	Tasks            []TaskItem        `json:"tasks"`
	Workers          []WorkerJob       `json:"workers"`
	PendingApprovals []ApprovalRequest `json:"pendingApprovals"`
	SentinelSnapshot SnapshotSummary   `json:"sentinelSnapshot"`
	LastAlert        string            `json:"lastAlert,omitempty"`
	UpdatedAt        string            `json:"updatedAt"`
}

// Store provides thread-safe atomic disk persistence across MCP server, Director daemon, and Hook processes.
type Store struct {
	mu           sync.Mutex
	dataDir      string
	filePath     string
	approvalsDir string
	lsFile       string
	workDir      string
	tgEnabled    bool
	sttProvider  string
}

// NewStore initializes the persistent state directory and state files.
func NewStore(dataDir, workDir string, tgEnabled bool, sttProvider string) (*Store, error) {
	if dataDir == "" {
		home, _ := os.UserHomeDir()
		dataDir = filepath.Join(home, ".cache", "agy-mission-control-v2")
	}
	approvalsDir := filepath.Join(dataDir, "approvals")
	if err := os.MkdirAll(approvalsDir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		dataDir:      dataDir,
		filePath:     filepath.Join(dataDir, "mission_state.json"),
		approvalsDir: approvalsDir,
		lsFile:       filepath.Join(dataDir, "ls_endpoint.json"),
		workDir:      workDir,
		tgEnabled:    tgEnabled,
		sttProvider:  sttProvider,
	}
	// Ensure initial state file exists on disk so multi-process hooks share flags cleanly.
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(s.filePath); os.IsNotExist(err) {
		st := s.defaultStateLocked()
		_ = writeJSONAtomic(s.filePath, st)
	}
	return s, nil
}

// DataDir returns the configured persistent directory path.
func (s *Store) DataDir() string {
	return s.dataDir
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (s *Store) defaultStateLocked() MissionState {
	proj := filepath.Base(s.workDir)
	if proj == "" || proj == "." || proj == string(filepath.Separator) {
		proj = "Antigravity Workspace"
	}
	return MissionState{
		ProjectName:      proj,
		WorkDir:          s.workDir,
		STTProvider:      s.sttProvider,
		TelegramEnabled:  s.tgEnabled,
		Tasks:            []TaskItem{},
		Workers:          []WorkerJob{},
		PendingApprovals: []ApprovalRequest{},
		UpdatedAt:        nowRFC3339(),
	}
}

func (s *Store) loadLocked() MissionState {
	st := s.defaultStateLocked()
	raw, err := os.ReadFile(s.filePath)
	if err == nil {
		if err := json.Unmarshal(raw, &st); err == nil {
			if st.Tasks == nil {
				st.Tasks = []TaskItem{}
			}
			if st.Workers == nil {
				st.Workers = []WorkerJob{}
			}
		}
	}
	st.TelegramEnabled = s.tgEnabled
	if s.sttProvider != "" {
		st.STTProvider = s.sttProvider
	}
	if s.workDir != "" && st.WorkDir == "" {
		st.WorkDir = s.workDir
	}
	return st
}

// Snapshot reads the latest state, live pending approvals, and optional Sentinel snapshot.
func (s *Store) Snapshot(cwdOverride string) MissionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	targetCwd := s.workDir
	if strings.TrimSpace(cwdOverride) != "" {
		targetCwd = cwdOverride
	}
	if targetCwd != "" {
		snapPath := filepath.Join(targetCwd, ".agy_sentinel", "SESSION_SNAPSHOT.md")
		if raw, err := os.ReadFile(snapPath); err == nil {
			txt := strings.TrimSpace(string(raw))
			if len(txt) > 1500 {
				txt = txt[:1500] + "\n...(truncated)"
			}
			st.SentinelSnapshot = SnapshotSummary{Found: true, RawText: txt}
		} else {
			st.SentinelSnapshot = SnapshotSummary{Found: false}
		}
	}
	st.PendingApprovals = s.listPendingApprovalsLocked()
	return st
}

// SetWalkMode updates Walk-Away approval gating mode atomically.
func (s *Store) SetWalkMode(enabled bool) (MissionState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.WalkMode = enabled
	st.UpdatedAt = nowRFC3339()
	return st, writeJSONAtomic(s.filePath, st)
}

// IsWalkModeEnabled returns current Walk-Away mode status.
func (s *Store) IsWalkModeEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked().WalkMode
}

// SetVoiceAutoRun toggles whether voice notes launch immediately or prompt for action confirmation.
func (s *Store) SetVoiceAutoRun(enabled bool) (MissionState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.VoiceAutoRun = enabled
	st.UpdatedAt = nowRFC3339()
	return st, writeJSONAtomic(s.filePath, st)
}

// UpsertTask adds or updates a tracked task item.
func (s *Store) UpsertTask(id, title, status, detail string) (TaskItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(title) == "" {
		return TaskItem{}, fmt.Errorf("title is required")
	}
	if status == "" {
		status = "running"
	}
	st := s.loadLocked()
	if id == "" {
		id = fmt.Sprintf("task-%d", time.Now().UnixNano()%1000000)
	}
	item := TaskItem{
		ID:        id,
		Title:     title,
		Status:    status,
		Detail:    detail,
		UpdatedAt: nowRFC3339(),
	}
	updated := false
	for i := range st.Tasks {
		if st.Tasks[i].ID == id {
			st.Tasks[i] = item
			updated = true
			break
		}
	}
	if !updated {
		st.Tasks = append([]TaskItem{item}, st.Tasks...)
		if len(st.Tasks) > 40 {
			st.Tasks = st.Tasks[:40]
		}
	}
	st.UpdatedAt = nowRFC3339()
	return item, writeJSONAtomic(s.filePath, st)
}

// ToggleTask flips a task between running and done.
func (s *Store) ToggleTask(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	for i := range st.Tasks {
		if st.Tasks[i].ID == id {
			if st.Tasks[i].Status == "done" {
				st.Tasks[i].Status = "running"
			} else {
				st.Tasks[i].Status = "done"
			}
			st.Tasks[i].UpdatedAt = nowRFC3339()
			st.UpdatedAt = nowRFC3339()
			return true, writeJSONAtomic(s.filePath, st)
		}
	}
	return false, nil
}

// ClearDone removes completed tasks.
func (s *Store) ClearDone() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	kept := make([]TaskItem, 0, len(st.Tasks))
	removed := 0
	for _, t := range st.Tasks {
		if t.Status == "done" {
			removed++
			continue
		}
		kept = append(kept, t)
	}
	st.Tasks = kept
	st.UpdatedAt = nowRFC3339()
	return removed, writeJSONAtomic(s.filePath, st)
}

// UpsertWorker records or updates a parallel WorkerJob.
func (s *Store) UpsertWorker(job WorkerJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	found := false
	for i := range st.Workers {
		if st.Workers[i].ID == job.ID {
			st.Workers[i] = job
			found = true
			break
		}
	}
	if !found {
		st.Workers = append([]WorkerJob{job}, st.Workers...)
		if len(st.Workers) > 30 {
			st.Workers = st.Workers[:30]
		}
	}
	st.UpdatedAt = nowRFC3339()
	return writeJSONAtomic(s.filePath, st)
}

// RecordAlert updates LastAlert in MissionState.
func (s *Store) RecordAlert(msg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.LastAlert = msg
	st.UpdatedAt = nowRFC3339()
	return writeJSONAtomic(s.filePath, st)
}

// SaveApproval creates or updates an ApprovalRequest file for cross-process hook coordination.
func (s *Store) SaveApproval(req ApprovalRequest) error {
	if req.ID == "" {
		return fmt.Errorf("approval id required")
	}
	now := nowRFC3339()
	if req.CreatedAt == "" {
		req.CreatedAt = now
	}
	req.UpdatedAt = now
	path := filepath.Join(s.approvalsDir, sanitizeID(req.ID)+".json")
	return writeJSONAtomic(path, req)
}

// GetApproval fetches one ApprovalRequest by ID.
func (s *Store) GetApproval(id string) (ApprovalRequest, error) {
	var req ApprovalRequest
	path := filepath.Join(s.approvalsDir, sanitizeID(id)+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return req, err
	}
	err = json.Unmarshal(raw, &req)
	return req, err
}

// ResolveApproval writes a decision into an existing pending ApprovalRequest.
func (s *Store) ResolveApproval(id, status, reason, chosen string) (ApprovalRequest, error) {
	req, err := s.GetApproval(id)
	if err != nil {
		return ApprovalRequest{}, err
	}
	req.Status = status
	if reason != "" {
		req.Reason = reason
	}
	if chosen != "" {
		req.ChosenOption = chosen
	}
	err = s.SaveApproval(req)
	return req, err
}

func (s *Store) listPendingApprovalsLocked() []ApprovalRequest {
	entries, err := os.ReadDir(s.approvalsDir)
	if err != nil {
		return []ApprovalRequest{}
	}
	var out []ApprovalRequest
	cutoff := time.Now().UTC().Add(-15 * time.Minute)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(s.approvalsDir, e.Name())
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var req ApprovalRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			continue
		}
		if req.Status == "pending" {
			out = append(out, req)
		} else if t, err := time.Parse(time.RFC3339, req.UpdatedAt); err == nil && t.Before(cutoff) {
			_ = os.Remove(p)
		}
	}
	if out == nil {
		out = []ApprovalRequest{}
	}
	return out
}

// SaveLSEndpoint persists ANTIGRAVITY_LS_ADDRESS and CSRF token discovered during hook/MCP execution.
func (s *Store) SaveLSEndpoint(ep LSEndpoint) error {
	if ep.Address == "" || ep.CSRFToken == "" {
		return nil
	}
	ep.UpdatedAt = nowRFC3339()
	return writeJSONAtomic(s.lsFile, ep)
}

// LoadLSEndpoint returns the last cached Antigravity Language Server connection info.
func (s *Store) LoadLSEndpoint() (LSEndpoint, bool) {
	var ep LSEndpoint
	raw, err := os.ReadFile(s.lsFile)
	if err != nil {
		return ep, false
	}
	if err := json.Unmarshal(raw, &ep); err != nil || ep.Address == "" {
		return ep, false
	}
	return ep, true
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func writeJSONAtomic(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
