import { build } from "esbuild";
import fs from "node:fs";
import path from "node:path";

const result = await build({
  entryPoints: ["src/app.ts"],
  bundle: true,
  minify: true,
  format: "esm",
  write: false,
});

const jsBundle = result.outputFiles[0].text;
const html = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>AGY Mission Control v2</title>
<style>
  :root {
    --mc-bg: var(--color-background-primary, #070c14);
    --mc-card: var(--color-background-secondary, #0d1624);
    --mc-text: var(--color-text-primary, #e6edf3);
    --mc-muted: var(--color-text-secondary, #8b949e);
    --mc-border: var(--color-border-primary, rgba(34, 211, 238, 0.24));
  }
  * { box-sizing: border-box; margin: 0; padding: 0; }
  body {
    background: var(--mc-bg); color: var(--mc-text);
    font-family: var(--font-sans, -apple-system, BlinkMacSystemFont, "Segoe UI", Inter, sans-serif);
    padding: 14px; line-height: 1.4;
  }
  .topbar { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; margin-bottom: 12px; }
  .brand { font-size: 15px; font-weight: 800; color: #22d3ee; }
  .proj { font-size: 11.5px; color: var(--mc-muted); }
  .pills { display: flex; gap: 6px; flex-wrap: wrap; }
  .pill { font-size: 10px; font-weight: 700; padding: 4px 8px; border-radius: 999px; font-family: monospace; }
  .pill-on { background: rgba(16,185,129,0.16); color: #34d399; border: 1px solid rgba(16,185,129,0.4); }
  .pill-warn { background: rgba(245,158,11,0.16); color: #fbbf24; border: 1px solid rgba(245,158,11,0.4); }
  .pill-off { background: rgba(148,163,184,0.14); color: var(--mc-muted); border: 1px solid rgba(148,163,184,0.3); }
  .kpis { display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; margin-bottom: 10px; }
  .kpi { background: var(--mc-card); border: 1px solid var(--mc-border); border-radius: 10px; padding: 9px 11px; }
  .kpi-val { font-size: 19px; font-weight: 800; font-family: monospace; color: #22d3ee; }
  .kpi-lbl { font-size: 10px; color: var(--mc-muted); text-transform: uppercase; }
  .actions { display: flex; gap: 6px; flex-wrap: wrap; margin-bottom: 10px; }
  button.act {
    background: rgba(6,182,212,0.14); color: #22d3ee; border: 1px solid rgba(34,211,238,0.35);
    border-radius: 8px; padding: 6px 10px; font-size: 11px; font-weight: 600; cursor: pointer;
  }
  button.act:hover { background: rgba(6,182,212,0.24); }
  .notice { display: none; font-size: 11px; padding: 7px 10px; border-radius: 8px; margin-bottom: 10px; }
  .notice.ok { background: rgba(16,185,129,0.14); color: #34d399; border: 1px solid rgba(16,185,129,0.35); }
  .notice.err { background: rgba(239,68,68,0.14); color: #f87171; border: 1px solid rgba(239,68,68,0.35); }
  .section-title { font-size: 10.5px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.06em; color: var(--mc-muted); margin: 10px 0 6px; }
  .card { background: var(--mc-card); border: 1px solid var(--mc-border); border-radius: 10px; padding: 9px; }
  .task-row { display: flex; align-items: flex-start; gap: 9px; padding: 6px 4px; border-bottom: 1px solid rgba(255,255,255,0.06); }
  .task-row:last-child { border-bottom: none; }
  .status-btn { font-size: 9.5px; font-weight: 800; padding: 3px 7px; border-radius: 6px; border: none; cursor: pointer; font-family: monospace; min-width: 66px; text-align: center; }
  .st-running, .st-queued { background: rgba(6,182,212,0.2); color: #22d3ee; }
  .st-pending { background: rgba(245,158,11,0.2); color: #fbbf24; }
  .st-done { background: rgba(16,185,129,0.2); color: #34d399; }
  .st-failed { background: rgba(239,68,68,0.22); color: #f87171; }
  .task-title { font-size: 12px; font-weight: 600; }
  .muted { color: var(--mc-muted); font-weight: 400; font-size: 10.5px; }
  .task-detail { font-size: 10.5px; color: var(--mc-muted); margin-top: 2px; word-break: break-word; }
  .empty { font-size: 11.5px; color: var(--mc-muted); padding: 6px 2px; }
  pre#sentinel-box { font-family: ui-monospace, monospace; font-size: 10.5px; color: var(--mc-muted); white-space: pre-wrap; word-break: break-word; }
</style>
</head>
<body>
  <div class="topbar">
    <div>
      <div class="brand">AGY MISSION CONTROL v2</div>
      <div class="proj" id="project-name">Loading workspace...</div>
    </div>
    <div class="pills">
      <div id="walk-badge" class="pill pill-off">WALK-AWAY: OFF</div>
      <div id="stt-pill" class="pill pill-off">STT: AUTO</div>
      <div id="tg-badge" class="pill pill-off">TELEGRAM</div>
    </div>
  </div>

  <div class="kpis">
    <div class="kpi"><div class="kpi-val" id="cnt-workers">0</div><div class="kpi-lbl">Active Workers</div></div>
    <div class="kpi"><div class="kpi-val" id="cnt-approvals">0</div><div class="kpi-lbl">Pending Approvals</div></div>
    <div class="kpi"><div class="kpi-val" id="cnt-done">0</div><div class="kpi-lbl">Done Total</div></div>
  </div>

  <div class="actions">
    <button class="act" id="btn-walk">Toggle Walk-Away</button>
    <button class="act" id="btn-tg">Test Telegram</button>
    <button class="act" id="btn-refresh">Refresh</button>
    <button class="act" id="btn-clear">Clear Done</button>
  </div>

  <div id="notice" class="notice"></div>

  <div class="section-title">Pending Hook Approvals</div>
  <div class="card" id="approvals-list"></div>

  <div class="section-title">Parallel Director Workers</div>
  <div class="card" id="workers-list"></div>

  <div class="section-title">IDE Task Stream</div>
  <div class="card" id="task-list"></div>

  <div class="section-title">Sentinel Snapshot</div>
  <div class="card"><pre id="sentinel-box">Loading...</pre></div>

  <script type="module">${jsBundle}</script>
</body>
</html>
`;

const outPath = path.resolve("../internal/ui/dashboard.html");
fs.mkdirSync(path.dirname(outPath), { recursive: true });
fs.writeFileSync(outPath, html, "utf8");
console.log("Built embedded dashboard ->", outPath);
