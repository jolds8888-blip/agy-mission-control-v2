<div align="center">

<p align="center">
  <img src="assets/hero-banner.png" alt="agy-mission-control-v2 Hero Banner" width="100%" />
</p>

<h1>🎛️ agy-mission-control-v2</h1>

<p>
  <strong>Full-Scale Antigravity 2.0 Remote Director: Voice-to-Task Telegram Orchestrator, Walk-Away PreToolUse/Stop Hook Approvals, Parallel <code>agy</code> Worker Pool &amp; Interactive MCP App Side-Pane UI</strong>
</p>

<p>
  <a href="#-architecture"><img src="https://img.shields.io/badge/Release-v2.0_Major_Overhaul-0f172a?style=for-the-badge" alt="Release v2.0"></a>
  <a href="#-60-second-quickstart"><img src="https://img.shields.io/badge/Quickstart-Plugin_%7C_Director-06b6d4?style=for-the-badge" alt="Quickstart"></a>
  <a href="https://github.com/jolds8888-blip/agy-mission-control-v2/actions"><img src="https://img.shields.io/badge/CI-Go_Race_Tests-10b981?style=for-the-badge&logo=githubactions&logoColor=white" alt="CI Status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-f59e0b?style=for-the-badge" alt="MIT License"></a>
</p>

<p>
  <a href="https://t.me/dmitry_vac"><img src="https://img.shields.io/badge/Telegram-10b981?style=flat-square&logo=telegram&logoColor=white" alt="Telegram"></a>
  <img src="https://img.shields.io/badge/Runtime-Pure_Go_1.21_+_MCP_App-0284c7?style=flat-square&logo=go&logoColor=white" alt="Pure Go 1.21">
  <img src="https://img.shields.io/badge/Voice_STT-Groq_%7C_OpenAI_%7C_Local-0d9488?style=flat-square" alt="Voice STT">
</p>

</div>

---

## 🚀 What Changed in v2.0 (Global Architectural Overhaul)

[`agy-mission-control`](https://github.com/jolds8888-blip/agy-mission-control) v1 solved basic status pings from IDE side-pane to Telegram.
**`agy-mission-control-v2`** transforms that bridge into a **full two-way autonomous Director & Remote Control Plane** built for mobile and hands-free workflows:

| Capability | v1.0 Foundation | v2.0 Global Overhaul |
| :--- | :--- | :--- |
| **Voice Dictation (STT)** | Not available | **Telegram Voice Notes -> Text -> Task** via Groq (`whisper-large-v3-turbo`), OpenAI `whisper-1`, or local Whisper CLI |
| **Remote Hook Approvals** | Passive alerts only | **Walk-Away Mode (`/walkmode on`)**: routes `PreToolUse` &amp; `Stop` hooks to Telegram with **`Allow` / `Deny` / `Ask on PC`** buttons |
| **Parallel Worker Pool** | Single IDE chat only | **Director `--director` daemon** launches concurrent `agy` workers across different repos (`--new-project` &amp; `--add-dir`) |
| **Agent Choice Prompts** | Local terminal only | **MCP Tool `ask_telegram_choice`**: lets the agent send inline button choices to Telegram and wait for your tap |
| **Access Security** | Single chat ID check | **Strict numeric `TELEGRAM_ALLOWED_USER_IDS` RBAC** + path-traversal validation on `/newproject` |
| **Side-Pane MCP App UI** | Basic task board | Live **Walk-Away Toggle**, **Pending Hook Approvals**, **Parallel Director Workers** &amp; Sentinel Snapshot |

---

## 🖥️ Director UI &amp; Walk-Away Hook Engine

<table>
  <tr>
    <td width="50%" align="center">
      <strong>Voice-to-Task Launcher &amp; Parallel Worker Pool</strong><br/><br/>
      <img src="assets/director-telegram-ui.png" alt="Telegram Director Voice and Workers" width="100%"/><br/><br/>
      <sub>Record a voice memo in Telegram, choose current workspace, pick a project, or spin up a brand-new git repo in one tap.</sub>
    </td>
    <td width="50%" align="center">
      <strong>Synchronous PreToolUse Hook Gate</strong><br/><br/>
      <img src="assets/code-card-preview.png" alt="Go PreToolUse Hook Code" width="100%"/><br/><br/>
      <sub>Zero-latency pass-through at your desk; instant Telegram button routing when <code>WalkMode</code> is toggled ON.</sub>
    </td>
  </tr>
</table>

---

## 🏗️ Architecture

```mermaid
flowchart TB
    U["📱 Operator in Telegram\nVoice Note / Text / Inline Tap"] -->|"Long-Poll (No Public Port)"| D["🎛️ Director Daemon (--director)\nRBAC + STT + Worker Pool"]
    D -->|"Groq / OpenAI / Local CLI"| S["🎙️ Whisper STT Engine"]
    S -->|"Transcript"| D
    D -->|"--new-project / --add-dir / stream-json"| P["⚡ Parallel agy Workers\nBounded Semaphore Pool"]
    D <-->|"approvals/*.json"| H["🪝 Antigravity Hooks\n--hook-pretool & --hook-stop"]
    H -->|"decision: allow / deny / ask"| A["🤖 Antigravity 2.0 Agent"]
    A <-->|"MCP Stdio + Side-Pane UI"| M["🖥️ MCP App Dashboard\nask_telegram_choice &amp; spawn_worker_job"]
```

---

## 🎙️ Voice, Director &amp; Hosting Design Notes

- **Hands-Free Voice Dictation:** Speak tasks in Russian or English directly to your Telegram bot. Say *"New project price-watcher: build a scraper with tests"* and tap **New Project** (or enable `/voiceauto on` for zero-tap automatic execution).
- **Walk-Away Approval Scope (Honest Security Note):** Inside workspace sessions, `PreToolUse` returning `{"decision":"allow"}` executes commands without pausing for a desktop click. Host-level sandbox overrides (e.g. `BypassSandbox` or protected system paths) remain fail-closed inside Antigravity IDE by design and automatically fall back to desktop prompts on timeout (`Ask on PC`).
- **Where to Host `--director` (Laptop vs VPS vs Render):** Because Telegram uses **outbound long-polling** (`getUpdates`), `--director` needs **zero open ports or static IP** and uses ~12 MB RAM on your Linux workstation or an always-on Ubuntu VPS (`systemd --user` or system service). Ephemeral free web tiers like Render sleep after 15 minutes and do not hold your local repos or authenticated `agy` session. See the full setup &amp; hosting blueprint in [`docs/HOSTING_AND_VOICE_GUIDE.md`](docs/HOSTING_AND_VOICE_GUIDE.md).

---

## ⚡ 60-Second Quickstart

```bash
git clone git@github.com:jolds8888-blip/agy-mission-control-v2.git
cd agy-mission-control-v2

# 1. Build self-contained MCP App HTML + static Go binary and symlink plugin
./scripts/install.sh

# 2. Configure Telegram RBAC, optional Groq/OpenAI Whisper key, and PROJECTS_ROOT
cp .env.example .env
# Edit .env with TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_USER_IDS

# 3. Verify Go race tests & hook smoke test
go test -count=1 -v -race ./...
./bin/agy-mc --status-json

# 4. Start the Telegram Director & Voice Orchestrator daemon
./bin/agy-mc --director --env .env
```

---

## 📋 Telegram Director Commands &amp; MCP Tools

| Surface | Name | Purpose |
| :--- | :--- | :--- |
| **Telegram** | *Voice Message* | Transcribe voice memo and launch in current repo, existing repo, or new project |
| **Telegram** | `/walkmode on\|off` | Route mutating `PreToolUse` hooks &amp; `Stop` summaries to Telegram buttons |
| **Telegram** | `/voiceauto on\|off` | Auto-dispatch voice transcripts immediately vs showing confirmation buttons |
| **Telegram** | `/newproject name :: task` | Create directory + `git init` under `PROJECTS_ROOT` and launch `agy` worker |
| **Telegram** | `/spawn project :: task` | Start a parallel `agy` worker in an existing project directory |
| **Telegram** | `/jobs`, `/kill <id>`, `/sessions` | Inspect running workers, cancel a stuck job, or query live IDE `ConversationService` |
| **MCP Tool** | `ask_telegram_choice` | Ask the operator a multiple-choice question with Telegram buttons during long runs |
| **MCP Tool** | `spawn_worker_job` | Delegate parallel tasks to separate `agy` processes from inside an IDE session |

---

## 🔗 Ecosystem Suite

- [**`tg-ops-commander`**](https://github.com/jolds8888-blip/tg-ops-commander) - Pure Go 1.21 server telemetry &amp; Docker RBAC Telegram ops bot
- [**`n8n-go-webhook-relay`**](https://github.com/jolds8888-blip/n8n-go-webhook-relay) - Pure Go HMAC ingress shield, TTL dedupe, backoff retries &amp; replayable DLQ for `n8n`
- [**`n8n-ai-ops-pack`**](https://github.com/jolds8888-blip/n8n-ai-ops-pack) - Secret-free n8n AI ops workflows paired with graph validator &amp; HMAC CLI
- [**`ast-context-slicer`**](https://github.com/jolds8888-blip/ast-context-slicer) - Zero-dependency Python AST MCP server cutting LLM token usage by 89.3%
- [**`agy-sentinel-plugin`**](https://github.com/jolds8888-blip/agy-sentinel-plugin) - Antigravity lifecycle hooks, log compression, Two-Strike Pivot &amp; `agy_doctor` diagnostics
- [**`quant-crypto-bot-architecture`**](https://github.com/jolds8888-blip/quant-crypto-bot-architecture) - Polyglot Rust L2 orderbook + Go execution gateway + Python/PyTorch quant architecture
- [**`hybrid-vfx-skills-v2`**](https://github.com/jolds8888-blip/hybrid-vfx-skills-v2) - Git Release Reel generator, Canvas ARAP Pin Picker &amp; beat-synced CPU VFX

---

## 🤝 Custom Engineering

Need a bespoke **multi-agent orchestrator, voice-controlled DevOps/IDE bot, custom Antigravity plugin, or Go + n8n automation architecture**?

<p>
  <a href="https://t.me/dmitry_vac"><img src="https://img.shields.io/badge/Telegram-10b981?style=for-the-badge&logo=telegram&logoColor=white" alt="Telegram"></a>
</p>

Built by **John** ([`@jolds8888-blip`](https://github.com/jolds8888-blip)) - MIT License
