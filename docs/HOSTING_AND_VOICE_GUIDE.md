# Hosting, Voice STT & Walk-Away Mode Blueprint (`agy-mission-control-v2`)

Built by **John** ([`@jolds8888-blip`](https://github.com/jolds8888-blip))

---

## 1. Choosing Where to Host `--director`

A common question is whether to deploy a Telegram bot orchestrator to a free PaaS like Render/Railway, a dedicated VPS, or your own Linux workstation.

| Option | Works for `agy-mission-control-v2`? | Why / Trade-offs |
| :--- | :--- | :--- |
| **Workstation / Laptop (`systemd --user`)** | **Yes (Best Local Zero-Cost)** | Uses outbound Telegram `getUpdates` long-polling, so **no public IP or open firewall ports are required**. Full access to local repos, Antigravity IDE `hooks.json`, and `agy` auth. Cost: $0/mo (computer must stay awake). |
| **Always-On Ubuntu VPS + `agy` CLI** | **Yes (Best 24/7 Cloud Control)** | Ideal when away from home with laptop powered off. Install Go + `agy` CLI, run `agy login` once, keep your repos in `/srv/projects`, and run `--director` alongside `n8n` / `n8n-go-webhook-relay` under `systemd`. |
| **Free Web Tiers (Render Free, etc.)** | **Not as Main Director** | Free web dynos spin down after ~15 min of no inbound HTTP traffic (breaking background long-polling), wipe local disk state on redeploy, and lack your local git repos and Antigravity runtime. |

### Recommended `systemd --user` Unit (Linux Workstation / VPS)

Create `~/.config/systemd/user/agy-director.service`:

```ini
[Unit]
Description=AGY Mission Control v2 Telegram Director
After=network-online.target

[Service]
Type=simple
WorkingDirectory=/home/user/Projects/agy-mission-control-v2
ExecStart=/home/user/Projects/agy-mission-control-v2/bin/agy-mc --director --env /home/user/.agy-mission-control-v2.env
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
```

Enable it to run persistently:

```bash
systemctl --user daemon-reload
systemctl --user enable --now agy-director.service
journalctl --user -u agy-director.service -f
```

---

## 2. Setting Up Voice-to-Task (Speech-to-Text)

Telegram sends voice memos as `.oga`/`.ogg` Opus audio files. `agy-mission-control-v2` downloads the audio in memory via Bot API and converts it using one of three pluggable providers:

1. **Groq Whisper (Fastest Cloud Option):**
   - Set `STT_PROVIDER=groq` and `GROQ_API_KEY=...` in `.env`.
   - Uses `whisper-large-v3-turbo` with sub-second transcription latency even on low-power laptops.
2. **OpenAI Whisper:**
   - Set `STT_PROVIDER=openai` and `OPENAI_API_KEY=...` in `.env`.
   - Uses `whisper-1`.
3. **100% Offline Local CLI (Zero Cloud Audio):**
   - Set `STT_PROVIDER=local` and point `STT_LOCAL_CMD` to your local binary:
     ```env
     STT_PROVIDER=local
     STT_LOCAL_CMD=/usr/local/bin/whisper-cli -m /opt/models/ggml-base.bin -f {file} -nt
     ```
   - Notice `{file}` is substituted directly into an argument slice (`exec.CommandContext`) with no shell parsing (`sh -c` is never invoked).

### Voice Tips
- Keep `STT_LANGUAGE=ru` (or `en`, or leave empty for automatic language detection).
- Prefix a voice memo with **"New project <slug>: <instructions>"** (or **"Новый проект <имя>: <инструкции>"**) so the Director automatically extracts a clean directory slug and starts a fresh git repo when you tap **New Project**.

---

## 3. Security Boundaries for Walk-Away Mode (`/walkmode on`)

- **Strict Numeric RBAC:** Always set `TELEGRAM_ALLOWED_USER_IDS` to your numeric Telegram ID (check `@userinfobot`). Every other user ID is silently dropped and counted.
- **Zero Path Traversal:** `/newproject` and `/spawn` validate project names against `^[a-zA-Z0-9][a-zA-Z0-9_-]{1,63}$` and resolve strictly under `PROJECTS_ROOT`.
- **IDE Fail-Closed Boundaries:** `PreToolUse` hooks can auto-approve workspace commands when you tap **Allow** in Telegram, while Antigravity IDE still enforces host-level fail-closed security for operations outside your workspace sandbox.
