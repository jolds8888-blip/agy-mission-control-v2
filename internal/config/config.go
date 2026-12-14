package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings for agy-mission-control-v2.
type Config struct {
	BotToken        string
	APIBaseURL      string
	AllowedUserIDs  map[int64]struct{}
	DefaultChatID   int64
	ProjectsRoot    string
	DataDir         string
	WorkDir         string
	AgyBinary       string
	WorkerMode      string
	MaxParallelJobs int
	HookTimeout     time.Duration
	STTProvider     string // auto, groq, openai, local
	GroqAPIKey      string
	OpenAIAPIKey    string
	STTBaseURL      string
	STTModel        string
	STTLanguage     string
	STTLocalCmd     string
}

// Load reads environment variables and optional .env files without overwriting existing env vars.
func Load(workDir string, dataDir string, envFiles ...string) Config {
	home, _ := os.UserHomeDir()
	candidates := make([]string, 0, len(envFiles)+4)
	candidates = append(candidates, envFiles...)
	if workDir != "" {
		candidates = append(candidates, filepath.Join(workDir, ".env"))
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".gemini", "config", ".env"),
			filepath.Join(home, ".agy-mission-control-v2.env"),
			filepath.Join(home, ".env"),
		)
	}
	for _, p := range candidates {
		if p != "" {
			_ = loadDotEnvIfExists(p)
		}
	}

	if workDir == "" {
		if wd, err := os.Getwd(); err == nil {
			workDir = wd
		}
	}
	if dataDir == "" {
		dataDir = strings.TrimSpace(os.Getenv("AGY_MC_DATA_DIR"))
	}
	if dataDir == "" && home != "" {
		dataDir = filepath.Join(home, ".cache", "agy-mission-control-v2")
	}

	projRoot := strings.TrimSpace(os.Getenv("PROJECTS_ROOT"))
	if projRoot == "" && home != "" {
		projRoot = filepath.Join(home, "Projects")
	}

	allowed := parseInt64Set(os.Getenv("TELEGRAM_ALLOWED_USER_IDS"))
	defaultChat := parseInt64OrZero(os.Getenv("TELEGRAM_CHAT_ID"))
	if len(allowed) == 0 && defaultChat != 0 {
		allowed[defaultChat] = struct{}{}
	}
	if defaultChat == 0 && len(allowed) > 0 {
		defaultChat = firstSorted(allowed)
	}

	provider := strings.ToLower(strings.TrimSpace(envOr("STT_PROVIDER", "auto")))
	groqKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	openaiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	localCmd := strings.TrimSpace(os.Getenv("STT_LOCAL_CMD"))

	if provider == "auto" {
		switch {
		case groqKey != "":
			provider = "groq"
		case openaiKey != "":
			provider = "openai"
		case localCmd != "":
			provider = "local"
		default:
			provider = "none"
		}
	}

	sttBase := strings.TrimSpace(os.Getenv("STT_BASE_URL"))
	sttModel := strings.TrimSpace(os.Getenv("STT_MODEL"))
	switch provider {
	case "groq":
		if sttBase == "" {
			sttBase = "https://api.groq.com/openai/v1/audio/transcriptions"
		}
		if sttModel == "" {
			sttModel = "whisper-large-v3-turbo"
		}
	case "openai":
		if sttBase == "" {
			sttBase = "https://api.openai.com/v1/audio/transcriptions"
		}
		if sttModel == "" {
			sttModel = "whisper-1"
		}
	}

	return Config{
		BotToken:        strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		APIBaseURL:      strings.TrimRight(envOr("TELEGRAM_API_BASE_URL", "https://api.telegram.org"), "/"),
		AllowedUserIDs:  allowed,
		DefaultChatID:   defaultChat,
		ProjectsRoot:    projRoot,
		DataDir:         dataDir,
		WorkDir:         workDir,
		AgyBinary:       envOr("AGY_BINARY", "agy"),
		WorkerMode:      envOr("AGY_WORKER_MODE", "accept-edits"),
		MaxParallelJobs: parseIntOrDefault(os.Getenv("MAX_PARALLEL_JOBS"), 3),
		HookTimeout:     parseDurationOrDefault(os.Getenv("HOOK_APPROVAL_TIMEOUT"), 240*time.Second),
		STTProvider:     provider,
		GroqAPIKey:      groqKey,
		OpenAIAPIKey:    openaiKey,
		STTBaseURL:      sttBase,
		STTModel:        sttModel,
		STTLanguage:     strings.TrimSpace(os.Getenv("STT_LANGUAGE")),
		STTLocalCmd:     localCmd,
	}
}

// TelegramConfigured reports whether BotToken and at least one authorized user ID exist.
func (c Config) TelegramConfigured() bool {
	return c.BotToken != "" && len(c.AllowedUserIDs) > 0
}

// OrderedAllowedIDs returns deterministic ascending slice of authorized Telegram user IDs.
func (c Config) OrderedAllowedIDs() []int64 {
	out := make([]int64, 0, len(c.AllowedUserIDs))
	for id := range c.AllowedUserIDs {
		out = append(out, id)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// STTKey returns the active bearer token for cloud Whisper transcription.
func (c Config) STTKey() string {
	switch c.STTProvider {
	case "groq":
		return c.GroqAPIKey
	case "openai":
		return c.OpenAIAPIKey
	default:
		return ""
	}
}

func firstSorted(m map[int64]struct{}) int64 {
	var min int64
	first := true
	for k := range m {
		if first || k < min {
			min = k
			first = false
		}
	}
	return min
}

func loadDotEnvIfExists(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && os.Getenv(k) == "" && v != "" {
			_ = os.Setenv(k, v)
		}
	}
	return sc.Err()
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func parseInt64Set(raw string) map[int64]struct{} {
	set := make(map[int64]struct{})
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if id, err := strconv.ParseInt(p, 10, 64); err == nil && id != 0 {
			set[id] = struct{}{}
		}
	}
	return set
}

func parseInt64OrZero(raw string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func parseIntOrDefault(raw string, def int) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v <= 0 {
		return def
	}
	return v
}

func parseDurationOrDefault(raw string, def time.Duration) time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || d <= 0 {
		return def
	}
	return d
}
