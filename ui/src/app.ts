import {
  App,
  applyDocumentTheme,
  applyHostStyleVariables,
} from "@modelcontextprotocol/ext-apps";

interface TaskItem {
  id: string;
  title: string;
  status: "pending" | "running" | "done" | "failed";
  detail?: string;
  updatedAt: string;
}

interface WorkerJob {
  id: string;
  title: string;
  projectDir: string;
  prompt: string;
  status: string;
  lastLine?: string;
  summary?: string;
}

interface ApprovalRequest {
  id: string;
  kind: string;
  toolName?: string;
  commandSummary: string;
  status: string;
}

interface MissionState {
  projectName: string;
  walkMode: boolean;
  voiceAutoRun: boolean;
  sttProvider: string;
  telegramEnabled: boolean;
  tasks: TaskItem[];
  workers: WorkerJob[];
  pendingApprovals: ApprovalRequest[];
  sentinelSnapshot: { found: boolean; rawText?: string };
  lastAlert?: string;
  updatedAt: string;
}

let currentState: MissionState = {
  projectName: "Antigravity Workspace",
  walkMode: false,
  voiceAutoRun: false,
  sttProvider: "none",
  telegramEnabled: false,
  tasks: [],
  workers: [],
  pendingApprovals: [],
  sentinelSnapshot: { found: false },
  updatedAt: "",
};

const app = new App({ name: "AGY Mission Control v2", version: "2.0.0" }, {});

function esc(str: string): string {
  return String(str || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function setBannerNotice(msg: string, isError = false): void {
  const el = document.getElementById("notice");
  if (!el) return;
  el.textContent = msg;
  el.className = isError ? "notice err" : "notice ok";
  el.style.display = msg ? "block" : "none";
}

function renderState(next?: unknown): void {
  if (next && typeof next === "object" && "tasks" in (next as Record<string, unknown>)) {
    currentState = next as MissionState;
  }

  const projectEl = document.getElementById("project-name");
  if (projectEl) projectEl.textContent = currentState.projectName || "Antigravity Workspace";

  const tgBadge = document.getElementById("tg-badge");
  if (tgBadge) {
    tgBadge.textContent = currentState.telegramEnabled ? "TELEGRAM LIVE" : "TELEGRAM OFFLINE";
    tgBadge.className = currentState.telegramEnabled ? "pill pill-on" : "pill pill-off";
  }

  const walkBadge = document.getElementById("walk-badge");
  if (walkBadge) {
    walkBadge.textContent = currentState.walkMode ? "WALK-AWAY: ON" : "WALK-AWAY: OFF";
    walkBadge.className = currentState.walkMode ? "pill pill-warn" : "pill pill-off";
  }

  const tasks = currentState.tasks || [];
  const workers = currentState.workers || [];
  const approvals = currentState.pendingApprovals || [];

  const activeWorkers = workers.filter((w) => w.status === "running" || w.status === "queued").length;
  const doneAll = tasks.filter((t) => t.status === "done").length + workers.filter((w) => w.status === "done").length;

  const setTxt = (id: string, val: string | number) => {
    const node = document.getElementById(id);
    if (node) node.textContent = String(val);
  };
  setTxt("cnt-workers", activeWorkers);
  setTxt("cnt-approvals", approvals.length);
  setTxt("cnt-done", doneAll);
  setTxt("stt-pill", "STT: " + (currentState.sttProvider || "none").toUpperCase());

  const appEl = document.getElementById("approvals-list");
  if (appEl) {
    if (approvals.length === 0) {
      appEl.innerHTML = `<div class="empty">No hooks currently paused for Telegram approval.</div>`;
    } else {
      appEl.innerHTML = approvals
        .map(
          (a) => `
          <div class="task-row">
            <span class="status-btn st-pending">${esc(a.kind.toUpperCase())}</span>
            <div class="task-body">
              <div class="task-title">${esc(a.toolName || a.id)}</div>
              <div class="task-detail">${esc(a.commandSummary)}</div>
            </div>
          </div>`
        )
        .join("");
    }
  }

  const workersEl = document.getElementById("workers-list");
  if (workersEl) {
    if (workers.length === 0) {
      workersEl.innerHTML = `<div class="empty">No parallel Director workers launched yet. Send a voice note or /spawn in Telegram.</div>`;
    } else {
      workersEl.innerHTML = workers
        .slice(0, 8)
        .map(
          (w) => `
          <div class="task-row">
            <span class="status-btn st-${esc(w.status === "killed" ? "failed" : w.status)}">${esc(w.status.toUpperCase())}</span>
            <div class="task-body">
              <div class="task-title">${esc(w.title)} <span class="muted">(${esc(w.id)})</span></div>
              <div class="task-detail">${esc(w.lastLine || w.summary || w.prompt)}</div>
            </div>
          </div>`
        )
        .join("");
    }
  }

  const listEl = document.getElementById("task-list");
  if (listEl) {
    if (tasks.length === 0) {
      listEl.innerHTML = `<div class="empty">No tracked IDE tasks yet.</div>`;
    } else {
      listEl.innerHTML = tasks
        .slice(0, 12)
        .map(
          (t) => `
          <div class="task-row" data-id="${esc(t.id)}">
            <button class="status-btn st-${esc(t.status)}" data-toggle="${esc(t.id)}">${esc(t.status.toUpperCase())}</button>
            <div class="task-body">
              <div class="task-title">${esc(t.title)}</div>
              ${t.detail ? `<div class="task-detail">${esc(t.detail)}</div>` : ""}
            </div>
          </div>`
        )
        .join("");

      listEl.querySelectorAll<HTMLButtonElement>("button[data-toggle]").forEach((btn) => {
        btn.addEventListener("click", async () => {
          const id = btn.dataset.toggle;
          if (!id) return;
          try {
            const res = await app.callServerTool({ name: "app_toggle_task", arguments: { id } });
            if (res.structuredContent) renderState(res.structuredContent);
          } catch (err) {
            setBannerNotice(String(err), true);
          }
        });
      });
    }
  }

  const snapEl = document.getElementById("sentinel-box");
  if (snapEl) {
    snapEl.textContent = currentState.sentinelSnapshot?.found
      ? currentState.sentinelSnapshot.rawText || ""
      : "No .agy_sentinel/SESSION_SNAPSHOT.md in current workspace.";
  }
}

async function callAppAction(toolName: string, noticeOk: string): Promise<void> {
  try {
    const res = await app.callServerTool({ name: toolName, arguments: {} });
    if (res.isError) {
      const txt = res.content?.map((c) => ("text" in c ? c.text : "")).join(" ") || "Action failed";
      setBannerNotice(txt, true);
      return;
    }
    if (res.structuredContent) renderState(res.structuredContent);
    if (noticeOk) setBannerNotice(noticeOk, false);
  } catch (err) {
    setBannerNotice(String(err), true);
  }
}

app.ontoolinput = () => setBannerNotice("Syncing Mission Control v2...", false);
app.ontoolresult = (result) => {
  setBannerNotice("", false);
  if (result?.structuredContent) renderState(result.structuredContent);
};
app.onhostcontextchanged = (ctx) => {
  if (ctx.theme) applyDocumentTheme(ctx.theme);
  if (ctx.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
};

async function boot(): Promise<void> {
  document.getElementById("btn-refresh")?.addEventListener("click", () => {
    void callAppAction("app_get_state", "Refreshed.");
  });
  document.getElementById("btn-walk")?.addEventListener("click", () => {
    void callAppAction("app_toggle_walkmode", "Toggled Walk-Away Mode.");
  });
  document.getElementById("btn-tg")?.addEventListener("click", () => {
    void callAppAction("app_test_telegram", "Telegram ping sent.");
  });
  document.getElementById("btn-clear")?.addEventListener("click", () => {
    void callAppAction("app_clear_done", "Cleared done tasks.");
  });

  await app.connect();
  const ctx = app.getHostContext();
  if (ctx?.theme) applyDocumentTheme(ctx.theme);
  if (ctx?.styles?.variables) applyHostStyleVariables(ctx.styles.variables);

  if (!currentState.updatedAt) {
    await callAppAction("app_get_state", "");
  } else {
    renderState();
  }
}

void boot();
