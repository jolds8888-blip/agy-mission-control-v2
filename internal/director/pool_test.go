package director

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
)

type mockProcessFactory struct {
	mu       sync.Mutex
	invoked  [][]string
	delay    time.Duration
	streamNL string
}

func (m *mockProcessFactory) Start(ctx context.Context, _ string, bin string, args []string) (io.ReadCloser, func() error, error) {
	m.mu.Lock()
	m.invoked = append(m.invoked, append([]string{bin}, args...))
	m.mu.Unlock()

	pr, pw := io.Pipe()
	doneCh := make(chan error, 1)
	go func() {
		defer pw.Close()
		if m.delay > 0 {
			select {
			case <-ctx.Done():
				doneCh <- ctx.Err()
				return
			case <-time.After(m.delay):
			}
		}
		_, _ = io.WriteString(pw, m.streamNL)
		doneCh <- nil
	}()
	return pr, func() error { return <-doneCh }, nil
}

func TestParallelWorkerPoolAndProjectCreation(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "data"), tmp, false, "none")
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	var finMu sync.Mutex
	finished := map[string]state.WorkerJob{}
	doneSig := make(chan struct{}, 4)

	factory := &mockProcessFactory{
		streamNL: `{"type":"status","message":"Scanning repository"}` + "\n" + `{"type":"final","result":"All unit tests passed cleanly"}` + "\n",
	}

	cfg := config.Config{
		ProjectsRoot:    filepath.Join(tmp, "Projects"),
		WorkDir:         tmp,
		AgyBinary:       "agy",
		WorkerMode:      "accept-edits",
		MaxParallelJobs: 2,
	}
	pool := NewPool(cfg, store, factory, func(job state.WorkerJob) {
		finMu.Lock()
		finished[job.ID] = job
		finMu.Unlock()
		doneSig <- struct{}{}
	})

	// Path traversal project name must be rejected.
	if _, err := pool.CreateProject(context.Background(), "../../etc", "hack"); !errors.Is(err, ErrInvalidProjectName) {
		t.Fatalf("expected ErrInvalidProjectName, got %v", err)
	}

	// Valid new project creates directory and launches worker with --new-project.
	job1, err := pool.CreateProject(context.Background(), "alpha-service", "Build health endpoint")
	if err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.ProjectsRoot, "alpha-service")); err != nil {
		t.Fatalf("expected new project directory to exist: %v", err)
	}

	// Second parallel worker in existing project.
	job2, err := pool.SpawnJob(context.Background(), cfg.WorkDir, "Run linter", false)
	if err != nil {
		t.Fatalf("SpawnJob failed: %v", err)
	}

	for i := 0; i < 2; i++ {
		select {
		case <-doneSig:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for parallel workers to finish")
		}
	}

	finMu.Lock()
	defer finMu.Unlock()
	if finished[job1.ID].Status != "done" || !strings.Contains(finished[job1.ID].Summary, "All unit tests passed") {
		t.Fatalf("unexpected job1 result: %+v", finished[job1.ID])
	}
	if finished[job2.ID].Status != "done" {
		t.Fatalf("unexpected job2 result: %+v", finished[job2.ID])
	}
}
