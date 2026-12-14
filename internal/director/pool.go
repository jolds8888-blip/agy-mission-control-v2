package director

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
)

var (
	// ErrInvalidProjectName blocks path traversal or special characters when creating project directories.
	ErrInvalidProjectName = errors.New("project name must match ^[a-zA-Z0-9][a-zA-Z0-9_-]{1,63}$")
	validProjectRe        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{1,63}$`)
)

// CompletionCallback receives a finished WorkerJob for Telegram reporting.
type CompletionCallback func(job state.WorkerJob)

// CommandFactory spawns an external worker process and returns a ReadCloser over combined output.
type CommandFactory interface {
	Start(ctx context.Context, workDir string, bin string, args []string) (io.ReadCloser, func() error, error)
}

type execFactory struct{}

func (execFactory) Start(ctx context.Context, workDir, bin string, args []string) (io.ReadCloser, func() error, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	return stdout, cmd.Wait, nil
}

// Pool manages parallel `agy` CLI workers bounded by a concurrency semaphore.
type Pool struct {
	Cfg      config.Config
	Store    *state.Store
	Factory  CommandFactory
	OnFinish CompletionCallback

	sem     chan struct{}
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
	seq     int
}

// NewPool initializes a Director worker pool.
func NewPool(cfg config.Config, store *state.Store, factory CommandFactory, onFinish CompletionCallback) *Pool {
	if factory == nil {
		factory = execFactory{}
	}
	maxJobs := cfg.MaxParallelJobs
	if maxJobs <= 0 {
		maxJobs = 3
	}
	return &Pool{
		Cfg:      cfg,
		Store:    store,
		Factory:  factory,
		OnFinish: onFinish,
		sem:      make(chan struct{}, maxJobs),
		cancels:  make(map[string]context.CancelFunc),
	}
}

// ListProjects returns up to 16 workspace directories under ProjectsRoot.
func (p *Pool) ListProjects() ([]string, error) {
	entries, err := os.ReadDir(p.Cfg.ProjectsRoot)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) > 16 {
		names = names[:16]
	}
	return names, nil
}

// ResolveProjectDir maps a project name or current default workspace safely inside ProjectsRoot.
func (p *Pool) ResolveProjectDir(project string) (string, error) {
	project = strings.TrimSpace(project)
	if project == "" || project == "." || strings.EqualFold(project, "current") {
		if p.Cfg.WorkDir != "" {
			return p.Cfg.WorkDir, nil
		}
		return p.Cfg.ProjectsRoot, nil
	}
	if !validProjectRe.MatchString(project) {
		return "", ErrInvalidProjectName
	}
	target := filepath.Join(p.Cfg.ProjectsRoot, project)
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("project directory not found: %s", target)
	}
	return target, nil
}

// CreateProject initializes a brand new project folder (with git init) and spawns an `agy` worker inside it.
func (p *Pool) CreateProject(ctx context.Context, name, prompt string) (state.WorkerJob, error) {
	name = strings.TrimSpace(name)
	if !validProjectRe.MatchString(name) {
		return state.WorkerJob{}, ErrInvalidProjectName
	}
	if strings.TrimSpace(prompt) == "" {
		return state.WorkerJob{}, fmt.Errorf("initial task prompt is required")
	}
	target := filepath.Join(p.Cfg.ProjectsRoot, name)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return state.WorkerJob{}, err
	}
	// Best-effort git init so Antigravity discovers a clean repo root.
	if _, err := os.Stat(filepath.Join(target, ".git")); os.IsNotExist(err) {
		_ = exec.CommandContext(ctx, "git", "init", "-b", "main", target).Run()
	}
	return p.SpawnJob(ctx, target, prompt, true)
}

// SpawnJob schedules a parallel `agy` worker asynchronously and returns its initial WorkerJob record.
func (p *Pool) SpawnJob(parentCtx context.Context, projectDir, prompt string, newProjectFlag bool) (state.WorkerJob, error) {
	if strings.TrimSpace(prompt) == "" {
		return state.WorkerJob{}, fmt.Errorf("task prompt cannot be empty")
	}
	if projectDir == "" {
		projectDir = p.Cfg.WorkDir
	}

	p.mu.Lock()
	p.seq++
	id := fmt.Sprintf("job-%d-%d", time.Now().Unix()%10000, p.seq)
	jobCtx, cancel := context.WithCancel(parentCtx)
	p.cancels[id] = cancel
	p.mu.Unlock()

	title := filepath.Base(projectDir)
	if title == "" || title == "." {
		title = "workspace"
	}

	job := state.WorkerJob{
		ID:         id,
		Title:      title,
		ProjectDir: projectDir,
		Prompt:     prompt,
		Status:     "queued",
		LastLine:   "Waiting for worker slot...",
		StartedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	_ = p.Store.UpsertWorker(job)

	go p.runWorker(jobCtx, job, newProjectFlag)
	return job, nil
}

// KillJob cancels a running or queued WorkerJob by ID.
func (p *Pool) KillJob(id string) bool {
	p.mu.Lock()
	cancel, ok := p.cancels[id]
	p.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

func (p *Pool) runWorker(ctx context.Context, job state.WorkerJob, newProjectFlag bool) {
	defer func() {
		p.mu.Lock()
		if cancel, ok := p.cancels[job.ID]; ok {
			cancel()
			delete(p.cancels, job.ID)
		}
		p.mu.Unlock()
	}()

	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-ctx.Done():
		job.Status = "killed"
		job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		job.Summary = "Cancelled before starting"
		_ = p.Store.UpsertWorker(job)
		if p.OnFinish != nil {
			p.OnFinish(job)
		}
		return
	}

	job.Status = "running"
	job.LastLine = "Launching agy worker..."
	_ = p.Store.UpsertWorker(job)

	args := []string{
		"-p", job.Prompt,
		"--output-format", "stream-json",
		"--mode", p.Cfg.WorkerMode,
		"--add-dir", job.ProjectDir,
	}
	if newProjectFlag {
		args = append(args, "--new-project")
	}

	reader, waitFn, err := p.Factory.Start(ctx, job.ProjectDir, p.Cfg.AgyBinary, args)
	if err != nil {
		job.Status = "failed"
		job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		job.Summary = fmt.Sprintf("Failed to launch %s: %v", p.Cfg.AgyBinary, err)
		_ = p.Store.UpsertWorker(job)
		if p.OnFinish != nil {
			p.OnFinish(job)
		}
		return
	}

	var tailLines []string
	var finalResult string
	sc := bufio.NewScanner(reader)
	sc.Buffer(make([]byte, 0, 32*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		parsed := extractStreamSnippet(line)
		if parsed != "" {
			job.LastLine = truncate(parsed, 180)
			finalResult = parsed
			tailLines = append(tailLines, parsed)
			if len(tailLines) > 10 {
				tailLines = tailLines[1:]
			}
			_ = p.Store.UpsertWorker(job)
		}
	}
	_ = reader.Close()
	waitErr := waitFn()

	job.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	switch {
	case ctx.Err() != nil:
		job.Status = "killed"
		job.Summary = "Worker cancelled by operator"
	case waitErr != nil:
		job.Status = "failed"
		if finalResult != "" {
			job.Summary = truncate(finalResult, 1200)
		} else {
			job.Summary = fmt.Sprintf("Exited with error: %v", waitErr)
		}
	default:
		job.Status = "done"
		if finalResult != "" {
			job.Summary = truncate(finalResult, 1200)
		} else if len(tailLines) > 0 {
			job.Summary = truncate(strings.Join(tailLines, "\n"), 1200)
		} else {
			job.Summary = "Completed cleanly with no text output."
		}
	}
	_ = p.Store.UpsertWorker(job)

	if p.OnFinish != nil {
		p.OnFinish(job)
	}
}

func extractStreamSnippet(line string) string {
	if !strings.HasPrefix(line, "{") {
		return line
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return line
	}
	for _, key := range []string{"result", "text", "message", "summary", "error"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}
