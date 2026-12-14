package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jolds8888-blip/agy-mission-control-v2/internal/antigravity"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/config"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/director"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/hooks"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/mcp"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/state"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/stt"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/telegram"
	"github.com/jolds8888-blip/agy-mission-control-v2/internal/ui"
)

const version = "2.0.0"

func main() {
	dataDir := flag.String("data_dir", "", "Persistent directory for state, approvals, and LS cache")
	cwdFlag := flag.String("cwd", "", "Default workspace directory")
	envFile := flag.String("env", "", "Optional explicit .env path")
	directorMode := flag.Bool("director", false, "Run standalone Telegram Director & Voice Orchestrator daemon")
	hookPreTool := flag.Bool("hook-pretool", false, "Run Antigravity PreToolUse hook handler (reads stdin JSON)")
	hookStop := flag.Bool("hook-stop", false, "Run Antigravity Stop hook handler (reads stdin JSON)")
	statusJSON := flag.Bool("status-json", false, "Print MissionState JSON snapshot and exit")
	flag.Parse()

	cfg := config.Load(*cwdFlag, *dataDir, *envFile)
	tg := telegram.NewClient(cfg)
	transcriber := stt.NewTranscriber(cfg)

	store, err := state.NewStore(cfg.DataDir, cfg.WorkDir, tg.Configured(), cfg.STTProvider)
	if err != nil {
		log.Fatalf("state store error: %v", err)
	}

	if *statusJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(store.Snapshot(""))
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *hookPreTool {
		if err := hooks.HandlePreToolUse(ctx, cfg, store, tg, os.Stdin, os.Stdout, 250*time.Millisecond); err != nil {
			log.Printf("hook-pretool error: %v", err)
		}
		return
	}

	if *hookStop {
		if err := hooks.HandleStop(ctx, store, tg, os.Stdin, os.Stdout, 15*time.Second); err != nil {
			log.Printf("hook-stop error: %v", err)
		}
		return
	}

	logger := log.New(os.Stderr, "[agy-mc-v2] ", log.LstdFlags)

	pool := director.NewPool(cfg, store, nil, func(job state.WorkerJob) {
		if tg.Configured() {
			msg := fmt.Sprintf("<b>WORKER %s</b>\n<b>Job:</b> <code>%s</code> (%s)\n<b>Summary:</b>\n<pre>%s</pre>",
				strings.ToUpper(job.Status),
				html.EscapeString(job.ID),
				html.EscapeString(job.Title),
				html.EscapeString(job.Summary),
			)
			_, _ = tg.SendMessage(context.Background(), cfg.DefaultChatID, msg, nil)
		}
	})

	if *directorMode {
		bot := telegram.NewDirectorBot(cfg, tg, store, transcriber, pool, antigravity.NewLSClient(), logger)
		logger.Printf("starting Director daemon (STT=%s max_parallel=%d projects=%s)",
			cfg.STTProvider, cfg.MaxParallelJobs, cfg.ProjectsRoot)
		if err := bot.Run(ctx); err != nil {
			log.Fatalf("director error: %v", err)
		}
		return
	}

	// Default mode: MCP App stdio server (plus background Director poller if credentials exist and AGY_MC_POLL_IN_MCP=true).
	if os.Getenv("AGY_MC_POLL_IN_MCP") == "true" && tg.Configured() {
		bot := telegram.NewDirectorBot(cfg, tg, store, transcriber, pool, antigravity.NewLSClient(), logger)
		go func() {
			_ = bot.Run(ctx)
		}()
	}

	srv := mcp.NewServer(store, tg, pool, ui.HTML, version)
	if err := srv.ServeStdio(ctx, os.Stdin, os.Stdout); err != nil {
		log.Fatalf("mcp stdio error: %v", err)
	}
}
