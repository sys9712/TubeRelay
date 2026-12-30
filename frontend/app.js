/**
 * 檔案用途：行雲流影 前端主控制腳本（UI 狀態管理、Wails v3 IPC 呼叫與事件監聽）。
 * 運作方式：
 *   - 透過原生 ES Module 匯入 `wails3 generate bindings -b -names` 產生的綁定檔呼叫 Go 後端 Service。
 *   - 透過 `/wails/runtime.js` 的 `Events.On(...)` 監聽 Go 後端推送的即時事件（payload 位於 `ev.data`）：
 *       * `task:updated`：單一任務進度/狀態更新，即時重繪任務佇列表
 *       * `log:line`：yt-dlp / FFmpeg / YouTube 上傳日誌串流，附加到底部日誌區
 *       * `accounts:updated`：YouTube 帳號新增/修改/刪除後同步刷新所有下拉選單與帳號表
 *       * `binaries:updated`：yt-dlp / FFmpeg 自動安裝完成後即時更新狀態列與環境徽章
 *   - 針對跨平台 WebView 相容性實作了自訂深色右鍵選單（走 Wails v3 原生剪貼簿）與
 *     自訂 HTML Modal 對話框（取代被停用的 window.prompt / window.confirm）。
 */

import { Events } from "/wails/runtime.js";
import * as AppAPI from "./bindings/github.com/sys9712/TubeRelay/app.js";
import {
  AccountsUpdated,
  BinariesUpdated,
  LogLine,
  TaskUpdated,
} from "./bindings/events/index.js";

const App = () => AppAPI;

// 任務狀態代碼對應的前端顯示中文名稱
const STATUS_LABELS = {
  queued: "等待中",
  downloading: "下載中",
  converting: "轉檔中",
  uploading: "上傳 YouTube 中",
  completed: "已完成",
  failed: "失敗",
  cancelled: "已取消",
};

// 全域前端狀態（由後端事件驅動更新）
const state = {
  tasks: new Map(),           // task_id -> MediaTask
  taskOrder: [],              // 維持任務加入順序
  accounts: [],               // 已連結的 YouTube 帳號列表
  selectedAccountId: "",      // 帳號管理頁目前反白選取的帳號 ID
  settings: null,             // 目前載入的 AppSettings
  userToggledAutoUpload: false, // 記錄使用者是否曾手動切換自動上傳開關，避免刷新帳號時覆蓋使用者選擇
};

const $ = (id) => document.getElementById(id);

// 顯示底部浮動提示訊息（Toast），預設 3 秒後自動隱藏
function showToast(msg, duration = 3000) {
  const el = $("toast");
  el.textContent = msg;
  el.classList.remove("hidden");
  clearTimeout(showToast._timer);
  showToast._timer = setTimeout(() => el.classList.add("hidden"), duration);
}

// 附加單行即時日誌至底部預覽框，並限制最多保留 350 行以避免 DOM 過長影響效能
function appendLog(line) {
  const box = $("log-output");
  const lines = box.textContent ? box.textContent.split("\n") : [];
  lines.push(line);
  if (lines.length > 350) lines.splice(0, lines.length - 350);
  box.textContent = lines.join("\n");
  box.scrollTop = box.scrollHeight;
}

// 跳脫 HTML 特殊字元，防止影片標題或錯誤訊息中含尖括號造成 XSS 或版面錯亂
function escapeHtml(s) {
  return String(s || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

// --- 分頁切換控制 ---
document.querySelectorAll(".tab-btn").forEach((btn) => {
  btn.addEventListener("click", () => {
    const target = btn.dataset.tab;
    document.querySelectorAll(".tab-btn").forEach((b) => b.classList.toggle("active", b === btn));
    document.querySelectorAll(".tab-panel").forEach((p) => p.classList.toggle("active", p.id === `tab-${target}`));
  });
});

// 以程式方式切換至指定分頁（例如提交本機任務後自動跳回下載佇列頁查看進度）
function switchTab(name) {
  const btn = document.querySelector(`.tab-btn[data-tab="${name}"]`);
  if (btn) btn.click();
}

// --- 自動上傳開關樣式與相關欄位同步 ---
function syncAutoUploadUI() {
  const checked = $("dl-auto-upload").checked;
  $("auto-upload-pill").classList.toggle("checked", checked);
  $("auto-upload-text").textContent = checked
    ? "✓ 自動上傳至 YouTube：已開啟"
    : "自動上傳至 YouTube：未開啟（點此啟用）";
  $("dl-account").disabled = !checked;
  $("dl-privacy").disabled = !checked;
  $("dl-translate-lang").disabled = !checked;
  $("dl-tags").disabled = !checked;
  $("dl-desc").disabled = !checked;
}

$("dl-auto-upload").addEventListener("change", () => {
  state.userToggledAutoUpload = true;
  syncAutoUploadUI();
});

// --- 即時網址計數器（呼叫 Go 後端 ExtractURLs 確保與實際入列解析邏輯一致）---
async function updateUrlCount() {
  const urls = await App().ExtractURLs($("url-input").value);
  $("url-count").textContent = `已偵測有效網址：${(urls || []).length} 個`;
}
$("url-input").addEventListener("input", updateUrlCount);

// --- YouTube 帳號列表與下拉選單渲染 ---
function renderAccounts(accounts) {
  state.accounts = accounts || [];
  const dlSel = $("dl-account");
  const localSel = $("local-account");
  const prevDl = dlSel.value;
  const prevLocal = localSel.value;

  [dlSel, localSel].forEach((sel) => (sel.innerHTML = ""));

  if (state.accounts.length === 0) {
    [dlSel, localSel].forEach((sel) => {
      const opt = document.createElement("option");
      opt.value = "";
      opt.textContent = "（尚未登入任何 YouTube 帳號）";
      sel.appendChild(opt);
    });
    $("dl-auto-upload").checked = false;
    syncAutoUploadUI();
  } else {
    let defaultId = state.accounts[0].account_id;
    state.accounts.forEach((acc) => {
      if (acc.is_default) defaultId = acc.account_id;
      const modeTag = acc.auth_mode === "browser" ? "[瀏覽器]" : "[API]";
      const base = acc.custom_label && acc.custom_label !== acc.channel_title
        ? `${acc.custom_label} (${acc.channel_title})`
        : (acc.channel_title || acc.account_id);
      const label = `${acc.is_default ? "★ " : ""}${modeTag} ${base}`;
      [dlSel, localSel].forEach((sel) => {
        const opt = document.createElement("option");
        opt.value = acc.account_id;
        opt.textContent = label;
        sel.appendChild(opt);
      });
    });
    dlSel.value = state.accounts.some((a) => a.account_id === prevDl) ? prevDl : defaultId;
    localSel.value = state.accounts.some((a) => a.account_id === prevLocal) ? prevLocal : defaultId;

    if (!state.userToggledAutoUpload && (!state.settings || state.settings.auto_upload_default)) {
      $("dl-auto-upload").checked = true;
      syncAutoUploadUI();
    }
  }

  // 更新「YouTube 帳號管理」分頁的表格內容
  const tbody = $("accounts-tbody");
  tbody.innerHTML = "";
  state.accounts.forEach((acc) => {
    const tr = document.createElement("tr");
    if (acc.account_id === state.selectedAccountId) tr.classList.add("selected");
    tr.addEventListener("click", () => {
      state.selectedAccountId = acc.account_id;
      renderAccounts(state.accounts);
    });
    const modeDisplay = acc.auth_mode === "browser"
      ? "瀏覽器 (免 API)"
      : `官方 API${acc.client_project_id ? ` (${escapeHtml(acc.client_project_id)})` : ""}`;
    tr.innerHTML = `
      <td title="${modeDisplay}">${modeDisplay}</td>
      <td>${escapeHtml(acc.custom_label || "—")}</td>
      <td>${escapeHtml(acc.channel_title)}</td>
      <td>${escapeHtml(acc.channel_id || "—")}</td>
      <td>${acc.is_default ? "★ 預設" : ""}</td>
      <td>${acc.ready ? '<span style="color:#4ade80">已就緒</span>' : '<span style="color:#f87171">需重登</span>'}</td>
    `;
    tbody.appendChild(tr);
  });

  refreshStatusBar();
}

// --- 任務佇列資料更新與表格渲染 ---
function upsertTask(task) {
  if (!state.tasks.has(task.task_id)) {
    state.taskOrder.push(task.task_id);
  }
  state.tasks.set(task.task_id, task);
  renderQueue();
}

function renderQueue() {
  const tbody = $("queue-tbody");
  tbody.innerHTML = "";

  let active = 0;
  let done = 0;

  state.taskOrder.forEach((id) => {
    const t = state.tasks.get(id);
    if (!t) return;
    if (["queued", "downloading", "converting", "uploading"].includes(t.status)) active++;
    if (t.status === "completed") done++;

    const pct = Math.max(0, Math.min(100, Math.round(t.progress || 0)));
    const fillClass = t.status === "completed" ? "done" : t.status === "failed" ? "err" : "";
    const speedEta = [t.speed_text, t.eta_text].filter(Boolean).join(" / ") || "—";
    const fmt = (t.output_format || "mp4").split("_")[0].toUpperCase();

    let subLine = "";
    if (t.status === "failed" && t.error_message) {
      subLine = `<div class="cell-sub err" title="${escapeHtml(t.error_message)}">錯誤：${escapeHtml(t.error_message)}</div>`;
    } else if (t.youtube_url) {
      subLine = `<div class="cell-sub ok">YouTube：${escapeHtml(t.youtube_url)}</div>`;
    }

    const tr = document.createElement("tr");
    tr.innerHTML = `
      <td>
        <div class="cell-title" title="${escapeHtml(t.title || t.url)}">${escapeHtml(t.title || t.url)}</div>
        ${subLine}
      </td>
      <td>${escapeHtml(fmt)}</td>
      <td>${escapeHtml(STATUS_LABELS[t.status] || t.status)}</td>
      <td>
        <div class="pbar">
          <div class="pbar-fill ${fillClass}" style="width:${pct}%"></div>
          <div class="pbar-text">${pct}%</div>
        </div>
      </td>
      <td>${escapeHtml(speedEta)}</td>
      <td class="actions-cell"></td>
    `;

    const actions = tr.querySelector(".actions-cell");
    const rowDiv = document.createElement("div");
    rowDiv.className = "row gap-6";

    if (["queued", "downloading", "converting", "uploading"].includes(t.status)) {
      const btn = document.createElement("button");
      btn.className = "btn sm danger";
      btn.textContent = "取消";
      btn.onclick = () => App().CancelTask(t.task_id);
      rowDiv.appendChild(btn);
    } else {
      if (t.status === "failed" || t.status === "cancelled") {
        const retryBtn = document.createElement("button");
        retryBtn.className = "btn sm";
        retryBtn.textContent = "重試";
        retryBtn.onclick = () => App().RetryTask(t.task_id);
        rowDiv.appendChild(retryBtn);
      }
      if (t.output_path) {
        const openBtn = document.createElement("button");
        openBtn.className = "btn sm";
        openBtn.textContent = "資料夾";
        openBtn.onclick = () => App().OpenPath(t.output_path);
        rowDiv.appendChild(openBtn);
        if (!t.youtube_url && t.status === "completed") {
          const upBtn = document.createElement("button");
          upBtn.className = "btn sm primary";
          upBtn.textContent = "上傳 YouTube";
          upBtn.onclick = async () => {
            try {
              await App().UploadCompletedTask(
                t.task_id,
                $("dl-account").value,
                $("dl-privacy").value,
                $("dl-tags").value,
                $("dl-desc").value,
                $("dl-translate-lang").value
              );
            } catch (e) {
              showToast(String(e), 4500);
            }
          };
          rowDiv.appendChild(upBtn);
        }
      }
      if (t.youtube_url) {
        const ytBtn = document.createElement("button");
        ytBtn.className = "btn sm primary";
        ytBtn.textContent = "開 YouTube";
        ytBtn.onclick = () => App().OpenExternalURL(t.youtube_url);
        rowDiv.appendChild(ytBtn);
      }
    }

    actions.appendChild(rowDiv);
    tbody.appendChild(tr);
  });

  $("queue-summary").textContent = `目前佇列：${state.taskOrder.length} 項（進行中 ${active} / 已完成 ${done}）`;
}

// --- 設定與外部工具狀態檢查 ---
// refreshBinaryStatus 查詢後端 yt-dlp / FFmpeg / 瀏覽器偵測狀態，並同步鎖定或解鎖「加入佇列並開始」按鈕
async function refreshBinaryStatus() {
  const st = await App().GetBinaryStatus();
  const box = $("bin-status-box");
  const ytLabel = st.yt_dlp_found
    ? `就緒${st.yt_dlp_version ? " (" + st.yt_dlp_version + ")" : ""}`
    : "未安裝";
  box.innerHTML = `
    <span class="pill ${st.yt_dlp_found ? "ok" : "warn"}">yt-dlp：${escapeHtml(ytLabel)}</span>
    <span class="pill ${st.ffmpeg_found ? "ok" : "warn"}">FFmpeg：${st.ffmpeg_found ? "就緒" : "未安裝"}</span>
    <span class="pill ${st.browser_found ? "ok" : "warn"}">Chrome/Edge：${st.browser_found ? "就緒" : "未偵測"}</span>
  `;

  // 若尚未安裝 yt-dlp 或 FFmpeg，停用「加入佇列並開始」按鈕並顯示缺少項目
  const missing = [];
  if (!st.yt_dlp_found) missing.push("yt-dlp");
  if (!st.ffmpeg_found) missing.push("FFmpeg");

  const enqueueBtn = $("btn-enqueue");
  if (missing.length > 0) {
    enqueueBtn.disabled = true;
    enqueueBtn.textContent = `缺少 ${missing.join(" / ")}（不可使用）`;
    enqueueBtn.title = `請先等待自動安裝完成，或至「設定」安裝 ${missing.join(" 與 ")}`;
  } else {
    enqueueBtn.disabled = false;
    enqueueBtn.textContent = "加入佇列並開始";
    enqueueBtn.title = "";
  }

  // 本機轉檔 / 上傳同樣需要 FFmpeg
  const localBtn = $("btn-submit-local");
  if (!st.ffmpeg_found) {
    localBtn.disabled = true;
    localBtn.textContent = "缺少 FFmpeg（不可使用）";
    localBtn.title = "請先等待自動安裝完成，或至「設定」安裝 FFmpeg";
  } else {
    localBtn.disabled = false;
    localBtn.textContent = "加入任務佇列執行";
    localBtn.title = "";
  }

  return st;
}

async function checkYtDlpVersion(showToastOnResult = false) {
  const note = $("ytdlp-version-status");
  const btn = $("btn-check-ytdlp");
  note.className = "version-note";
  note.textContent = "正在檢查 yt-dlp 版本與官方最新版...";
  btn.disabled = true;
  try {
    const info = await App().CheckYtDlpVersion();
    note.textContent = info.status_text || "無法取得版本資訊";
    note.className = `version-note ${info.has_update ? "update" : "ok"}`;
    if (showToastOnResult) {
      showToast(info.status_text, 4000);
    }
  } catch (e) {
    note.textContent = `檢查失敗：${e}`;
  } finally {
    btn.disabled = false;
  }
}

async function refreshStatusBar() {
  const st = await refreshBinaryStatus();
  const ytVerText = st.yt_dlp_found ? (st.yt_dlp_version || "就緒") : "待下載";
  $("statusbar").textContent =
    `Go + Wails v3 純單機模式（免架設伺服器）  |  yt-dlp: ${ytVerText}  |  FFmpeg: ${st.ffmpeg_found ? "就緒" : "未偵測"}  |  已綁定 YouTube 帳號：${state.accounts.length} 個`;
}

async function loadSettings() {
  const s = await App().GetSettings();
  state.settings = s;
  $("dl-output-dir").value = s.output_dir;
  $("dl-tags").value = s.default_tags || "";
  $("dl-desc").value = s.default_description || "";
  $("dl-privacy").value = s.default_privacy || "private";
  $("dl-translate-lang").value = s.translate_target_lang || "";
  $("local-out-dir").value = s.output_dir;
  $("local-privacy").value = s.default_privacy || "private";
  $("local-translate-lang").value = s.translate_target_lang || "";
  $("acc-secrets-path").value = s.client_secrets_path || "";

  $("set-output-dir").value = s.output_dir;
  $("set-concurrency").value = s.max_concurrent_tasks || 2;
  $("set-concurrency-val").textContent = `${s.max_concurrent_tasks || 2} 個任務`;
  $("set-ytdlp").value = s.yt_dlp_path || "";
  $("set-ffmpeg").value = s.ffmpeg_path || "";
  $("set-cookies-browser").value = s.cookies_browser || "";
  $("set-cookies-file").value = s.cookies_file || "";
  $("set-browser-exe").value = s.browser_executable_path || "";
  $("set-privacy").value = s.default_privacy || "private";
  $("set-category").value = s.default_category_id || "22";
  $("set-tags").value = s.default_tags || "";
  $("set-desc").value = s.default_description || "";
  $("set-keep-local").checked = !!s.keep_local_after_upload;
  $("set-kids").checked = !!s.default_made_for_kids;
  $("set-headless").checked = !!s.browser_headless;
  $("set-translate-provider").value = s.translate_provider || "google";
  $("set-translate-lang").value = s.translate_target_lang || "";
  $("set-translate-scope").value = s.translate_scope || "title_desc";
  $("set-gemini-key").value = s.gemini_api_key || "";
  $("set-gemini-model").value = s.gemini_model || "gemini-2.5-flash";
  $("set-translate-keep-orig").checked = !!s.translate_keep_original;
}

// --- Custom Right-Click Context Menu (Cut / Copy / Paste / Select All / Clear) ---
let ctxTarget = null;

function hideContextMenu() {
  $("ctx-menu").classList.add("hidden");
  ctxTarget = null;
}

document.addEventListener("contextmenu", (e) => {
  const el = e.target.closest("input, textarea, pre");
  if (!el) {
    hideContextMenu();
    return;
  }
  e.preventDefault();
  ctxTarget = el;

  const isInput = el.tagName === "INPUT" || el.tagName === "TEXTAREA";
  const isEditable = isInput && !el.readOnly && !el.disabled;
  const hasSel = isInput
    ? (el.selectionStart !== el.selectionEnd)
    : !!window.getSelection()?.toString();

  const menu = $("ctx-menu");
  menu.querySelector('[data-action="cut"]').disabled = !(isEditable && hasSel);
  menu.querySelector('[data-action="copy"]').disabled = !hasSel && !isInput;
  menu.querySelector('[data-action="paste"]').disabled = !isEditable;
  menu.querySelector('[data-action="clear"]').disabled = !isEditable;

  menu.classList.remove("hidden");
  const mw = menu.offsetWidth || 160;
  const mh = menu.offsetHeight || 170;
  const x = Math.min(e.clientX, window.innerWidth - mw - 8);
  const y = Math.min(e.clientY, window.innerHeight - mh - 8);
  menu.style.left = `${Math.max(4, x)}px`;
  menu.style.top = `${Math.max(4, y)}px`;
});

document.addEventListener("click", (e) => {
  if (!e.target.closest("#ctx-menu")) hideContextMenu();
});
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") hideContextMenu();
});

$("ctx-menu").addEventListener("click", async (e) => {
  const item = e.target.closest(".ctx-item");
  if (!item || item.disabled || !ctxTarget) return;
  const action = item.dataset.action;
  const el = ctxTarget;
  const isInput = el.tagName === "INPUT" || el.tagName === "TEXTAREA";
  hideContextMenu();

  if (action === "selectAll") {
    el.focus();
    if (isInput) {
      el.select();
    } else {
      const range = document.createRange();
      range.selectNodeContents(el);
      const sel = window.getSelection();
      sel.removeAllRanges();
      sel.addRange(range);
    }
    return;
  }

  if (action === "clear" && isInput && !el.readOnly) {
    el.value = "";
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.focus();
    return;
  }

  if (action === "copy" || action === "cut") {
    let selected = "";
    if (isInput) {
      const s = el.selectionStart ?? 0;
      const en = el.selectionEnd ?? 0;
      selected = s !== en ? el.value.slice(s, en) : el.value;
      if (action === "cut" && !el.readOnly && s !== en) {
        el.value = el.value.slice(0, s) + el.value.slice(en);
        el.selectionStart = el.selectionEnd = s;
        el.dispatchEvent(new Event("input", { bubbles: true }));
      }
    } else {
      selected = window.getSelection()?.toString() || "";
    }
    if (selected) {
      await App().SetClipboardText(selected);
    }
    return;
  }

  if (action === "paste" && isInput && !el.readOnly) {
    const txt = await App().GetClipboardText();
    if (txt) {
      const s = el.selectionStart ?? el.value.length;
      const en = el.selectionEnd ?? el.value.length;
      el.value = el.value.slice(0, s) + txt + el.value.slice(en);
      el.selectionStart = el.selectionEnd = s + txt.length;
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.focus();
    }
  }
});

// --- Button Handlers ---
$("btn-pick-out").onclick = async () => {
  const dir = await App().SelectFolder("選擇輸出資料夾");
  if (dir) $("dl-output-dir").value = dir;
};

$("btn-paste").onclick = async () => {
  const txt = (await App().GetClipboardText()).trim();
  if (txt) {
    const cur = $("url-input").value.trim();
    $("url-input").value = cur ? `${cur}\n${txt}` : txt;
    updateUrlCount();
  } else {
    showToast("剪貼簿目前沒有文字內容");
  }
};

$("btn-import-txt").onclick = async () => {
  const content = await App().SelectTextFileContent();
  if (content && content.trim()) {
    const cur = $("url-input").value.trim();
    $("url-input").value = cur ? `${cur}\n${content.trim()}` : content.trim();
    updateUrlCount();
  }
};

$("btn-clear-urls").onclick = () => {
  $("url-input").value = "";
  updateUrlCount();
};

$("btn-enqueue").onclick = async () => {
  try {
    const count = await App().EnqueueBatch({
      raw_text: $("url-input").value,
      output_dir: $("dl-output-dir").value,
      output_format: $("dl-format").value,
      auto_upload: $("dl-auto-upload").checked,
      account_id: $("dl-account").value,
      privacy_status: $("dl-privacy").value,
      tags_raw: $("dl-tags").value,
      description: $("dl-desc").value,
      translate_target_lang: $("dl-translate-lang").value,
    });
    $("url-input").value = "";
    updateUrlCount();
    showToast(`已加入 ${count} 個任務至佇列`);
  } catch (e) {
    showToast(String(e), 4500);
  }
};

$("btn-clear-done").onclick = async () => {
  const remaining = await App().ClearFinishedTasks();
  state.tasks.clear();
  state.taskOrder = [];
  (remaining || []).forEach((t) => {
    state.tasks.set(t.task_id, t);
    state.taskOrder.push(t.task_id);
  });
  renderQueue();
};

$("btn-open-out").onclick = () => App().OpenPath($("dl-output-dir").value);
$("btn-clear-log").onclick = () => ($("log-output").textContent = "");

// Local tab
$("btn-pick-local-file").onclick = async () => {
  const f = await App().SelectMediaFile();
  if (f) {
    $("local-file").value = f;
    if (!$("local-title").value.trim()) {
      const base = f.split(/[\\/]/).pop() || "";
      $("local-title").value = base.replace(/\.[^.]+$/, "");
    }
  }
};
$("btn-pick-local-out").onclick = async () => {
  const d = await App().SelectFolder("選擇轉檔輸出資料夾");
  if (d) $("local-out-dir").value = d;
};
$("btn-submit-local").onclick = async () => {
  try {
    await App().EnqueueLocalTask({
      source_file: $("local-file").value,
      output_dir: $("local-out-dir").value,
      output_format: $("local-format").value,
      enable_upload: $("local-upload-check").checked,
      account_id: $("local-account").value,
      title: $("local-title").value,
      description: $("local-desc").value,
      tags_raw: $("local-tags").value,
      privacy_status: $("local-privacy").value,
      made_for_kids: $("local-kids").checked,
      translate_target_lang: $("local-translate-lang").value,
    });
    switchTab("download");
    showToast("已加入本機處理任務");
  } catch (e) {
    showToast(String(e), 4500);
  }
};

// Accounts tab
$("btn-pick-secrets").onclick = async () => {
  const p = await App().SelectJSONFile("選擇 Google OAuth client_secrets.json");
  if (p) {
    $("acc-secrets-path").value = p;
    state.settings.client_secrets_path = p;
    await App().SaveSettings(state.settings);
    showToast("已匯入 client_secrets.json");
  }
};
$("btn-clear-secrets").onclick = async () => {
  $("acc-secrets-path").value = "";
  state.settings.client_secrets_path = "";
  await App().SaveSettings(state.settings);
  showToast("已清除憑證檔路徑");
};

// --- Custom Modal Dialog (replaces browser prompt/confirm which WebKit2GTK disables) ---
function showModal({ title, message, showInput = false, defaultValue = "", danger = false }) {
  return new Promise((resolve) => {
    const backdrop = $("app-modal");
    const titleEl = $("modal-title");
    const msgEl = $("modal-message");
    const inputEl = $("modal-input");
    const okBtn = $("modal-ok");
    const cancelBtn = $("modal-cancel");

    titleEl.textContent = title;
    msgEl.textContent = message;
    okBtn.className = danger ? "btn danger" : "btn primary";

    if (showInput) {
      inputEl.classList.remove("hidden");
      inputEl.value = defaultValue || "";
    } else {
      inputEl.classList.add("hidden");
    }

    backdrop.classList.remove("hidden");
    if (showInput) {
      setTimeout(() => { inputEl.focus(); inputEl.select(); }, 30);
    } else {
      setTimeout(() => okBtn.focus(), 30);
    }

    const cleanup = (val) => {
      backdrop.classList.add("hidden");
      okBtn.onclick = null;
      cancelBtn.onclick = null;
      inputEl.onkeydown = null;
      resolve(val);
    };

    okBtn.onclick = () => cleanup(showInput ? inputEl.value : true);
    cancelBtn.onclick = () => cleanup(showInput ? null : false);
    inputEl.onkeydown = (e) => {
      if (e.key === "Enter") cleanup(inputEl.value);
      if (e.key === "Escape") cleanup(null);
    };
  });
}

async function runLogin(mode, existingId = "") {
  let label = "";
  let secretsPath = "";
  if (mode === "api" && !existingId) {
    secretsPath = $("acc-secrets-path").value.trim();
    if (!secretsPath) {
      const picked = await App().SelectJSONFile("選擇此帳號要使用的 Google OAuth client_secrets.json");
      if (!picked) return;
      secretsPath = picked;
      $("acc-secrets-path").value = picked;
      if (state.settings) {
        state.settings.client_secrets_path = picked;
        await App().SaveSettings(state.settings);
      }
    }
  }
  if (!existingId) {
    const entered = await showModal({
      title: mode === "api" ? "官方 API 授權登入" : "瀏覽器登入 YouTube 帳號",
      message: "請輸入方便辨識的備註標籤（選填，例如：主頻道、備份帳）：",
      showInput: true,
      defaultValue: "",
    });
    if (entered === null) return;
    label = entered.trim();
  }
  const btn = mode === "api" ? $("btn-login-api") : $("btn-login-browser");
  btn.disabled = true;
  showToast(mode === "api" ? "請在瀏覽器完成 Google OAuth 授權..." : "請在開啟的瀏覽器登入 YouTube Studio...", 5000);
  try {
    const acc = mode === "api"
      ? await App().LoginAPIAccount(label, existingId, secretsPath)
      : await App().LoginBrowserAccount(label, existingId);
    const suffix = mode === "api" ? "（已自動封存專屬憑證）" : "";
    showToast(`登入成功：${acc.channel_title}${suffix}`);
    renderAccounts(await App().ListAccounts());
  } catch (e) {
    showToast(String(e), 5500);
  } finally {
    btn.disabled = false;
  }
}

$("btn-login-api").onclick = () => runLogin("api");
$("btn-login-browser").onclick = () => runLogin("browser");
$("btn-relogin-acc").onclick = () => {
  const acc = state.accounts.find((a) => a.account_id === state.selectedAccountId);
  if (!acc) return showToast("請先點選列表中的一個帳號");
  runLogin(acc.auth_mode, acc.account_id);
};
$("btn-default-acc").onclick = async () => {
  if (!state.selectedAccountId) return showToast("請先點選列表中的一個帳號");
  await App().SetDefaultAccount(state.selectedAccountId);
  renderAccounts(await App().ListAccounts());
  showToast("已設為預設帳號");
};
$("btn-rename-acc").onclick = async () => {
  const acc = state.accounts.find((a) => a.account_id === state.selectedAccountId);
  if (!acc) return showToast("請先點選列表中的一個帳號");
  const next = await showModal({
    title: "修改備註標籤",
    message: `頻道：${acc.channel_title}`,
    showInput: true,
    defaultValue: acc.custom_label || "",
  });
  if (next !== null) {
    await App().RenameAccount(acc.account_id, next.trim());
    renderAccounts(await App().ListAccounts());
    showToast("已更新備註標籤");
  }
};
$("btn-remove-acc").onclick = async () => {
  const acc = state.accounts.find((a) => a.account_id === state.selectedAccountId);
  if (!acc) return showToast("請先點選列表中的一個帳號");
  const ok = await showModal({
    title: "移除 YouTube 帳號",
    message: `確定要移除「${acc.channel_title}」與其本機授權資料嗎？`,
    danger: true,
  });
  if (!ok) return;
  await App().RemoveAccount(acc.account_id);
  state.selectedAccountId = "";
  renderAccounts(await App().ListAccounts());
  showToast("已移除帳號");
};

// Settings tab
$("set-concurrency").addEventListener("input", (e) => {
  $("set-concurrency-val").textContent = `${e.target.value} 個任務`;
});
$("btn-set-out").onclick = async () => {
  const d = await App().SelectFolder("選擇預設輸出資料夾");
  if (d) $("set-output-dir").value = d;
};
$("btn-pick-ytdlp").onclick = async () => {
  const f = await App().SelectAnyFile("選擇 yt-dlp 執行檔");
  if (f) $("set-ytdlp").value = f;
};
$("btn-clear-ytdlp").onclick = () => ($("set-ytdlp").value = "");
$("btn-pick-ffmpeg").onclick = async () => {
  const f = await App().SelectAnyFile("選擇 ffmpeg 執行檔");
  if (f) $("set-ffmpeg").value = f;
};
$("btn-clear-ffmpeg").onclick = () => ($("set-ffmpeg").value = "");
$("btn-install-ffmpeg").onclick = async () => {
  const btn = $("btn-install-ffmpeg");
  btn.disabled = true;
  btn.textContent = "下載安裝中...";
  showToast("正在背景下載並安裝 FFmpeg，進度顯示於下方日誌...", 5000);
  try {
    const p = await App().InstallFFmpeg();
    showToast("FFmpeg 自動安裝完成！");
    appendLog(`FFmpeg 安裝完成：${p}`);
    await refreshStatusBar();
  } catch (e) {
    showToast(String(e), 5500);
  } finally {
    btn.disabled = false;
    btn.textContent = "自動下載安裝";
  }
};
$("btn-pick-cookies").onclick = async () => {
  const f = await App().SelectAnyFile("選擇 cookies.txt");
  if (f) $("set-cookies-file").value = f;
};
$("btn-clear-cookies").onclick = () => ($("set-cookies-file").value = "");
$("btn-pick-browser").onclick = async () => {
  const f = await App().SelectAnyFile("選擇 Chrome / Edge / Chromium 執行檔");
  if (f) $("set-browser-exe").value = f;
};
$("btn-clear-browser").onclick = () => ($("set-browser-exe").value = "");

$("btn-check-ytdlp").onclick = () => checkYtDlpVersion(true);

$("btn-update-ytdlp").onclick = async () => {
  const btn = $("btn-update-ytdlp");
  btn.disabled = true;
  btn.textContent = "下載中...";
  try {
    const p = await App().UpdateYtDlp();
    showToast("yt-dlp 已更新至最新版本！");
    appendLog(`yt-dlp 更新完成：${p}`);
    await refreshStatusBar();
    await checkYtDlpVersion(false);
  } catch (e) {
    showToast(String(e), 5000);
  } finally {
    btn.disabled = false;
    btn.textContent = "下載 / 更新";
  }
};

$("btn-test-translate").onclick = async () => {
  const btn = $("btn-test-translate");
  const provider = $("set-translate-provider").value;
  const targetLang = $("set-translate-lang").value || "zh-TW";
  const key = $("set-gemini-key").value.trim();
  const model = $("set-gemini-model").value.trim() || "gemini-2.5-flash";
  btn.disabled = true;
  btn.textContent = "測試中...";
  try {
    const sample = targetLang === "en" ? "這是一段測試自動翻譯的影片標題" : "Hello World! This is an automatic video title translation test.";
    const res = await App().TestTranslate(sample, targetLang, provider, key, model);
    showToast(`測試成功：${res}`, 5000);
    appendLog(`[翻譯測試成功] ${res}`);
  } catch (e) {
    showToast(`測試失敗：${e}`, 5500);
  } finally {
    btn.disabled = false;
    btn.textContent = "測試翻譯";
  }
};

$("btn-save-settings").onclick = async () => {
  const next = {
    ...state.settings,
    output_dir: $("set-output-dir").value.trim(),
    max_concurrent_tasks: parseInt($("set-concurrency").value, 10) || 2,
    yt_dlp_path: $("set-ytdlp").value.trim(),
    ffmpeg_path: $("set-ffmpeg").value.trim(),
    cookies_browser: $("set-cookies-browser").value,
    cookies_file: $("set-cookies-file").value.trim(),
    browser_executable_path: $("set-browser-exe").value.trim(),
    default_privacy: $("set-privacy").value,
    default_category_id: $("set-category").value,
    default_tags: $("set-tags").value.trim(),
    default_description: $("set-desc").value.trim(),
    keep_local_after_upload: $("set-keep-local").checked,
    default_made_for_kids: $("set-kids").checked,
    browser_headless: $("set-headless").checked,
    translate_provider: $("set-translate-provider").value,
    translate_target_lang: $("set-translate-lang").value,
    translate_scope: $("set-translate-scope").value,
    gemini_api_key: $("set-gemini-key").value.trim(),
    gemini_model: $("set-gemini-model").value.trim() || "gemini-2.5-flash",
    translate_keep_original: $("set-translate-keep-orig").checked,
  };
  await App().SaveSettings(next);
  state.settings = next;
  if (!$("dl-output-dir").value.trim()) $("dl-output-dir").value = next.output_dir;
  if (!$("local-out-dir").value.trim()) $("local-out-dir").value = next.output_dir;
  if (!$("dl-tags").value.trim() && next.default_tags) $("dl-tags").value = next.default_tags;
  if (!$("dl-desc").value.trim() && next.default_description) $("dl-desc").value = next.default_description;
  $("dl-translate-lang").value = next.translate_target_lang || "";
  $("local-translate-lang").value = next.translate_target_lang || "";
  await refreshStatusBar();
  await checkYtDlpVersion(false);
  showToast("設定已儲存");
};

// --- 應用程式初始化與後端即時事件訂閱（Bootstrap）---
window.addEventListener("DOMContentLoaded", async () => {
  await loadSettings();
  renderAccounts(await App().ListAccounts());
  const existingTasks = await App().ListTasks();
  (existingTasks || []).forEach(upsertTask);
  await refreshStatusBar();
  syncAutoUploadUI();
  checkYtDlpVersion(false);
  // 背景自動檢查 yt-dlp 與 FFmpeg，若本機缺少則自動下載安裝
  App().EnsureDependencies();

  // Wails v3 Events.On 回呼參數為 WailsEvent 物件，實際資料位於 ev.data
  Events.On(TaskUpdated, (ev) => upsertTask(ev.data));
  Events.On(LogLine, (ev) => appendLog(ev.data));
  Events.On(AccountsUpdated, (ev) => renderAccounts(ev.data));
  Events.On(BinariesUpdated, () => {
    refreshStatusBar();
    checkYtDlpVersion(false);
  });
});
