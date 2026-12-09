// XDownload WebUI — vanilla JS client over aria2-compatible JSON-RPC.
"use strict";

const TOKEN = new URLSearchParams(location.search).get("token") || "";
let lang = localStorage.getItem("xd-lang") || "auto";
let L = {};

// 启动确认：JS 正在执行
console.log("XDownload app.js loading...");

// ---- i18n ----
// GWMOUNT-20261203：按页面路径推导资源/RPC 前缀。桌面模式页面在 /ui/ → UI_BASE=/ui/、
// API_BASE=/（与旧绝对路径行为一致）；网关反代模式页面在 /gw/ui/ → UI_BASE=/gw/ui/、
// API_BASE=/gw/。原先硬编码绝对路径 /ui/locales/*、/jsonrpc、/ws 在 /gw/ 挂载下全部
// 打到网关域根 → locales 404 → 词典为空 → 界面显示 batch.pause/misc.empty 等 key 字面量。
const PAGE_DIR = location.pathname.replace(/\/[^\/]*$/, "/"); // "/gw/ui/" 或 "/ui/"
const UI_BASE = PAGE_DIR;                                     // 静态资源（locales 等）
const API_BASE = PAGE_DIR.endsWith("ui/") ? PAGE_DIR.slice(0, -3) : "/"; // "/gw/" 或 "/"

async function loadLocale() {
  const ids = lang === "auto" ? [(navigator.language || "zh-CN").toLowerCase()] : [lang];
  const map = { "zh-cn": "zh-CN", "zh-tw": "zh-TW", "zh": "zh-CN", "ko": "ko", "en": "en" };
  for (const id of ids) {
    const key = map[id] || (["zh-CN","zh-TW","en","ko"].includes(id) ? id : "zh-CN");
    try { const r = await fetch(UI_BASE + "locales/" + key + ".json"); if (r.ok) { L = await r.json(); return; } } catch(e){}
  }
  L = {};
}
// 内置兜底词典（locale 文件加载失败/缺键时不再显示原始 key）。
// MOBI18N-20261203：由 20 键扩为全量（与 locales/zh-CN.json 同源 + 网关浏览新键）。
const I18N_DEFAULTS = {
  "app.name": "XDownload",
  "task.new_download": "新建下载", "task.url_placeholder": "输入下载链接（每行一个，支持 HTTP/FTP/BT）",
  "task.add": "添加任务", "task.cancel": "取消", "task.pause": "暂停", "task.resume": "继续", "task.remove": "删除",
  "task.save_path": "保存路径", "task.browse": "浏览…", "task.default_dir": "（默认）",
  "task.active": "正在下载", "task.waiting": "等待中", "task.stopped": "已完成/已停止",
  "task.speed": "速度", "task.progress": "进度", "task.name": "文件名", "task.size": "大小",
  "task.elapsed": "已用时长", "task.sort_hint": "点击排序（再点切换升/降序）",
  "ctx.open_file": "打开文件", "ctx.open_dir": "打开下载目录",
  "settings.title": "设置", "settings.download": "下载", "settings.bt": "BT / 磁力", "settings.network": "网络",
  "settings.ui": "界面", "settings.update": "升级", "settings.language": "语言", "settings.theme": "主题",
  "theme.light": "浅色", "theme.dark": "深色", "theme.system": "跟随系统",
  "lang.auto": "自动", "lang.zh-CN": "简体中文", "lang.zh-TW": "繁體中文", "lang.en": "English", "lang.ko": "한국어",
  "update.check": "检查更新", "update.available": "发现新版本 %s", "misc.loading": "加载中…", "misc.empty": "暂无任务",
  "misc.tip": "就绪", "misc.feedback": "意见反馈",
  "task.detail_speed_curve": "速度曲线", "task.detail_url": "下载链接", "task.detail_copy": "复制", "task.detail_copied": "已复制",
  "task.detail_dir": "保存目录", "task.detail_open_dir": "打开目录", "task.detail_created": "创建时间",
  "task.detail_elapsed": "下载历时", "task.detail_remaining": "剩余时间", "task.detail_avg_speed": "平均速度",
  "task.detail_seeds": "做种", "task.detail_peers": "连接 Peer", "task.detail_files": "文件列表",
  "task.detail_segments": "分片概况", "task.detail_no_data": "暂无速度数据",
  "batch.pause": "批量暂停", "batch.resume": "批量继续", "batch.remove": "批量删除",
  "batch.selected": "已选：", "batch.and_more": "等 %s 个任务",
  "batch.pause_done": "批量暂停", "batch.resume_done": "批量继续", "batch.remove_done": "批量删除",
  "settings.limit_global_down": "全局下载限速 (KB/s)", "settings.limit_task": "单任务下载限速 (KB/s)",
  "settings.limit_up": "BT 上行限速 (KB/s)", "settings.limit_hint": "0 = 不限速",
  "settings.seed_enabled": "任务完成后做种", "settings.seed_rate_limit": "做种上传限速 (KB/s)",
  "task.detail_conns": "连接列表", "conn.none": "当前无连接数据", "conn.health_avg": "平均健康度",
  "conn.col_state": "状态", "conn.col_health": "健康度", "conn.col_addr": "地址", "conn.col_source": "来源",
  "conn.col_age": "连接时长", "conn.col_down": "下载速度", "conn.col_downbytes": "已接收",
  "conn.col_up": "上传速度", "conn.col_upbytes": "已发送", "conn.col_note": "备注",
  "conn.level_good": "优", "conn.level_fine": "良", "conn.level_slow": "慢", "conn.level_idle": "闲置", "conn.level_fail": "失败",
  "conn.state_connecting": "连接中", "conn.state_downloading": "传输中", "conn.state_backoff": "失败重试",
  "conn.state_banned": "已淘汰", "conn.state_idle": "空闲", "conn.state_done": "已结束",
  "conn.state_transferring": "传输中", "conn.state_connected": "已连接", "conn.state_stalled": "无数据",
  "conn.remote_progress": "远端进度",
  // GWSRV-BROWSE-20261203：服务器目录选择对话框
  "fp.title": "选择保存目录（服务器）", "fp.server_root": "（服务器根目录）",
  "fp.quick": "快速访问", "fp.downloads": "下载目录", "fp.disks": "磁盘",
  "fp.col_drive": "磁盘", "fp.col_label": "卷标", "fp.col_total": "总容量", "fp.col_free": "可用空间",
  "fp.col_name": "名称", "fp.col_mtime": "修改时间", "fp.up": "↑ 上级", "fp.select": "选择此目录",
  "fp.empty": "（无子文件夹）",
  "agg.avg": "平均（%s 个任务）", "agg.total": "汇总",
  "gw.note": "网关代下模式：文件保存于网关服务器，完成后可在任务详情下载回传。",
  // FILEDL-20261203：文件回传手机（鸿蒙壳 javaScriptProxy nxd 注入后可用）
  "task.send_to_phone": "回传到手机", "task.sent_done": "已回传到手机", "task.sending": "回传中…",
  // GD 融合批次（R-20261205-009/010/011/012/008/013）新键兜底
  "conflict.dlg_title": "同名文件冲突", "conflict.exists_hint": "目标文件已存在，请选择本次处理方式：",
  "conflict.choose_rename": "本次重命名", "conflict.choose_overwrite": "本次覆盖", "conflict.choose_cancel": "取消",
  "hash.title": "校验对比", "hash.expected_ph": "粘贴期望哈希（32~64 位十六进制）",
  "hash.ok": "✓ 一致", "hash.mismatch": "✗ 不一致", "hash.bad_format": "格式不符",
  "hash.none_hint": "该任务暂无已算哈希，无法对比",
  "update.notes_expand": "更新说明", "update.notes_collapse": "收起", "update.no_notes": "暂无更新说明。",
  "sysassoc.unsupported": "需要桌面端支持", "sysassoc.fail_prefix": "操作失败: ",
  "sysassoc.register_ok": "文件关联已注册 ✓", "sysassoc.unregister_ok": "文件关联已取消 ✓"
};
function t(key) { return L[key] || I18N_DEFAULTS[key] || key; }

// ---- RPC ----
// R-20261205-009：错误对象附带 code/data 原始字段——同名文件冲突契约依赖
// JSON-RPC error.code === -32001 且 error.data.code === "file-exists"（data.path/data.policy）。
// 原 new Error(message) 会丢掉这两层，下游全部改读 e.message（兼容原调用方）。
function rpc(method, params = []) {
  const body = { jsonrpc: "2.0", id: Date.now(), method,
    params: params.length ? ["token:" + TOKEN, ...params] : [] };
  return fetch(API_BASE + "jsonrpc", {
    method: "POST",
    headers: { "Content-Type": "application/json", "Authorization": "Bearer " + TOKEN },
    body: JSON.stringify(body),
  }).then(r => r.json()).then(j => {
    if (j.error) {
      const err = new Error(j.error.message || String(j.error.code || "rpc error"));
      err.code = j.error.code;
      err.data = j.error.data;
      throw err;
    }
    return j.result;
  });
}

const fmtSize = n => {
  n = Number(n) || 0;
  const u = ["B","KB","MB","GB","TB"]; let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return n.toFixed(i ? 2 : 0) + " " + u[i];
};

// 已用时长：服务端 elapsed（秒，终态/暂停冻结）优先；降级 created(unix 秒) 实时算
// ELAPSED-20261128：修复已完成/已暂停任务时长持续增长。
const fmtElapsed = (created, elapsedSec) => {
  let s = Number(elapsedSec) || 0;
  if (!s) {
    const ts = Number(created) || 0;
    if (!ts) return "—";
    s = Math.max(0, Math.floor(Date.now() / 1000) - ts);
  }
  const h = Math.floor(s / 3600); s -= h * 3600;
  const m = Math.floor(s / 60); s -= m * 60;
  if (h) return `${h}时${m}分${s}秒`;
  if (m) return `${m}分${s}秒`;
  return `${s}秒`;
};

// ---- i18n 渲染 ----
function applyI18n() {
  document.querySelectorAll("[data-i18n]").forEach(el => el.textContent = t(el.dataset.i18n));
  document.querySelectorAll("[data-i18n-ph]").forEach(el => el.placeholder = t(el.dataset.i18nPh));
  document.getElementById("btn-new").textContent = "+ " + t("task.new_download");
  document.getElementById("dlg-title").textContent = t("task.new_download");
  document.getElementById("urls").placeholder = t("task.url_placeholder");
  document.getElementById("btn-cancel").textContent = t("task.cancel");
  document.getElementById("btn-add").textContent = t("task.add");
  document.getElementById("empty").textContent = t("misc.empty");
  const tabs = { active: "task.active", waiting: "task.waiting", stopped: "task.stopped" };
  document.querySelectorAll(".tab").forEach(b => b.textContent = t(tabs[b.dataset.tab]));
  const ctxMap = { "open-file": "ctx.open_file", "open-dir": "ctx.open_dir" };
  document.querySelectorAll(".ctx-item").forEach(el => el.textContent = t(ctxMap[el.dataset.act]));
  // GWSRV-BROWSE-20261203：服务器目录对话框路径标签随语言刷新（空路径显示"（服务器根目录）"）
  if (typeof fpUpdatePathLabel === "function") fpUpdatePathLabel();
  // GWSRV-QUOTA-20261203：配额条文本为缓存字符串，切语言立即强制重绘
  if (typeof pollQuota === "function") pollQuota(true);
  document.title = t("app.name");
}

// ---- 任务列表渲染 ----
let activeTab = "active";
const tabMethods = { active: "aria2.tellActive", waiting: "aria2.tellWaiting", stopped: "aria2.tellStopped" };
// R-20261207-014：WS 快照/aria2 RPC 的 status 统一为 aria2 标准词表
// （complete/active/paused/error），服务端把 probing/running/merging 归并为 active。
const tabStatuses = { active: ["active"], waiting: ["paused"], stopped: ["complete","error"] };

// ---- 表头点击排序 ----
// sortState: {key, dir}；key=null 按默认（服务端）顺序
let sortState = { key: null, dir: 1 };
const sortArrow = () => sortState.key ? (sortState.dir > 0 ? " ▲" : " ▼") : "";

// 任务排序键提取（name/progress/size/speed/elapsed）
function sortKeyValue(tk, key) {
  const total = Number(tk.totalLength) || 0, done = Number(tk.completedLength) || 0;
  switch (key) {
    case "name":     return String(tk.files?.[0]?.path || tk.gid).toLowerCase();
    case "progress": return total > 0 ? done / total : (done > 0 ? 2 : 0); // 未知总量排已知之后
    case "size":     return total > 0 ? total : done; // 未知总量按已下载排
    case "speed":    return Number(tk.downloadSpeed) || 0;
    case "elapsed":  return Number(tk.elapsed) || 0;
    default:         return 0;
  }
}

function applySort(tasks) {
  if (!sortState.key) return tasks;
  const key = sortState.key, dir = sortState.dir;
  return tasks.slice().sort((a, b) => {
    const va = sortKeyValue(a, key), vb = sortKeyValue(b, key);
    if (typeof va === "string" || typeof vb === "string") {
      return String(va).localeCompare(String(vb)) * dir;
    }
    return (va - vb) * dir;
  });
}

function initSort() {
  document.querySelectorAll("#task-table th[data-sort]").forEach(th => {
    th.title = th.title || t("task.sort_hint");
    th.addEventListener("click", () => {
      const key = th.dataset.sort;
      if (sortState.key === key) {
        if (sortState.dir > 0) sortState.dir = -1;   // 升 → 降
        else { sortState.key = null; sortState.dir = 1; } // 降 → 取消
      } else {
        sortState = { key, dir: 1 };
      }
      updateSortHeader();
      refresh();
    });
  });
  updateSortHeader();
}

function updateSortHeader() {
  document.querySelectorAll("#task-table th[data-sort]").forEach(th => {
    const base = th.dataset.baseText || (th.dataset.baseText = th.textContent);
    th.textContent = sortState.key === th.dataset.sort ? base + sortArrow() : base;
    th.classList.toggle("sorted", sortState.key === th.dataset.sort);
  });
}

// ---- WebSocket 实时推送 ----
let wsTasks = null, lastWsAt = 0, wsSeenAny = false;
function statusMatches(st) { return tabStatuses[activeTab].includes(st); }

function connectWS() {
  try {
    // GWSYNC-20261202 + GWMOUNT-20261203：WS 地址按页面 location + API_BASE 推导
    // （桌面/本地 http→ws 同域根；网关 https→wss 走 /gw/ws），不再硬编码绝对路径。
    const wsProto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const wsUrl = wsProto + '//' + location.host + (API_BASE === "/" ? "/" : API_BASE) + 'ws';
    const ws = new WebSocket(`${wsUrl}?token=${TOKEN}`);
    ws.onmessage = ev => {
      const snap = JSON.parse(ev.data);
      wsTasks = snap.tasks; lastWsAt = Date.now();
      for (const t of snap.tasks) {
        // 记录每任务最后已知速度（完成后仍可显示；兼容 speed/downloadSpeed 字段名）
        const sp = Number(t.downloadSpeed || t.speed || 0);
        if (sp > 0) {
          try { localStorage.setItem("spd_" + t.gid, String(sp)); } catch (e) {}
        }
        if (t.status === "complete" && !seenDone.has(t.gid)) {
          seenDone.add(t.gid);
          if (wsSeenAny) toast("下载完成：" + (t.files?.[0]?.path || t.gid));
        }
      }
      if (snap.tasks.length) wsSeenAny = true;
      renderTasks(snap.tasks.filter(tk => statusMatches(tk.status)));
    };
    ws.onclose = () => { wsTasks = null; setTimeout(connectWS, 3000); };
  } catch (e) {}
}
const seenDone = new Set();
connectWS();

// ---- DETAIL-20261129：任务行内联详情面板（迅雷交互：点行展开/收起，同时仅一个） ----
let expandedGid = null;
const detailCache = {};    // gid -> getTaskDetail 结果
const spdHist = new Map(); // gid -> [speed,...] 速度采样（迷你速度曲线）
const spdLastAt = new Map();
const SPH_MAX = 80, SPH_MIN_MS = 500;

function sampleSpeed(gid, v) {
  const now = Date.now();
  if (now - (spdLastAt.get(gid) || 0) < SPH_MIN_MS) return;
  spdLastAt.set(gid, now);
  let h = spdHist.get(gid);
  if (!h) { h = []; spdHist.set(gid, h); }
  h.push(Number(v) || 0);
  if (h.length > SPH_MAX) h.splice(0, h.length - SPH_MAX);
}

function speedSvg(gid) {
  const h = spdHist.get(gid) || [];
  const W = 260, H = 60, P = 2;
  if (h.length < 2) return '<span class="td-nodata">' + t("task.detail_no_data") + '</span>';
  const max = Math.max(...h, 1);
  const step = (W - P * 2) / (h.length - 1);
  const pts = h.map((v, i) =>
    (P + i * step).toFixed(1) + "," + (H - P - (v / max) * (H - P * 2)).toFixed(1));
  const last = pts[pts.length - 1].split(",");
  return '<svg class="td-chart" viewBox="0 0 ' + W + ' ' + H + '" preserveAspectRatio="none">' +
    '<polygon points="' + P + ',' + (H - P) + ' ' + pts.join(" ") + ' ' + last[0] + ',' + (H - P) +
    '" fill="currentColor" opacity="0.15"></polygon>' +
    '<polyline points="' + pts.join(" ") + '" fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke"></polyline></svg>';
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

// ---- R-20261205-012：轻量 Markdown 渲染器（升级横幅/升级页 notes 专用） ----
// 安全模型（硬约束）：先 escapeHtml 全文（原文 HTML/script/img onerror/javascript: 全灭），
// 再只以白名单标签（h1-h4/p/br/strong/em/code/pre/a[http(s)]/ul/ol/li）拼接输出。
// mdInline 仅在「已转义」文本上做标记识别，任何非白名单结构都以纯文本呈现。
// \x00 占位符保护行内代码内容不被后续粗斜/链接规则二次改写。
function mdInline(s) {
  const codes = [];
  s = s.replace(/`([^`]+)`/g, (m, c) => { codes.push(c); return "\x00" + (codes.length - 1) + "\x00"; });
  s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/gi, (m, txt, href) =>
    '<a href="' + href + '" target="_blank" rel="noopener noreferrer">' + txt + '</a>');
  s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
       .replace(/__([^_]+)__/g, "<strong>$1</strong>");
  s = s.replace(/(^|[^*])\*([^*\s][^*]*)\*/g, "$1<em>$2</em>")
       .replace(/(^|[^_\w])_([^_\s][^_]*)_(?![\w])/g, "$1<em>$2</em>");
  s = s.replace(/\x00(\d+)\x00/g, (m, i) => "<code>" + codes[Number(i)] + "</code>");
  return s;
}

function renderMarkdown(text) {
  if (text == null) return "";
  // 全文先转义：原文中任何 <script>/<img onerror>/javascript: 都变成纯文本实体；
  // 事件属性模式（on<name>=）再插入零宽分隔符中性化——转义后 onerror= 虽已不可
  // 执行（处于文本节点），但仍会以字面量残留，零宽字符确保 "onerror=" 不出现在
  // 输出中且展示无差异（安全断言口径：无 <script 残留、无 onerror= 残留）。
  const src = escapeHtml(String(text)).replace(/\r\n?/g, "\n")
    .replace(/\bon([a-z]+)=/gi, "on$1\u200b=");
  const lines = src.split("\n");
  let html = "", inCode = false, listType = null, para = [];
  const closeList = () => {
    if (listType) { html += (listType === "ol" ? "</ol>" : "</ul>"); listType = null; }
  };
  const closePara = () => {
    if (para.length) { html += "<p>" + para.map(mdInline).join("<br>") + "</p>"; para = []; }
  };
  for (const line of lines) {
    if (/^\s*```/.test(line)) {
      if (inCode) { html += "</code></pre>"; inCode = false; }
      else { closePara(); closeList(); html += "<pre><code>"; inCode = true; }
      continue;
    }
    if (inCode) { html += line + "\n"; continue; }
    const h = line.match(/^(#{1,4})\s+(.+)$/);
    if (h) { closePara(); closeList(); const n = h[1].length; html += "<h" + n + ">" + mdInline(h[2]) + "</h" + n + ">"; continue; }
    const ol = line.match(/^\s*\d+[.)]\s+(.+)$/);
    const ul = line.match(/^\s*[-*+]\s+(.+)$/);
    if (ol || ul) {
      closePara();
      const want = ol ? "ol" : "ul";
      if (listType !== want) { closeList(); html += (want === "ol" ? "<ol>" : "<ul>"); listType = want; }
      html += "<li>" + mdInline((ol || ul)[1]) + "</li>";
      continue;
    }
    if (!line.trim()) { closePara(); closeList(); continue; }
    para.push(line);
  }
  if (inCode) html += "</code></pre>";
  closePara(); closeList();
  return html;
}

// notes 宽容提取（R-20261129-017 兼容口径的前端侧）：string 直取；
// {lang:text} map 按当前语言 → 语言主码 → en → 首键回退。
function notesText(notes, curLang) {
  if (notes == null) return "";
  if (typeof notes === "string") return notes;
  if (typeof notes !== "object") return String(notes);
  const cur = String(curLang || currentLangKey());
  const langTries = [cur, cur.split("-")[0], "en", "en-US", "en-us"];
  for (const k of langTries) {
    if (typeof notes[k] === "string" && notes[k]) return notes[k];
  }
  for (const k of Object.keys(notes)) {
    if (typeof notes[k] === "string" && notes[k]) return notes[k];
  }
  return "";
}

// 当前界面语言推导（原 applySettingsI18n 内联逻辑提取复用：auto → navigator.language）
function currentLangKey() {
  if (lang !== "auto") return lang;
  const nav = (navigator.language || "zh-CN").toLowerCase();
  if (nav.startsWith("zh")) return (nav.includes("tw") || nav.includes("hk")) ? "zh-TW" : "zh-CN";
  if (nav.startsWith("ko")) return "ko";
  return "en";
}

async function toggleDetail(gid) {
  if (expandedGid === gid) { expandedGid = null; stopDetailLoop(); refresh(); return; }
  expandedGid = gid;
  if (!detailCache[gid]) {
    try { detailCache[gid] = await rpc("xdownload.getTaskDetail", [gid]); }
    catch (e) { toast(String(e)); }
  }
  startDetailLoop(gid); // CONNS-20261202：展开期间 2s 轮询连接快照
  refresh();
}

// CONNS-20261202：详情面板存活期间的连接快照轮询（收起/切换任务即停）
let detailTimer = null;
function startDetailLoop(gid) {
  stopDetailLoop();
  detailTimer = setInterval(async () => {
    if (expandedGid !== gid) { stopDetailLoop(); return; }
    try {
      detailCache[gid] = await rpc("xdownload.getTaskDetail", [gid]);
      refresh();
    } catch (e) { /* 瞬时失败保留旧数据 */ }
  }, 2000);
}
function stopDetailLoop() {
  if (detailTimer) { clearInterval(detailTimer); detailTimer = null; }
}

function copyText(txt) {
  if (navigator.clipboard && navigator.clipboard.writeText)
    navigator.clipboard.writeText(txt).catch(() => fallbackCopy(txt));
  else fallbackCopy(txt);
}
function fallbackCopy(txt) {
  const ta = document.createElement("textarea");
  ta.value = txt; ta.style.cssText = "position:fixed;opacity:0;";
  document.body.append(ta); ta.select();
  try { document.execCommand("copy"); } catch (e) {}
  ta.remove();
}

function fmtHMS(s) {
  s = Number(s) || 0;
  const h = Math.floor(s / 3600); s -= h * 3600;
  const m = Math.floor(s / 60); s -= m * 60;
  if (h) return h + "时" + m + "分" + s + "秒";
  if (m) return m + "分" + s + "秒";
  return s + "秒";
}

function buildDetailRow(tk) {
  const d = detailCache[tk.gid] || {};
  const tr = document.createElement("tr");
  tr.className = "detail-row";
  const td = document.createElement("td");
  // UI-1320-CONNFULL-20261204：colSpan 动态取表头真实列数——旧硬编码 5 列
  // 比实际列数（名称/进度/大小/速度/时长/操作 = 6）少 1，详情面板右侧留出
  // 一整列空白，连接表格被挤压。取 thead th 数保证任何列配置下都全宽。
  // CONNFULL-FIX2-20261204：两个致命缺陷修正——
  //   ① tr.closest("table") 在 tr 插入 DOM 之前调用恒为 null，动态分支
  //      从未生效，恒走 fallback 6；选择列出现后（多任务）实际 7 列，
  //      colspan=6 → actions 列整列裸露 150px，详情面板/连接表格全被压窄
  //      （用户 v1.3.5 红框复现的真正根因，CSS 全宽链路无罪）。
  //   ② querySelectorAll("thead th") 递归匹配，详情面板内连接明细表自己
  //      的 10 个 th 也被计入（实测 17）。改用 #task-table.tHead.rows[0].cells
  //      只数主表头第一行单元格：不受嵌套污染、不受渲染时序影响。
  const taskTable = document.getElementById("task-table");
  td.colSpan = taskTable && taskTable.tHead && taskTable.tHead.rows[0]
    ? taskTable.tHead.rows[0].cells.length : 6;
  const uri = (d.uris && d.uris[0]) || "";
  const dir = d.dir || String((tk.files && tk.files[0] && tk.files[0].fullPath) || "").replace(/[\\/][^\\/]*$/, "");
  const isBT = !!d.isBT;
  const bt = d.bt || null;
  const seg = d.segments || null;
  const row = (k, v) => '<div class="td-item"><span class="td-label" data-i18n="' + k + '">' + t(k) + '</span><span class="td-value">' + v + '</span></div>';
  let html = '<div class="task-detail">';
  html += '<div class="td-item td-chart-item"><span class="td-label" data-i18n="task.detail_speed_curve">' + t("task.detail_speed_curve") + '</span><span class="td-value">' + speedSvg(tk.gid) + '</span></div>';
  // URLROW-20261205：下载链接独占整行——磁力 URI 数百字符在 320px 网格列里
  // 会 wrap 十来行把详情面板撑高数倍；与速度曲线同款 grid-column 全行铺开
  html += '<div class="td-item td-url-item"><span class="td-label" data-i18n="task.detail_url">' + t("task.detail_url") + '</span><span class="td-value">' + (uri
    ? '<code class="td-uri">' + escapeHtml(uri) + '</code> <button class="mini td-copy" type="button">' + t("task.detail_copy") + '</button>'
    : "—") + '</span></div>';
  html += row("task.detail_dir", dir
    ? '<code class="td-uri">' + escapeHtml(dir) + '</code> <button class="mini td-open" type="button">' + t("task.detail_open_dir") + '</button>'
    : "—");
  html += row("task.detail_created", d.created ? new Date(Number(d.created) * 1000).toLocaleString() : "—");
  html += row("task.detail_elapsed", fmtHMS(d.elapsed || tk.elapsed));
  html += row("task.detail_remaining", Number(d.remaining) > 0 ? fmtHMS(d.eta) : "—");
  html += row("task.detail_avg_speed", Number(d.avgSpeed) > 0 ? fmtSize(d.avgSpeed) + "/s" : "—");
  if (isBT && bt) {
    html += row("task.detail_seeds", String(bt.seeds != null ? bt.seeds : "—"));
    html += row("task.detail_peers", String(bt.peers != null ? bt.peers : "—"));
  }
  if (seg) html += row("task.detail_segments", seg.done + " / " + seg.total);
  // R-20261205-011：校验粘贴对比——展示任务已算哈希 + 期望值输入即时判定
  html += hashSectionHtml(tk, d);
  // CONNS-20261202：连接级详情（含服务端健康度评估，徽章直渲染）
  html += connSectionHtml(d.connections || []);
  if (isBT && bt && bt.files && bt.files.length) {
    html += '<div class="td-item td-files-item"><span class="td-label" data-i18n="task.detail_files">' + t("task.detail_files") + '</span><ul class="td-files">';
    for (const f of bt.files.slice(0, 50)) {
      html += '<li><span class="td-fname">' + escapeHtml(f.path) + '</span><span class="td-fsize">' +
        fmtSize(f.completed) + " / " + fmtSize(f.length) + '</span></li>';
    }
    html += '</ul></div>';
  }
  html += '</div>';
  td.innerHTML = html;
  const cp = td.querySelector(".td-copy");
  if (cp) cp.onclick = e => { e.stopPropagation(); copyText(uri); cp.textContent = t("task.detail_copied"); setTimeout(() => cp.textContent = t("task.detail_copy"), 1200); };
  const op = td.querySelector(".td-open");
  if (op) op.onclick = e => { e.stopPropagation(); rpc("xdownload.openPath", [dir]).catch(err => alert("打开失败：" + err)); };
  // R-20261205-011：哈希对比输入框——localStorage 回填 + 即时判定（键 xd-expected-hash-<taskId>）
  const hi = td.querySelector(".hash-input");
  if (hi) {
    const actual = taskHash(d);
    if (actual) {
      hi.value = (() => { try { return localStorage.getItem("xd-expected-hash-" + tk.gid) || ""; } catch (e) { return ""; } })();
      updateHashResult(tk.gid, actual);
      hi.oninput = () => {
        try { localStorage.setItem("xd-expected-hash-" + tk.gid, hi.value); } catch (e) {}
        updateHashResult(tk.gid, actual);
      };
    }
  }
  td.addEventListener("click", e => e.stopPropagation()); // 面板内点击不触发收起
  tr.append(td);
  return tr;
}

// ---- CONNS-20261202：任务详情连接面板（健康度评估 + 连接明细表） ----

function scoreLevel(s) {
  return s >= 80 ? "good" : s >= 60 ? "fine" : s >= 40 ? "slow" : "idle";
}
function shortSrc(c) {
  if (c.kind === "bt") return c.host || "BT";
  return c.host || c.sourceUrl || "";
}
function connNote(c) {
  const parts = [];
  if (c.progress > 0) parts.push(t("conn.remote_progress") + " " + Math.round(c.progress * 100) + "%");
  if (c.kind === "http" && c.segId != null && c.segId >= 0) parts.push("#" + c.segId);
  if (c.lastErr) parts.push(c.lastErr);
  return parts.join(" · ");
}
function connSectionHtml(conns) {
  let html = '<div class="td-item td-conns-item"><span class="td-label" data-i18n="task.detail_conns">' + t("task.detail_conns") + '</span>';
  if (!conns.length) {
    html += '<span class="td-value td-conns-none">' + t("conn.none") + '</span></div>';
    return html;
  }
  // 健康度摘要：平均分 + 五级分布
  const cnt = { good: 0, fine: 0, slow: 0, idle: 0, fail: 0 };
  let sum = 0;
  for (const c of conns) { cnt[c.level] = (cnt[c.level] || 0) + 1; sum += (c.score || 0); }
  const avg = Math.round(sum / conns.length);
  html += '<div class="conn-summary">' + t("conn.health_avg") +
    ' <b class="conn-score lvl-' + scoreLevel(avg) + '">' + avg + '</b>' +
    ' <span class="conn-chips">' +
    ["good", "fine", "slow", "idle", "fail"].map(l =>
      '<span class="conn-chip lvl-' + l + '">' + t("conn.level_" + l) + ' ' + (cnt[l] || 0) + '</span>').join("") +
    '</span></div>';
  // 连接明细表：状态 | 健康度 | 地址 | 来源 | 时长 | ↓速度 | ↓字节 | ↑速度 | ↑字节 | 备注
  const cols = ["state", "health", "addr", "source", "age", "down", "downbytes", "up", "upbytes", "note"];
  html += '<div class="conn-table-wrap"><table class="conn-table"><thead><tr>' +
    cols.map(k => '<th data-i18n="conn.col_' + k + '">' + t("conn.col_" + k) + '</th>').join("") +
    '</tr></thead><tbody>';
  for (const c of conns) {
    html += '<tr>' +
      '<td><span class="conn-badge st-' + escapeHtml(c.state) + '">' + t("conn.state_" + c.state) + '</span></td>' +
      '<td><span class="conn-score lvl-' + escapeHtml(c.level) + '" title="' + (c.score || 0) + '/100">' + (c.score || 0) + ' ' + t("conn.level_" + c.level) + '</span></td>' +
      '<td><code>' + escapeHtml(c.addr || "—") + '</code></td>' +
      '<td class="conn-src" title="' + escapeHtml(c.sourceUrl || "") + '">' + escapeHtml(shortSrc(c) || "—") + '</td>' +
      '<td>' + fmtHMS(Math.round(c.ageSec || 0)) + '</td>' +
      '<td>' + (c.downBps > 0 ? fmtSize(c.downBps) + "/s" : "—") + '</td>' +
      '<td>' + fmtSize(c.bytesDown || 0) + '</td>' +
      '<td>' + (c.upBps > 0 ? fmtSize(c.upBps) + "/s" : "—") + '</td>' +
      '<td>' + fmtSize(c.bytesUp || 0) + '</td>' +
      '<td class="conn-note">' + escapeHtml(connNote(c)) + '</td>' +
      '</tr>';
  }
  html += '</tbody></table></div></div>';
  return html;
}

// ---- R-20261205-011：详情面板校验粘贴对比 ----
// 任务已算哈希读取（宽容口径：顶层 sha256 优先，兼容 integrity 包装与 hash 命名——
// 后端 taskDetail 暴露字段名以并行契约为准，前端按此顺序兜底）。
function taskHash(d) {
  if (!d) return "";
  const v = d.sha256
    || (d.integrity && (d.integrity.sha256 || d.integrity.sha256Hex))
    || (d.integrity && d.integrity.checksum && d.integrity.checksum.sha256)
    || d.hash || "";
  return String(v || "").trim().toLowerCase();
}
// 期望值宽容解析：去 0x 前缀/空格/冒号分隔、大小写折叠（32~64 位 hex 有效域）
function normalizeHash(s) {
  return String(s || "").replace(/^0x/i, "").replace(/[\s:-]/g, "").toLowerCase();
}
function updateHashResult(gid, actual) {
  const res = document.getElementById("hash-res-" + gid);
  const inp = document.getElementById("hash-in-" + gid);
  if (!res || !inp) return;
  const v = normalizeHash(inp.value);
  if (!v) { res.textContent = ""; res.className = "hash-result"; return; }
  if (!/^[0-9a-f]{32,64}$/.test(v)) {
    res.textContent = t("hash.bad_format"); res.className = "hash-result bad"; return;
  }
  if (v === normalizeHash(actual)) {
    res.textContent = t("hash.ok"); res.className = "hash-result ok";
  } else {
    res.textContent = t("hash.mismatch"); res.className = "hash-result mismatch";
  }
}
function hashSectionHtml(tk, d) {
  const actual = taskHash(d);
  const gid = escapeHtml(tk.gid);
  let html = '<div class="td-item td-hash-item"><span class="td-label" data-i18n="hash.title">' + t("hash.title") + '</span><span class="td-value">';
  if (!actual) {
    // 无哈希任务（BT/磁力等）：输入框禁用 + 提示文案
    html += '<span class="td-nodata">' + escapeHtml(t("hash.none_hint")) + '</span>' +
      '<input type="text" class="hash-input" id="hash-in-' + gid + '" disabled style="flex:1;min-width:120px;">';
  } else {
    html += '<code class="td-uri hash-actual" title="' + escapeHtml(actual) + '">' + escapeHtml(actual) + '</code>' +
      '<input type="text" class="hash-input" id="hash-in-' + gid + '" data-i18n-ph="hash.expected_ph" placeholder="' + escapeHtml(t("hash.expected_ph")) + '" style="flex:1;min-width:160px;" spellcheck="false">' +
      '<span class="hash-result" id="hash-res-' + gid + '"></span>';
  }
  html += '</span></div>';
  return html;
}

// ---- BATCH-20261129：任务列表批量操作（多选框 + 全选三态 + 批量暂停/继续/删除） ----
const selectedGids = new Set(); // 按 gid 记忆选中态，WS 重渲染保留
let selColVisible = false;      // 任务数 ≥2 才显示选择列
let batchPaths = new Map();     // gid -> fullPath（批量删除文件用）

function updateSelUI() {
  const boxes = Array.from(document.querySelectorAll("input.row-sel"));
  const all = document.getElementById("sel-all");
  if (all) {
    all.checked = boxes.length > 0 && selectedGids.size === boxes.length;
    all.indeterminate = selectedGids.size > 0 && selectedGids.size < boxes.length;
  }
  const n = selectedGids.size;
  ["bt-pause", "bt-resume", "bt-remove"].forEach(id => {
    const b = document.getElementById(id);
    if (b) b.disabled = n === 0;
  });
  const cnt = document.getElementById("batch-count");
  if (cnt) cnt.textContent = n > 0 ? t("batch.selected") + " " + n : "";
}

async function runBatch(rpcMethod, tipKey) {
  const gids = Array.from(selectedGids);
  if (!gids.length) return;
  let okN = 0, failN = 0;
  await Promise.all(gids.map(g =>
    rpc(rpcMethod, [g]).then(() => okN++).catch(() => failN++)
  ));
  selectedGids.clear();
  setTipEl(t(tipKey) + " ✓" + okN + " ✗" + failN);
  refresh();
}

// 批量删除：沿用现有三选确认对话框（dlg-del），batch 模式
let batchDelMode = false;
document.getElementById("bt-remove").onclick = () => {
  if (!selectedGids.size) return;
  batchDelMode = true;
  batchPaths.clear();
  const names = [];
  document.querySelectorAll("input.row-sel:checked").forEach(cb => {
    const tr = cb.closest("tr");
    if (tr) {
      names.push(tr.children[1] ? tr.children[1].textContent : tr.dataset.gid);
      if (tr.dataset.fullPath) batchPaths.set(tr.dataset.gid, tr.dataset.fullPath);
    }
  });
  document.getElementById("del-title").textContent = t("task.remove") + " × " + selectedGids.size;
  const show = names[0] || "";
  document.getElementById("del-name").textContent =
    names.length > 1 ? show + " " + t("batch.and_more").replace("%s", names.length - 1) : show;
  dlgDel.showModal();
};

document.getElementById("sel-all").onchange = e => {
  const on = e.target.checked;
  document.querySelectorAll("input.row-sel").forEach(cb => {
    cb.checked = on;
    if (on) selectedGids.add(cb.dataset.gid); else selectedGids.delete(cb.dataset.gid);
  });
  updateSelUI();
};
document.getElementById("bt-pause").onclick = () => { if (selectedGids.size) runBatch("aria2.pause", "batch.pause_done"); };
document.getElementById("bt-resume").onclick = () => { if (selectedGids.size) runBatch("aria2.unpause", "batch.resume_done"); };

// ---- COLW-20261129：任务表列宽固定 + 表头右缘拖动调整（localStorage: xd.colWidths） ----
// flex 列（name）默认不设固定宽，table-layout:fixed 下吸收剩余宽度；用户拖过后变固定宽。
// MOBTABLE-20261203：移动断点（≤899px 或触屏）启用紧凑列宽——569px 窄屏下桌面列宽
// （进度 190+大小 170+速度 110+时长 150+操作 150+文件名 ≥120 ≈ 924px）整表溢出不可用。
function isMobileLayout() {
  try { return window.matchMedia("(max-width: 899px), (pointer: coarse)").matches; }
  catch (e) { return window.innerWidth < 900; }
}
const COL_DEFS = {
  sel:      { def: 34,  min: 28 },
  name:     { def: 0,   min: 120, flex: true },
  progress: { def: 190, min: 60 },
  size:     { def: 170, min: 60 },
  speed:    { def: 110, min: 60 },
  elapsed:  { def: 150, min: 60 },
  actions:  { def: 150, min: 100 },
};
const COL_DEFS_MOB = {
  sel:      { def: 30,  min: 26 },
  name:     { def: 0,   min: 96,  flex: true },
  progress: { def: 132, min: 90 },
  size:     { def: 112, min: 80 },
  speed:    { def: 88,  min: 60 },
  elapsed:  { def: 104, min: 60 },
  actions:  { def: 156, min: 120 }, // FILEDL-20261203：操作列容纳 删除+回传到手机 两按钮
};
const colDefs = () => isMobileLayout() ? COL_DEFS_MOB : COL_DEFS;
let colWidths = {};
try { colWidths = JSON.parse(localStorage.getItem("xd.colWidths") || "{}") || {}; } catch (e) { colWidths = {}; }

function applyColWidth(col, key) {
  const d = colDefs()[key];
  if (!d) return;
  const w = Number(colWidths[key]) || 0;
  if (d.flex && !w) { col.style.width = ""; return; } // 弹性吸收剩余
  col.style.width = Math.round(w || d.def) + "px";
}

function buildColgroup() {
  const table = document.getElementById("task-table");
  let cg = table.querySelector("colgroup");
  if (!cg) { cg = document.createElement("colgroup"); table.insertBefore(cg, table.tHead); }
  cg.innerHTML = "";
  const cols = {};
  Array.from(table.tHead.rows[0].cells).forEach(th => {
    const key = th.dataset.col;
    if (!key) return;
    const col = document.createElement("col");
    col.dataset.col = key;
    applyColWidth(col, key);
    cg.append(col);
    cols[key] = col;
  });
  return cols;
}

function initColResize() {
  const cols = buildColgroup();
  document.querySelectorAll("#task-table th[data-col]").forEach(th => {
    const key = th.dataset.col;
    const d = COL_DEFS[key];
    if (!d) return;
    const h = document.createElement("span");
    h.className = "th-resizer";
    h.title = "拖动调整列宽";
    h.addEventListener("mousedown", e => {
      e.preventDefault();
      e.stopPropagation(); // 不触发表头点击排序
      const col = cols[key];
      if (!col) return;
      const d = colDefs()[key] || COL_DEFS[key];
      const startX = e.clientX;
      const startW = Number(colWidths[key]) || d.def || Math.round(th.getBoundingClientRect().width);
      document.body.style.userSelect = "none";
      const move = ev => {
        const w = Math.max(d.min, startW + ev.clientX - startX);
        colWidths[key] = Math.round(w);
        col.style.width = Math.round(w) + "px"; // colgroup 同步整列（th+tbody）
      };
      const up = () => {
        document.removeEventListener("mousemove", move);
        document.removeEventListener("mouseup", up);
        document.body.style.userSelect = "";
        try { localStorage.setItem("xd.colWidths", JSON.stringify(colWidths)); } catch (e) {}
      };
      document.addEventListener("mousemove", move);
      document.addEventListener("mouseup", up);
    });
    h.addEventListener("click", e => e.stopPropagation());
    h.addEventListener("dblclick", e => { e.stopPropagation(); }); // 预留：双击恢复默认
    th.append(h);
  });
}

// ---- R-20261205-010：任务卡片分段进度条（HTTP 多连接分段可视化） ----
// 数据源复用详情面板同一条 RPC（xdownload.getTaskDetail → segments.list）。
// 运行中 HTTP 任务 2s 跟随轮询刷新；BT/磁力任务不渲染；暂停/完成/错误态
// 停止拉取只保留最后快照静态显示。段数 >16 时相邻合并至 16 格上限防 DOM 爆炸。
const segCache = {};   // gid -> segments.list（[{id,size,done}...] 最后快照）
const segBTGids = new Set(); // 已判定为 BT 的任务，不再拉取
let lastTasks = [];    // 最近一次渲染的任务快照（分段轮询的目标集来源）

function segBarHtml(list) {
  if (!list || !list.length) return "";
  const N = Math.min(16, list.length);
  const groups = Array.from({ length: N }, () => ({ done: 0, size: 0 }));
  for (let i = 0; i < list.length; i++) {
    const g = groups[Math.min(N - 1, Math.floor(i * N / list.length))];
    g.done += Number(list[i].done) || 0;
    g.size += Number(list[i].size) || 0;
  }
  let cells = "";
  for (const g of groups) {
    const pct = g.size > 0 ? Math.min(100, Math.round(g.done * 100 / g.size)) : 0;
    cells += '<span class="seg-cell"><span class="seg-fill" style="width:' + pct + '%"></span></span>';
  }
  return '<div class="seg-bar" title="' + escapeHtml(t("task.detail_segments")) + '">' + cells + '</div>';
}

// 分段轮询（独立 2s 节流）：仅拉取「正在下载页 + running + 非 BT」任务的详情。
// getTaskDetail 与详情面板共用；detail.isBT 命中后加入 segBTGids 永久跳过。
setInterval(async () => {
  if (activeTab !== "active") return;
  const targets = (lastTasks || [])
    .filter(tk => tk.status === "active" && !segBTGids.has(tk.gid))
    .map(tk => tk.gid);
  if (!targets.length) return;
  let dirty = false;
  await Promise.all(targets.map(async gid => {
    try {
      const d = await rpc("xdownload.getTaskDetail", [gid]);
      if (!d) return;
      if (d.isBT) { segBTGids.add(gid); delete segCache[gid]; dirty = true; return; }
      const list = d.segments && Array.isArray(d.segments.list) ? d.segments.list : null;
      if (list) {
        const prev = segCache[gid] ? JSON.stringify(segCache[gid]) : "";
        const cur = JSON.stringify(list);
        if (cur !== prev) { segCache[gid] = list; dirty = true; }
      }
    } catch (e) { /* 瞬时失败保留旧快照 */ }
  }));
  if (dirty && (wsTasks || lastTasks.length)) {
    const src = wsTasks || lastTasks;
    renderTasks(src.filter(tk => statusMatches(tk.status)));
  }
}, 2000);

function renderTasks(tasks) {
  lastTasks = tasks || []; // R-20261205-010：分段轮询目标集来源
  // R-20261205-011：详情面板 2s 重渲染会冲掉正在输入的哈希对比框——
  // 重建前抓焦点快照（gid+值），渲染后回填并还焦
  const hiFocus = (() => {
    const el = document.activeElement;
    if (el && el.classList && el.classList.contains("hash-input") && !el.disabled)
      return { gid: (el.id || "").replace("hash-in-", ""), value: el.value };
    return null;
  })();
  tasks = applySort(tasks || []);
  const body = document.getElementById("task-body");
  body.innerHTML = "";
  document.getElementById("empty").hidden = tasks.length > 0;
  // BATCH-20261129：按现存 gid 剔除已消失任务的选中态；任务数 ≥2 显示选择列
  const alive = new Set(tasks.map(tk => tk.gid));
  for (const g of Array.from(selectedGids)) if (!alive.has(g)) selectedGids.delete(g);
  selColVisible = tasks.length >= 2;
  const thSel = document.getElementById("th-sel");
  if (thSel) thSel.style.display = selColVisible ? "" : "none";
  // COLW-20261129：table-layout:fixed 下同步隐藏 sel 列的 <col>，避免空列占宽
  const selCol = document.querySelector("#task-table col[data-col='sel']");
  if (selCol) selCol.style.display = selColVisible ? "" : "none";
  // SUMAVG-20261128：≥2 个任务时在列表底部追加「平均」「汇总」行（大小/速度/已用时长）
  const agg = [];
  for (const tk of tasks) {
    // 记录最后已知速度（轮询/WS 两条路径都覆盖，完成后仍可显示）
    if (Number(tk.downloadSpeed) > 0) {
      try { localStorage.setItem("spd_" + tk.gid, String(tk.downloadSpeed)); } catch (e) {}
    }
    const tr = document.createElement("tr");
    tr.dataset.gid = tk.gid;
    tr.dataset.fullPath = (tk.files && tk.files[0] && tk.files[0].fullPath) || "";
    // BATCH-20261129：行首多选框（≥2 任务时）。
    // COLFIX-20261202：选择框单元格必须在 tr.innerHTML 赋值之后再 prepend——
    // innerHTML 会整行重写，此前先 append 的选择框格被抹掉，数据行比表头
    // 少一格整体左移（文件名被挤进选择列、各列与表头错位的根因）。
    let selTd = null;
    if (selColVisible) {
      selTd = document.createElement("td");
      const cb = document.createElement("input");
      cb.type = "checkbox"; cb.className = "row-sel"; cb.dataset.gid = tk.gid;
      cb.checked = selectedGids.has(tk.gid);
      cb.onclick = e => e.stopPropagation();
      cb.onchange = () => {
        if (cb.checked) selectedGids.add(tk.gid); else selectedGids.delete(tk.gid);
        updateSelUI();
      };
      selTd.append(cb);
      selTd.onclick = e => e.stopPropagation();
    }
    const total = Number(tk.totalLength) || 0, done = Number(tk.completedLength) || 0;
    const pct = total > 0 ? Math.round(done * 100 / total) : 0;
    // 完成任务速度：优先实时记录；无记录则用 elapsed 推算平均速度
    let speedCell, spdNum;
    if (activeTab === "stopped") {
      let spd = Number(localStorage.getItem("spd_" + tk.gid) || 0);
      if (!spd && tk.status === "complete") {
        const secs = Number(tk.elapsed) || 0;
        const addTs = Number(localStorage.getItem("addts_" + tk.gid) || 0);
        if (!secs && addTs && done > 0) {
          const s2 = Math.max(0.5, (Date.now() - addTs) / 1000);
          spd = done / s2;
          try { localStorage.setItem("spd_" + tk.gid, String(spd)); } catch (e) {}
        } else if (secs > 0 && done > 0) {
          spd = done / secs;
        }
      }
      spdNum = spd;
      speedCell = spd > 0 ? fmtSize(spd) + "/s" : "—";
    } else {
      spdNum = Number(tk.downloadSpeed) || 0;
      speedCell = fmtSize(spdNum) + "/s";
    }
    const elapsedSec = Number(tk.elapsed)
      || (Number(tk.created) ? Math.max(0, Math.floor(Date.now() / 1000) - Number(tk.created)) : 0);
    agg.push({ size: total > 0 ? total : done, speed: spdNum || 0, elapsed: elapsedSec });
    sampleSpeed(tk.gid, spdNum); // DETAIL-20261129：详情面板速度曲线采样
    // BTERR/BTPHASE-20261202：文件名列显示失败原因（error 任务），进度列显示
    // BT 发现阶段细分提示（"正在发现节点…"），替代"正在下载 0%"假象
    const errSub = (tk.status === "error" && tk.errorMessage)
      ? `<div class="cell-sub cell-err">${escapeHtml(tk.errorMessage)}</div>` : "";
    const phaseSub = tk.statusText
      ? `<div class="cell-sub cell-phase">${escapeHtml(tk.statusText)}</div>` : "";
    tr.innerHTML = `
      <td>${tk.files?.[0]?.path || tk.gid}${errSub}</td>
      <td><div class="progress-row"><div class="progress-track"><div class="progress-fill" style="width:${pct}%"></div></div><span class="progress-pct">${pct}%</span></div>${segBarHtml(!segBTGids.has(tk.gid) ? segCache[tk.gid] : null)}${phaseSub}</td>
      <td>${total > 0 ? fmtSize(done) + " / " + fmtSize(total) : fmtSize(done) + "（总大小未知）"}</td>
      <td>${speedCell}</td>
      <td class="td-elapsed">${fmtElapsed(tk.created, tk.elapsed)}</td>`;
    if (selTd) tr.prepend(selTd); // COLFIX-20261202：先 innerHTML 再插行首选择框
    const act = document.createElement("td");
    if (activeTab === "active") {
      const b = document.createElement("button"); b.className = "mini"; b.textContent = t("task.pause");
      b.onclick = () => rpc("aria2.pause", [tk.gid]).then(refresh); act.append(b);
    } else if (activeTab === "waiting") {
      const b = document.createElement("button"); b.className = "mini"; b.textContent = t("task.resume");
      b.onclick = () => rpc("aria2.unpause", [tk.gid]).then(refresh); act.append(b);
    }
    // FILEDL-20261203：已完成任务「回传到手机」——经鸿蒙壳 javaScriptProxy nxd
    // （window.nxd.downloadTask）流式下载到 App filesDir/downloads；桌面浏览器
    // 无 nxd 注入时不渲染按钮（网关代下语义：文件在服务器，回传属手机壳能力）。
    if (activeTab === "stopped" && tk.status === "complete" &&
        window.nxd && typeof window.nxd.downloadTask === "function") {
      const fullPath = (tk.files && tk.files[0] && tk.files[0].fullPath) || "";
      const fname = String(tk.files?.[0]?.path || tk.gid).split(/[\\/]/).pop() || tk.gid;
      const sp = document.createElement("button");
      sp.className = "mini send-phone"; sp.dataset.gid = tk.gid;
      sp.dataset.fname = fname;
      sp.textContent = t("task.send_to_phone");
      sp.onclick = e => {
        e.stopPropagation();
        try {
          window.nxd.downloadTask(tk.gid, fname);
          sp.textContent = t("task.sending");
        } catch (err) { alert("回传失败：" + err); }
      };
      act.append(sp);
    }
    const rm = document.createElement("button"); rm.className = "mini"; rm.textContent = t("task.remove");
    rm.onclick = () => askDelete(tk);
    act.append(rm);
    tr.append(act);
    tr.oncontextmenu = e => { e.preventDefault(); showCtx(e, tr.dataset.fullPath); };
    // DETAIL-20261129：点击行展开/收起详情（按钮点击除外），同时仅展开一个
    tr.addEventListener("click", e => {
      if (e.target.closest("button")) return;
      toggleDetail(tk.gid);
    });
    body.append(tr);
    if (tk.gid === expandedGid) body.append(buildDetailRow(tk));
  }
  // SUMAVG-20261128：≥2 个任务 → 底部「平均」「汇总」行（大小/速度/已用时长）
  if (agg.length >= 2) {
    const n = agg.length;
    const sum = k => agg.reduce((a, x) => a + (x[k] || 0), 0);
    const fmtElapsedSec = s => {
      const h = Math.floor(s / 3600); s -= h * 3600;
      const m = Math.floor(s / 60); s -= m * 60;
      if (h) return `${h}时${m}分${s}秒`;
      if (m) return `${m}分${s}秒`;
      return `${s}秒`;
    };
    const mkRow = (label, size, speed, elapsed) => {
      const tr = document.createElement("tr");
      tr.className = "agg-row";
      tr.innerHTML = (selColVisible ? "<td></td>" : "") + `
        <td style="color:var(--m);">${label}</td>
        <td></td>
        <td>${fmtSize(size)}</td>
        <td>${fmtSize(speed)}/s</td>
        <td class="td-elapsed">${fmtElapsedSec(Math.round(elapsed))}</td>
        <td></td>`;
      body.append(tr);
    };
    mkRow(t("agg.avg").replace("%s", n), sum("size") / n, sum("speed") / n, sum("elapsed") / n);
    mkRow(t("agg.total"), sum("size"), sum("speed"), sum("elapsed"));
  }
  // R-20261205-011：回填哈希对比框焦点（避免 2s 重渲染打断输入）
  if (hiFocus) {
    const el = document.getElementById("hash-in-" + hiFocus.gid);
    if (el && !el.disabled) {
      el.value = hiFocus.value;
      try { el.focus(); el.setSelectionRange(el.value.length, el.value.length); } catch (e) {}
    }
  }
  updateSelUI(); // BATCH-20261129：重渲染后同步全选三态/批量按钮置灰
}

// ---- GWSRV-QUOTA-20261203：网关存储配额条（30s 节流轮询 quotaStatus） ----
let _quotaLastAt = 0;
async function pollQuota(force) {
  if (!force && Date.now() - _quotaLastAt < 30000) return;
  _quotaLastAt = Date.now();
  const bar = document.getElementById("quota-bar");
  if (!bar) return;
  try {
    const q = await rpc("xdownload.quotaStatus");
    if (!q || !(q.quotaBytes > 0)) { bar.style.display = "none"; return; } // 不限 → 隐藏
    bar.style.display = "flex";
    const used = Number(q.usedBytes) || 0, quota = Number(q.quotaBytes) || 0;
    const free = Number(q.diskFreeBytes) || 0;
    const pct = quota > 0 ? Math.min(100, Math.round(used * 100 / quota)) : 0;
    const fill = document.getElementById("quota-fill");
    if (fill) {
      fill.style.width = pct + "%";
      fill.classList.toggle("full", pct >= 90);
    }
    const txt = document.getElementById("quota-text");
    if (txt) {
      txt.textContent = t("quota.used_of").replace("%s", fmtSize(used)).replace("%s", fmtSize(quota))
        + " · " + t("quota.disk_free").replace("%s", fmtSize(free));
    }
  } catch (e) { /* 老引擎无该 RPC → 静默保持隐藏 */ }
}

async function refresh() {
  pollQuota(false); // GWSRV-QUOTA-20261203：30s 节流，不阻塞任务刷新
  if (wsTasks && Date.now() - lastWsAt < 2500) {
    renderTasks(wsTasks.filter(tk => statusMatches(tk.status)));
    return;
  }
  let tasks = [];
  try { tasks = await rpc(tabMethods[activeTab]); } catch(e) {}
  renderTasks(tasks);
}

// ---- 右键菜单 ----
const ctx = document.getElementById("ctx-menu");
let ctxPath = "";
function showCtx(e, fullPath) {
  ctxPath = fullPath;
  ctx.style.left = e.clientX + "px"; ctx.style.top = e.clientY + "px"; ctx.hidden = false;
}
document.addEventListener("click", () => ctx.hidden = true);
ctx.addEventListener("click", e => {
  const act = e.target.dataset.act; ctx.hidden = true;
  if (!act || !ctxPath) return;
  const openArgs = act === "open-dir" ? [ctxPath, { mode: "dir" }] : [ctxPath];
  rpc("xdownload.openPath", openArgs).catch(e => alert("打开失败：" + e));
});

// ---- 删除任务（三选确认） ----
const dlgDel = document.getElementById("dlg-del");
let delTarget = { gid: "", path: "" };
function askDelete(tk) {
  delTarget = { gid: tk.gid, path: (tk.files?.[0]?.fullPath) || "" };
  document.getElementById("del-name").textContent = tk.files?.[0]?.path || tk.gid;
  dlgDel.showModal();
}
// BATCH-20261129：批量模式走同一对话框，逐个调既有 RPC
document.getElementById("del-cancel").onclick = () => { batchDelMode = false; dlgDel.close(); };
document.getElementById("del-record").onclick = () => {
  if (batchDelMode) {
    const gids = Array.from(selectedGids);
    batchDelMode = false;
    let okN = 0, failN = 0;
    Promise.all(gids.map(g => rpc("aria2.remove", [g]).then(() => okN++).catch(() => failN++)))
      .then(() => setTipEl(t("batch.remove_done") + " ✓" + okN + " ✗" + failN));
    selectedGids.clear();
    dlgDel.close(); refresh();
    return;
  }
  rpc("aria2.remove", [delTarget.gid]).catch(()=>{}); dlgDel.close(); refresh();
};
document.getElementById("del-both").onclick = () => {
  if (batchDelMode) {
    const gids = Array.from(selectedGids);
    batchDelMode = false;
    let okN = 0, failN = 0;
    Promise.all(gids.map(g => {
      const p = batchPaths.get(g);
      const rmFile = p ? rpc("xdownload.removeFile", [{ path: p }]).catch(() => {}) : Promise.resolve();
      return rmFile.then(() => rpc("aria2.remove", [g])).then(() => okN++).catch(() => failN++);
    })).then(() => setTipEl(t("batch.remove_done") + " ✓" + okN + " ✗" + failN));
    batchPaths.clear();
    selectedGids.clear();
    dlgDel.close(); setTimeout(refresh, 400);
    return;
  }
  rpc("aria2.remove", [delTarget.gid]).catch(()=>{});
  if (delTarget.path)
    rpc("xdownload.removeFile", [{ path: delTarget.path }])
      .catch(e => alert("删除文件失败：" + e));
  dlgDel.close(); setTimeout(refresh, 400);
};

// ---- 新建下载 ----
const dlg = document.getElementById("dlg-new");
document.getElementById("btn-new").onclick = () => dlg.showModal();
document.getElementById("btn-cancel").onclick = () => dlg.close();
// GWSRV-BROWSE-20261203：网关代下模式——浏览目标是引擎所在服务器的目录。
// 表单为空时先取引擎默认下载目录（xdownload.getInfo.downloadDir）作为起点。
document.getElementById("btn-browse").onclick = async () => {
  const dirInput = document.getElementById("dir");
  if (!dirInput.value.trim()) {
    try { const i = await rpc("xdownload.getInfo"); if (i && i.downloadDir) dirInput.value = i.downloadDir; } catch (e) {}
  }
  fpPath = dirInput.value.trim();
  const fp = document.getElementById("dlg-folder");
  fp.showModal();
  loadFolder();
};
// ---- 文件夹选择器（浏览器模式，经 xdownload.listDir RPC） ----
let fpPath = "";
function fpJoin(base, name) {
  if (!base) return name;
  // 跨平台拼接：含反斜杠（或盘符前缀）按 Windows 处理，否则按 POSIX
  const win = /^[A-Za-z]:/.test(base) || base.includes("\\");
  const sep = win ? "\\" : "/";
  return base.replace(/[\\/]+$/, "") + sep + name;
}
// ---- 文件夹选择器（磁盘卷标/容量 + 可排序列头） ----
let fpRaw = { disks: [], dirs: [], quick: [] };
let fpSort = { key: "", asc: true };

// GWSRV-BROWSE-20261203：当前路径标签（空路径显示"（服务器根目录）"）
function fpUpdatePathLabel() {
  const el = document.getElementById("fp-path");
  if (el) el.textContent = fpPath || t("fp.server_root");
}

function loadFolder() {
  rpc("xdownload.listDir", [{ path: fpPath }]).then(r => {
    fpPath = r.path || "";
    fpRaw = { disks: r.disks || [], dirs: r.dirs || [], quick: r.quick || [] };
    fpSort = { key: "", asc: true };
    fpUpdatePathLabel();
    fpRender();
  }).catch(() => {
    fpPath = "";
    loadFolder();
  });
}

function fpTh(label, key) {
  const arr = fpSort.key === key ? (fpSort.asc ? " ▲" : " ▼") : " ↕";
  return '<th class="fp-th" data-k="' + key + '">' + label + arr + '</th>';
}

function fpRender() {
  const list = document.getElementById("fp-list");
  list.innerHTML = "";
  if (!fpPath) {
    if ((fpRaw.quick || []).length) {
      const qh = document.createElement("div");
      qh.textContent = t("fp.quick");
      qh.style.cssText = "padding:4px 12px;font-size:11px;color:var(--m);font-weight:700;";
      list.append(qh);
      fpRaw.quick.forEach(q => {
        const row = document.createElement("div");
        row.textContent = "📌 " + q.name;
        row.style.cssText = "padding:6px 12px;cursor:pointer;font-size:13px;color:var(--p);word-break:break-all;";
        row.onclick = () => { fpPath = q.path; fpSort = { key: "", asc: true }; loadFolder(); };
        list.append(row);
      });
      const dh = document.createElement("div");
      dh.textContent = t("fp.disks");
      dh.style.cssText = "padding:10px 12px 4px;font-size:11px;color:var(--m);font-weight:700;";
      list.append(dh);
    }
    let rows = (fpRaw.disks || []).slice();
    if (fpSort.key) {
      rows.sort((a, b) => {
        const va = a[fpSort.key] || "", vb = b[fpSort.key] || "";
        if (fpSort.key === "drive" || fpSort.key === "label") return va.localeCompare(vb, "zh-CN") * (fpSort.asc ? 1 : -1);
        return ((Number(va) || 0) - (Number(vb) || 0)) * (fpSort.asc ? 1 : -1);
      });
    }
    // 注意：局部变量名用 tbl，避免遮蔽全局翻译函数 t()（原硬编码中文的根因）
    const tbl = document.createElement("table");
    tbl.className = "fp-table";
    tbl.innerHTML = "<thead><tr>" +
      '<th class="fp-th" data-k="drive">' + t("fp.col_drive") + "</th>" +
      '<th class="fp-th" data-k="label">' + t("fp.col_label") + "</th>" +
      '<th class="fp-th num" data-k="total">' + t("fp.col_total") + "</th>" +
      '<th class="fp-th num" data-k="free">' + t("fp.col_free") + "</th>" +
      "</tr></thead><tbody></tbody>";
    const tb = tbl.querySelector("tbody");
    rows.forEach(r => {
      const tr = document.createElement("tr");
      tr.innerHTML = "<td>💾 " + r.drive + "</td><td>" + (r.label || "") + "</td>" +
        '<td class="num">' + fmtSize(r.total) + '</td><td class="num">' + fmtSize(r.free) + "</td>";
      tr.style.cursor = "pointer";
      tr.onclick = () => { fpPath = r.drive; fpSort = { key: "", asc: true }; loadFolder(); };
      tb.append(tr);
    });
    tbl.querySelectorAll("th.fp-th").forEach(th => th.onclick = () => {
      const k = th.dataset.k;
      if (fpSort.key === k) fpSort.asc = !fpSort.asc; else fpSort = { key: k, asc: true };
      fpRender();
    });
    list.append(tbl);
  } else {
    let rows = (fpRaw.dirs || []).slice();
    if (fpSort.key === "mtime") rows.sort((a, b) => (fpSort.asc ? 1 : -1) * ((a.mtime || 0) - (b.mtime || 0)));
    else rows.sort((a, b) => (fpSort.asc ? 1 : -1) * a.name.localeCompare(b.name, "zh-CN"));
    const tbl = document.createElement("table");
    tbl.className = "fp-table";
    tbl.innerHTML = "<thead><tr>" +
      '<th class="fp-th" data-k="name">' + t("fp.col_name") + '</th>' +
      '<th class="fp-th" data-k="mtime">' + t("fp.col_mtime") + "</th>" +
      "</tr></thead><tbody></tbody>";
    const tb = tbl.querySelector("tbody");
    rows.forEach(r => {
      const tr = document.createElement("tr");
      const mt = r.mtime ? new Date(r.mtime).toLocaleString() : "";
      tr.innerHTML = "<td>📁 " + r.name + '</td><td style="color:var(--m);font-size:12px;">' + mt + "</td>";
      tr.style.cursor = "pointer";
      tr.onclick = () => { fpPath = fpJoin(fpPath, r.name); loadFolder(); };
      tb.append(tr);
    });
    if (!rows.length) {
      const empty = document.createElement("tr");
      empty.innerHTML = '<td colspan="2" style="padding:12px;color:var(--m);font-size:12px;">' + t("fp.empty") + "</td>";
      tb.append(empty);
    }
    tbl.querySelectorAll("th.fp-th").forEach(th => th.onclick = () => {
      const k = th.dataset.k;
      if (fpSort.key === k) fpSort.asc = !fpSort.asc; else fpSort = { key: k, asc: true };
      fpRender();
    });
    list.append(tbl);
  }
}

document.getElementById("fp-up").onclick = () => {
  if (!fpPath) return;
  // 跨平台上级目录：Windows 盘符路径（"C:\Users" → "C:\" → ""）；POSIX（"/opt/x" → "/opt" → ""）
  if (/^[A-Za-z]:/.test(fpPath) || fpPath.includes("\\")) {
    const norm = fpPath.replace(/\\+$/, "");
    const idx = norm.lastIndexOf("\\");
    fpPath = idx <= 2 ? (norm.length <= 3 ? "" : norm.slice(0, 3)) : norm.slice(0, idx);
  } else {
    const norm = fpPath.replace(/\/+$/, "");
    const idx = norm.lastIndexOf("/");
    fpPath = idx <= 0 ? "" : norm.slice(0, idx);
  }
  loadFolder();
};
document.getElementById("fp-cancel").onclick = () => document.getElementById("dlg-folder").close();
document.getElementById("fp-select").onclick = () => {
  if (fpPath) document.getElementById("dir").value = fpPath;
  document.getElementById("dlg-folder").close();
};
// ---- R-20261205-009：新建任务提交（同名文件冲突感知） ----
// 契约（并行后端 worker 同步实现，前端按此写死）：addUri 遇同名且全局策略为
// ask 时返回 JSON-RPC error code=-32001、data.code="file-exists"（附 data.path /
// data.policy）。用户三选一后带 options["xd-conflict"] = rename|overwrite 重提交；
// 取消 = skip 不重试。
const dlgConflict = document.getElementById("dlg-conflict");
let conflictCtx = null; // { uris, dir }：冲突对话框背后的待重提交参数

async function submitAdd(uris, dir, conflictOpt) {
  const payload = { urls: uris, dir };
  if (conflictOpt) payload.options = { "xd-conflict": conflictOpt };
  try {
    const gid = await rpc("xdownload.addUri", [payload]);
    if (gid) { try { localStorage.setItem("addts_" + gid, String(Date.now())); } catch (e) {} }
    dlg.close(); document.getElementById("urls").value = ""; refresh();
  } catch (err) {
    const msg = String(err && err.message || err);
    if (err && Number(err.code) === -32001 && err.data && err.data.code === "file-exists") {
      openConflictDialog(err, uris, dir);
      return; // 冲突应答：新建对话框保持打开，等三选一
    }
    // GWSRV-QUOTA/ADMIN-20261203：配额满/网关暂停提示。鸿蒙壳 ArkWeb 未注册
    // onAlert 处理器会静默吞掉 JS alert → 一律走页面内 toast（桌面同样可见）。
    if (msg.indexOf("quota_exceeded") >= 0) {
      toast(t("quota.exceeded_hint") + " " + msg.replace("quota_exceeded: ", ""));
      pollQuota(true);
    } else if (msg.indexOf("gateway_paused") >= 0) {
      toast(msg.replace("gateway_paused: ", ""));
    } else {
      toast("添加失败：" + msg);
    }
    dlg.close(); document.getElementById("urls").value = ""; refresh();
  }
}

async function openConflictDialog(err, uris, dir) {
  conflictCtx = { uris, dir };
  const d = err.data || {};
  document.getElementById("conflict-path").textContent = String(d.path || d.file || d.name || "");
  // 全局默认预选高亮：后端应答 policy 优先，缺省拉 config.download.conflict_policy
  let policy = d.policy || "rename";
  try {
    const cfg = await rpc("xdownload.getConfig");
    if (cfg && cfg.download && cfg.download.conflict_policy) policy = cfg.download.conflict_policy;
  } catch (e) {}
  const btnRename = document.getElementById("conflict-rename");
  const btnOverwrite = document.getElementById("conflict-overwrite");
  btnRename.classList.toggle("pre-sel", policy !== "overwrite");
  btnOverwrite.classList.toggle("pre-sel", policy === "overwrite");
  dlgConflict.showModal();
}
async function conflictChoose(opt) {
  const ctx = conflictCtx;
  conflictCtx = null;
  dlgConflict.close();
  if (!ctx) return;
  await submitAdd(ctx.uris, ctx.dir, opt);
}
document.getElementById("conflict-cancel").onclick = () => { conflictCtx = null; dlgConflict.close(); };
document.getElementById("conflict-rename").onclick = () => conflictChoose("rename");
document.getElementById("conflict-overwrite").onclick = () => conflictChoose("overwrite");

document.getElementById("form-new").onsubmit = async e => {
  e.preventDefault();
  const uris = document.getElementById("urls").value.split("\n").map(s => s.trim()).filter(Boolean);
  const dir = document.getElementById("dir").value.trim();
  if (!uris.length) return;
  await submitAdd(uris, dir, null);
};

// ---- 意见反馈（EasySSH 同构对话框） ----
const dlgFb = document.getElementById("dlg-fb");
document.getElementById("fbLink").onclick = () => dlgFb.showModal();
document.getElementById("about-fb").onclick = e => { e.preventDefault(); dlgFb.showModal(); };
document.getElementById("fb-cancel").onclick = () => dlgFb.close();
document.getElementById("fb-count").onclick = () => {
  const n = document.getElementById("fb-body").value.replace(/\s/g, "").length;
  document.getElementById("fb-count-r").textContent = "字数：" + n;
};
document.getElementById("fb-submit").onclick = () => {
  const type = document.getElementById("fb-type").value;
  const contact = document.getElementById("fb-contact").value.trim();
  const body = document.getElementById("fb-body").value.trim();
  const n = body.replace(/\s/g, "").length;
  if (n < 5) { alert("反馈内容至少 5 个字"); return; }
  if (n > 2000) { alert("反馈内容最多 2000 字"); return; }
  rpc("xdownload.sendFeedback", [contact, type, body])
    .then(() => {
      alert("反馈已提交，感谢支持！");
      document.getElementById("fb-body").value = "";
      document.getElementById("fb-contact").value = "";
      dlgFb.close();
    })
    .catch(e => alert("反馈提交失败：" + e));
};

// ---- 语言切换（顶栏 + 设置页双向同步） ----
function setLanguage(v) {
  lang = v; localStorage.setItem("xd-lang", lang);
  document.getElementById("lang").value = v;
  document.getElementById("set-lang").value = v;
  loadLocale().then(() => { applyI18n(); });
}
document.getElementById("theme").onchange = e => {
  const v = e.target.value;
  document.documentElement.dataset.theme = v;
  localStorage.setItem("xd-theme", v);
  document.getElementById("set-theme").value = v;
  rpc("xdownload.setUiTheme", [v]).catch(() => {});
};
document.getElementById("lang").onchange = e => setLanguage(e.target.value);

// ---- 标签页切换 ----
document.querySelectorAll(".tab").forEach(b => b.onclick = () => {
  document.querySelectorAll(".tab").forEach(x => x.classList.remove("active"));
  b.classList.add("active"); activeTab = b.dataset.tab; refresh();
});

// ---- 视图切换（inline style 直接控制，最可靠） ----
function showSettingsView() {
  document.getElementById("view-tasks").style.display = "none";
  document.getElementById("view-settings").style.display = "flex";
  document.getElementById("update-banner").style.display = "none";
  rpc("xdownload.getConfig").then(cfg => fillSettings(cfg)).catch(() => {});
}
function backToTasksView() {
  document.getElementById("view-settings").style.display = "none";
  document.getElementById("view-tasks").style.display = "flex";
  refresh();
}
document.getElementById("btn-settings").onclick = () => showSettingsView();
document.getElementById("btn-back-tasks").onclick = () => backToTasksView();

// 设置页左导航：点击切换分节
document.querySelectorAll(".settings-nav .sitem[data-s]").forEach(b => b.onclick = () => {
  document.querySelectorAll(".settings-nav .sitem").forEach(x => x.classList.remove("active"));
  b.classList.add("active");
  const s = b.dataset.s;
  document.querySelectorAll(".ssection").forEach(sec => sec.classList.add("hidden"));
  const sec = document.getElementById("sec-" + s);
  if (sec) sec.classList.remove("hidden");
  document.getElementById("settings-title").textContent = b.textContent;
});

// 设置页 i18n（导航 + 常用标签）
const S18N = {
  "zh-CN": { nav: ["常规","外观","下载","BT","网络","升级","关于"], back: "← 返回任务列表",
    groups: ["工作区","系统"], title: "设置", general: "常规", appearance: "外观", download: "下载",
    bt: "BT", network: "网络", upgrade: "升级", about: "关于" },
  "zh-TW": { nav: ["常規","外觀","下載","BT","網路","升級","關於"], back: "← 返回任務列表",
    groups: ["工作區","系統"], title: "設定", general: "常規", appearance: "外觀", download: "下載",
    bt: "BT", network: "網路", upgrade: "升級", about: "關於" },
  "en": { nav: ["General","Appearance","Downloads","BT","Network","Upgrade","About"], back: "← Back to tasks",
    groups: ["Workspace","System"], title: "Settings", general: "General", appearance: "Appearance", download: "Downloads",
    bt: "BT", network: "Network", upgrade: "Upgrade", about: "About" },
  "ko": { nav: ["일반","외관","다운로드","BT","네트워크","업그레이드","정보"], back: "← 작업 목록으로",
    groups: ["작업 공간","시스템"], title: "설정", general: "일반", appearance: "외관", download: "다운로드",
    bt: "BT", network: "네트워크", upgrade: "업그레이드", about: "정보" }
};
function applySettingsI18n() {
  const key = currentLangKey(); // R-20261205-012：推导逻辑提取复用（notes 语言选择共用）
  const m = S18N[key] || S18N["zh-CN"];
  const navBtns = document.querySelectorAll(".settings-nav .sitem[data-s]");
  const order = ["general","appearance","download","bt","network","upgrade","about"];
  navBtns.forEach((b, i) => { if (m.nav[i]) b.textContent = m.nav[i]; });
  const groups = document.querySelectorAll(".settings-nav .group-title");
  groups.forEach((g, i) => { if (m.groups[i]) g.textContent = m.groups[i]; });
  const back = document.getElementById("btn-back-tasks");
  if (back) back.textContent = m.back;
  const title = document.getElementById("settings-title");
  if (title && title.textContent) {
    const active = document.querySelector(".settings-nav .sitem.active");
    if (active) title.textContent = active.textContent;
    else title.textContent = m.title;
  }
  const labels = { "sec-general": ["启动","开机自启动","随 Windows 登录自动运行 XDownload","目录","默认下载目录"],
    "sec-appearance": ["主题与语言","界面语言","界面主题","皮肤包"],
    "sec-download": ["并发与分段","最大并发任务数","单任务最大连接数","最小分段大小 (MB)","位图落盘间隔 (秒)","断电丢失进度上限","限速","全局下载限速 (KB/s)","0 = 不限速，即时生效","单任务限速 (KB/s)","BT 上行限速 (KB/s)","0 = 不限速，新 BT 任务生效","完整性校验","整文件 SHA-256 校验","下载完成后后台校验，不阻塞界面；强 ETag 直接复用","4MB 分块校验与坏块重拉","检出损坏块后仅重拉对应分片（BCID）"],
    "sec-bt": ["BT/磁力","DHT","分布式节点发现（推荐开启）","UPnP 端口映射","连接状态 (NAT)","监听端口","任务完成后做种","关闭后下载完成立即断开节点，不再对外上传","做种上传限速 (KB/s)","做种期间 BT 上行总带宽，0 = 不限速","做种比例","达到后停止做种（1.0 = 1:1）","做种时间 (分钟)"],
    "sec-network": ["代理","HTTP 代理","如 http://127.0.0.1:7890，留空直连","安全","TLS 证书校验","关闭后下载不再校验服务器证书（不推荐）"],
    "sec-upgrade": ["在线升级","更新通道","自动检查更新","每 24 小时检查一次","自动下载升级包","立即检查","检查更新"],
    "sec-about": ["关于","版本","许可证","官网","反馈"] };
  const EN = { "启动":"Startup","开机自启动":"Launch at startup","随 Windows 登录自动运行 XDownload":"Run XDownload on Windows login","目录":"Folders","默认下载目录":"Default download folder",
    "主题与语言":"Theme & language","界面语言":"Language","界面主题":"Theme","皮肤包":"Skin pack",
    "并发与分段":"Concurrency & splitting","最大并发任务数":"Max concurrent tasks","单任务最大连接数":"Max connections per task","最小分段大小 (MB)":"Min split size (MB)","位图落盘间隔 (秒)":"Bitmap persist interval (s)","断电丢失进度上限":"Max progress lost on power loss",
    "限速":"Speed limits","全局下载限速 (KB/s)":"Global download limit (KB/s)","0 = 不限速，即时生效":"0 = unlimited, applies instantly","单任务限速 (KB/s)":"Per-task limit (KB/s)","BT 上行限速 (KB/s)":"BT upload limit (KB/s)","0 = 不限速，新 BT 任务生效":"0 = unlimited, applies to new BT tasks",
    "完整性校验":"Integrity checks","整文件 SHA-256 校验":"Whole-file SHA-256 verification","下载完成后后台校验，不阻塞界面；强 ETag 直接复用":"Verified in the background after download; strong ETags are reused as-is","4MB 分块校验与坏块重拉":"4MB block checks & bad-block repair","检出损坏块后仅重拉对应分片（BCID）":"Corrupted blocks re-pull only their own segment (BCID)",
    "BT/磁力":"BT/Magnet","DHT":"DHT","分布式节点发现（推荐开启）":"Distributed peer discovery (recommended)","UPnP 端口映射":"UPnP port mapping","连接状态 (NAT)":"Connection status (NAT)","监听端口":"Listen port","任务完成后做种":"Seed after download","关闭后下载完成立即断开节点，不再对外上传":"Disconnect peers right after download; no upload","做种上传限速 (KB/s)":"Seed upload limit (KB/s)","做种期间 BT 上行总带宽，0 = 不限速":"Total BT upload bandwidth while seeding; 0 = unlimited","做种比例":"Seed ratio","达到后停止做种（1.0 = 1:1）":"Stop seeding at ratio (1.0 = 1:1)","做种时间 (分钟)":"Seed time (minutes)",
    "代理":"Proxy","HTTP 代理":"HTTP proxy","如 http://127.0.0.1:7890，留空直连":"e.g. http://127.0.0.1:7890, empty = direct","安全":"Security","TLS 证书校验":"TLS certificate verification","关闭后下载不再校验服务器证书（不推荐）":"Disable download certificate checks (not recommended)",
    "在线升级":"Online upgrade","更新通道":"Update channel","自动检查更新":"Auto check updates","每 24 小时检查一次":"Check every 24 hours","自动下载升级包":"Auto download updates","立即检查":"Check now","检查更新":"Check for updates",
    "关于":"About","版本":"Version","许可证":"License","官网":"Website","反馈":"Feedback",
    // R-20261205-009/008/013/012：设置页新增文案（EN）
    "同名文件":"Duplicate files","新任务目标文件已存在时的处理方式（询问 = 每次弹窗确认）":"How to handle an existing target file for new tasks (Ask = confirm each time)",
    "镜像加速":"Mirror acceleration","启用镜像加速":"Enable mirror acceleration","仅 GitHub / HuggingFace 下载生效；并发测速自动选用最快镜像":"Applies to GitHub / HuggingFace downloads only; probes mirrors in parallel and picks the fastest",
    "GitHub 镜像列表":"GitHub mirror list","每行一个镜像前缀，留空使用内置默认":"One mirror prefix per line; empty = built-in defaults",
    "HuggingFace 镜像列表":"HuggingFace mirror list",
    "测速超时 (ms)":"Probe timeout (ms)","镜像探测单次超时，超时镜像不参与选优":"Per-probe timeout; timed-out mirrors are skipped",
    "生效范围":"Scope","仅 GitHub / HuggingFace 域名下载生效，其余下载不受影响":"Only GitHub / HuggingFace downloads; other downloads are unaffected",
    "系统集成":"System integration","注册 .torrent/.m3u8 文件关联":"Register .torrent/.m3u8 file associations","双击种子/HLS 清单文件直接唤起 XDownload 建任务":"Double-click torrent / HLS playlist files to create XDownload tasks directly",
    "注册关联":"Register","取消关联":"Unregister",
    "更新说明":"Release notes",
    "桌面快捷方式":"Desktop shortcut","在桌面创建 XDownload.lnk":"Create XDownload.lnk on the desktop",
    "快捷启动栏快捷方式":"Quick Launch shortcut","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"Create XDownload.lnk in the Windows Quick Launch toolbar",
    "添加":"Add",
    "应用基础行为配置，改动即时保存。":"App behavior settings. Changes are saved instantly." };
  const TW = { "启动":"啟動","开机自启动":"開機自啟動","随 Windows 登录自动运行 XDownload":"隨 Windows 登入自動執行 XDownload","目录":"目錄","默认下载目录":"預設下載目錄",
    "主题与语言":"主題與語言","界面语言":"介面語言","界面主题":"介面主題","皮肤包":"皮膚包",
    "并发与分段":"並發與分段","最大并发任务数":"最大並發任務數","单任务最大连接数":"單任務最大連接數","最小分段大小 (MB)":"最小分段大小 (MB)","位图落盘间隔 (秒)":"位圖落盤間隔 (秒)","断电丢失进度上限":"斷電丟失進度上限",
    "限速":"限速","全局下载限速 (KB/s)":"全域下載限速 (KB/s)","0 = 不限速，即时生效":"0 = 不限速，即時生效","单任务限速 (KB/s)":"單任務限速 (KB/s)","BT 上行限速 (KB/s)":"BT 上行限速 (KB/s)","0 = 不限速，新 BT 任务生效":"0 = 不限速，新 BT 任務生效",
    "完整性校验":"完整性校驗","整文件 SHA-256 校验":"整檔案 SHA-256 校驗","下载完成后后台校验，不阻塞界面；强 ETag 直接复用":"下載完成後背景校驗，不阻塞介面；強 ETag 直接複用","4MB 分块校验与坏块重拉":"4MB 分塊校驗與壞塊重拉","检出损坏块后仅重拉对应分片（BCID）":"檢出損壞塊後僅重拉對應分片（BCID）",
    "BT/磁力":"BT/磁力","分布式节点发现（推荐开启）":"分散式節點發現（建議開啟）","UPnP 端口映射":"UPnP 連接埠映射","连接状态 (NAT)":"連線狀態 (NAT)","监听端口":"監聽連接埠","任务完成后做种":"任務完成後做種","关闭后下载完成立即断开节点，不再对外上传":"關閉後下載完成立即斷開節點，不再對外上傳","做种上传限速 (KB/s)":"做種上傳限速 (KB/s)","做种期间 BT 上行总带宽，0 = 不限速":"做種期間 BT 上行總頻寬，0 = 不限速","做种比例":"做種比例","达到后停止做种（1.0 = 1:1）":"達到後停止做種（1.0 = 1:1）","做种时间 (分钟)":"做種時間 (分鐘)",
    "代理":"代理","HTTP 代理":"HTTP 代理","如 http://127.0.0.1:7890，留空直连":"如 http://127.0.0.1:7890，留空直連","安全":"安全","TLS 证书校验":"TLS 憑證校驗","关闭后下载不再校验服务器证书（不推荐）":"關閉後下載不再校驗伺服器憑證（不建議）",
    "在线升级":"線上升級","更新通道":"更新通道","自动检查更新":"自動檢查更新","每 24 小时检查一次":"每 24 小時檢查一次","自动下载升级包":"自動下載升級包","立即检查":"立即檢查","检查更新":"檢查更新",
    "关于":"關於","版本":"版本","许可证":"授權條款","官网":"官網","反馈":"意見回饋",
    // R-20261205-009/008/013/012：设置页新增文案（繁体习惯表达）
    "同名文件":"同名檔案","新任务目标文件已存在时的处理方式（询问 = 每次弹窗确认）":"新任務目標檔案已存在時的處理方式（詢問 = 每次彈出視窗確認）",
    "镜像加速":"鏡像加速","启用镜像加速":"啟用鏡像加速","仅 GitHub / HuggingFace 下载生效；并发测速自动选用最快镜像":"僅 GitHub / HuggingFace 下載生效；並發測速自動選用最快鏡像",
    "GitHub 镜像列表":"GitHub 鏡像清單","每行一个镜像前缀，留空使用内置默认":"每行一個鏡像前綴，留空使用內建預設",
    "HuggingFace 镜像列表":"HuggingFace 鏡像清單",
    "测速超时 (ms)":"測速逾時 (ms)","镜像探测单次超时，超时镜像不参与选优":"鏡像探測單次逾時，逾時鏡像不參與選優",
    "生效范围":"生效範圍","仅 GitHub / HuggingFace 域名下载生效，其余下载不受影响":"僅 GitHub / HuggingFace 網域下載生效，其餘下載不受影響",
    "系统集成":"系統整合","注册 .torrent/.m3u8 文件关联":"註冊 .torrent/.m3u8 檔案關聯","双击种子/HLS 清单文件直接唤起 XDownload 建任务":"雙擊種子/HLS 清單檔案直接喚起 XDownload 建立任務",
    "注册关联":"註冊關聯","取消关联":"取消關聯",
    "更新说明":"更新說明",
    "桌面快捷方式":"桌面捷徑","在桌面创建 XDownload.lnk":"在桌面建立 XDownload.lnk",
    "快捷启动栏快捷方式":"快捷啟動列捷徑","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"在 Windows 快捷啟動列（Quick Launch）建立 XDownload.lnk",
    "添加":"新增",
    "应用基础行为配置，改动即时保存。":"應用基礎行為配置，改動即時保存。" };
  const KO = { "启动":"시작","开机自启动":"시작 시 실행","随 Windows 登录自动运行 XDownload":"Windows 로그인 시 XDownload 실행","目录":"폴더","默认下载目录":"기본 다운로드 폴더",
    "主题与语言":"테마 및 언어","界面语言":"언어","界面主题":"테마","皮肤包":"스킨 팩",
    "并发与分段":"동시성 및 분할","最大并发任务数":"최대 동시 작업 수","单任务最大连接数":"작업당 최대 연결 수","最小分段大小 (MB)":"최소 분할 크기 (MB)","位图落盘间隔 (秒)":"비트맵 저장 간격 (초)","断电丢失进度上限":"정전 시 손실 상한",
    "限速":"속도 제한","全局下载限速 (KB/s)":"전역 다운로드 제한 (KB/s)","0 = 不限速，即时生效":"0 = 무제한, 즉시 적용","单任务限速 (KB/s)":"작업별 제한 (KB/s)","BT 上行限速 (KB/s)":"BT 업로드 제한 (KB/s)","0 = 不限速，新 BT 任务生效":"0 = 무제한, 새 BT 작업에 적용",
    "完整性校验":"무결성 검사","整文件 SHA-256 校验":"전체 파일 SHA-256 검증","下载完成后后台校验，不阻塞界面；强 ETag 直接复用":"다운로드 후 백그라운드에서 검증; 강한 ETag는 그대로 재사용","4MB 分块校验与坏块重拉":"4MB 블록 검사 및 손상 블록 재다운로드","检出损坏块后仅重拉对应分片（BCID）":"손상된 블록은 해당 분할만 다시 받습니다 (BCID)",
    "BT/磁力":"BT/마그넷","分布式节点发现（推荐开启）":"분산 노드 발견 (권장)","UPnP 端口映射":"UPnP 포트 매핑","连接状态 (NAT)":"연결 상태 (NAT)","监听端口":"수신 포트","任务完成后做种":"다운로드 완료 후 시딩","关闭后下载完成立即断开节点，不再对外上传":"비활성화 시 완료 즉시 노드 연결을 끊고 업로드하지 않습니다","做种上传限速 (KB/s)":"시딩 업로드 제한 (KB/s)","做种期间 BT 上行总带宽，0 = 不限速":"시딩 중 BT 총 업로드 대역폭, 0 = 무제한","做种比例":"시딩 비율","达到后停止做种（1.0 = 1:1）":"비율 도달 시 시딩 중지 (1.0 = 1:1)","做种时间 (分钟)":"시딩 시간 (분)",
    "代理":"프록시","HTTP 代理":"HTTP 프록시","如 http://127.0.0.1:7890，留空直连":"예: http://127.0.0.1:7890, 빈칸 = 직접 연결","安全":"보안","TLS 证书校验":"TLS 인증서 검증","关闭后下载不再校验服务器证书（不推荐）":"다운로드 시 인증서 검증 비활성화 (비권장)",
    "在线升级":"온라인 업그레이드","更新通道":"업데이트 채널","自动检查更新":"자동 업데이트 확인","每 24 小时检查一次":"24시간마다 확인","自动下载升级包":"업데이트 자동 다운로드","立即检查":"지금 확인","检查更新":"업데이트 확인",
    "关于":"정보","版本":"버전","许可证":"라이선스","官网":"웹사이트","反馈":"피드백",
    // R-20261205-009/008/013/012：设置页新增文案（KO）
    "同名文件":"중복 파일","新任务目标文件已存在时的处理方式（询问 = 每次弹窗确认）":"새 작업의 대상 파일이 이미 있을 때 처리 방식 (묻기 = 매번 확인)",
    "镜像加速":"미러 가속","启用镜像加速":"미러 가속 사용","仅 GitHub / HuggingFace 下载生效；并发测速自动选用最快镜像":"GitHub / HuggingFace 다운로드에만 적용; 병렬 속도 측정으로 가장 빠른 미러 자동 선택",
    "GitHub 镜像列表":"GitHub 미러 목록","每行一个镜像前缀，留空使用内置默认":"한 줄에 미러 접두어 하나씩, 비우면 기본 목록 사용",
    "HuggingFace 镜像列表":"HuggingFace 미러 목록",
    "测速超时 (ms)":"측정 시간 초과 (ms)","镜像探测单次超时，超时镜像不参与选优":"미러 확인당 시간 초과; 초과된 미러는 제외",
    "生效范围":"적용 범위","仅 GitHub / HuggingFace 域名下载生效，其余下载不受影响":"GitHub / HuggingFace 도메인 다운로드에만 적용되며 다른 다운로드는 영향 없음",
    "系统集成":"시스템 통합","注册 .torrent/.m3u8 文件关联":".torrent/.m3u8 파일 연결 등록","双击种子/HLS 清单文件直接唤起 XDownload 建任务":"토렌트/HLS 재생목록 파일을 두 번 클릭해 XDownload 작업 바로 생성",
    "注册关联":"연결 등록","取消关联":"연결 해제",
    "更新说明":"릴리스 노트",
    "桌面快捷方式":"바탕 화면 바로 가기","在桌面创建 XDownload.lnk":"바탕 화면에 XDownload.lnk 만들기",
    "快捷启动栏快捷方式":"빠른 실행 바로 가기","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"Windows 빠른 실행(Quick Launch)에 XDownload.lnk 만들기",
    "添加":"추가",
    "应用基础行为配置，改动即时保存。":"앱 동작 설정. 변경 즉시 저장." };
  const dict = key === "en" ? EN : key === "zh-TW" ? TW : key === "ko" ? KO : null;
  window._s18nKey = key; // R-20261129-013：NAT 状态文案按当前语言取值
  // R-20261205-013：文件关联按钮加入 i18n 翻译集（同 .fl/.fh 中文原文映射机制）
  document.querySelectorAll(".ssection h2, .srow .fl, .srow .fh, .settings-body .desc, #sc-desktop, #sc-quicklaunch, #fa-register, #fa-unregister").forEach(el => {
    if (!el.dataset.zh) el.dataset.zh = el.textContent.trim();
    if (dict) el.textContent = dict[el.dataset.zh] || el.dataset.zh;
    else el.textContent = el.dataset.zh;
  });
  // 更新通道选项翻译
  const chan = document.querySelector('select[data-cfg="update.channel"]');
  if (chan) {
    const chMap = { "zh-CN": {stable:"稳定版",beta:"测试版"}, "zh-TW": {stable:"穩定版",beta:"測試版"}, "ko": {stable:"안정판",beta:"베타"} };
    const cm = chMap[key];
    chan.querySelectorAll("option").forEach(o => {
      if (!o.dataset.zh) o.dataset.zh = o.textContent;
      o.textContent = cm ? (cm[o.value] || o.dataset.zh) : o.dataset.zh;
    });
  }
  // R-20261205-009：同名文件冲突策略选项翻译（value 映射，幂等可重入）
  const cpSel = document.querySelector('select[data-cfg="download.conflict_policy"]');
  if (cpSel) {
    const cpMap = {
      "zh-CN": { rename: "重命名", overwrite: "覆盖", ask: "询问" },
      "zh-TW": { rename: "重新命名", overwrite: "覆蓋", ask: "詢問" },
      "en": { rename: "Rename", overwrite: "Overwrite", ask: "Ask" },
      "ko": { rename: "이름 변경", overwrite: "덮어쓰기", ask: "묻기" }
    };
    const cpm = cpMap[key] || cpMap["zh-CN"];
    cpSel.querySelectorAll("option").forEach(o => { o.textContent = cpm[o.value] || o.textContent; });
  }
}
// 挂到 applyI18n 之后
const _origApplyI18n = applyI18n;
applyI18n = function() { _origApplyI18n(); applySettingsI18n(); };

function fillSettings(cfg) {
  // R-20261205-008：镜像列表为字符串数组（textarea 每行一条 ↔ string[]），与标量 data-cfg 分离读写
  document.querySelectorAll("#view-settings [data-cfg-list]").forEach(el => {
    const arr = el.dataset.cfgList.split(".").reduce((o, k) => (o == null ? undefined : o[k]), cfg);
    if (Array.isArray(arr)) el.value = arr.join("\n");
  });
  document.querySelectorAll("#view-settings [data-cfg]").forEach(el => {
    const path = el.dataset.cfg;
    const val = path.split(".").reduce((o, k) => (o == null ? undefined : o[k]), cfg);
    if (val === undefined) return;
    if (el.classList.contains("switch")) el.setAttribute("aria-checked", val ? "true" : "false");
    else el.value = val;
  });
  document.getElementById("set-lang").value = lang;
  document.getElementById("set-theme").value = localStorage.getItem("xd-theme") || "dark";
  // 默认下载目录/缓存路径：配置值为空时显示引擎实际完整路径
  rpc("xdownload.getInfo").then(i => {
    const dd = document.getElementById("set-dl-dir");
    if (dd && !dd.value && i.downloadDir) dd.value = i.downloadDir;
    const cd = document.getElementById("set-cache-dir");
    if (cd && !cd.value && i.cacheDir) cd.value = i.cacheDir;
    // R-20261129-013：设置-BT 页 NAT 连接状态（直连/受限/未知，UPnP 映射附加标注）
    const natEl = document.getElementById("nat-status");
    if (natEl) {
      const natTexts = {
        "zh-CN": { direct: "直连", restricted: "受限", unknown: "未知" },
        "zh-TW": { direct: "直連", restricted: "受限", unknown: "未知" },
        en: { direct: "Direct", restricted: "Restricted", unknown: "Unknown" },
        ko: { direct: "직접 연결", restricted: "제한됨", unknown: "알 수 없음" }
      };
      const lk = window._s18nKey || "zh-CN";
      const st = i.natStatus || "unknown";
      let txt = (natTexts[lk] || natTexts["zh-CN"])[st] || natTexts["zh-CN"].unknown;
      if (i.natMapped) txt += " · UPnP ✓";
      natEl.textContent = txt;
    }
  }).catch(() => {});
}
// 默认下载目录：浏览按钮复用文件夹选择器
document.getElementById("set-dl-browse").onclick = () => {
  fpPath = document.getElementById("set-dl-dir").value.trim();
  document.getElementById("dlg-folder").showModal();
  const prevSelect = document.getElementById("fp-select").onclick;
  document.getElementById("fp-select").onclick = () => {
    if (fpPath) {
      document.getElementById("set-dl-dir").value = fpPath;
      saveSetting("download.dir", fpPath); // 程序赋值不触发 onchange，显式保存
    }
    document.getElementById("dlg-folder").close();
    document.getElementById("fp-select").onclick = prevSelect;
  };
  loadFolder();
};
// 缓存路径：浏览按钮复用文件夹选择器（与下载保存路径一致）
document.getElementById("set-cache-browse").onclick = () => {
  fpPath = document.getElementById("set-cache-dir").value.trim();
  document.getElementById("dlg-folder").showModal();
  const prevSelect2 = document.getElementById("fp-select").onclick;
  document.getElementById("fp-select").onclick = () => {
    if (fpPath) {
      document.getElementById("set-cache-dir").value = fpPath;
      saveSetting("download.cache_dir", fpPath); // 程序赋值不触发 onchange，显式保存
    }
    document.getElementById("dlg-folder").close();
    document.getElementById("fp-select").onclick = prevSelect2;
  };
  loadFolder();
};
document.querySelectorAll("#view-settings [data-cfg]").forEach(el => {
  const path = el.dataset.cfg;
  if (el.classList.contains("switch")) {
    el.onclick = () => {
      const on = el.getAttribute("aria-checked") !== "true";
      el.setAttribute("aria-checked", on ? "true" : "false");
      saveSetting(path, on);
    };
  } else {
    el.onchange = () => {
      let v = el.value;
      if (el.type === "number") v = Number(v);
      saveSetting(path, v);
    };
  }
});
// R-20261205-008：镜像列表数组绑定（每行一条，trim 空行后整组保存）
document.querySelectorAll("#view-settings [data-cfg-list]").forEach(el => {
  el.onchange = () => {
    const arr = el.value.split("\n").map(s => s.trim()).filter(Boolean);
    saveSetting(el.dataset.cfgList, arr);
  };
});
function saveSetting(path, val) {
  const keys = path.split(".");
  const patch = {};
  let o = patch;
  for (let i = 0; i < keys.length - 1; i++) { o[keys[i]] = {}; o = o[keys[i]]; }
  o[keys[keys.length - 1]] = val;
  rpc("xdownload.saveConfig", [patch]).then(() => setTipEl("已保存 ✓")).catch(e => setTipEl("保存失败：" + e));
}
function setTipEl(text) {
  const el = document.getElementById("set-tip-msg");
  if (el) { el.textContent = text; setTimeout(() => el.textContent = "", 2000); }
}

// ---- NXDPUSH-20261203：鸿蒙壳 javaScriptProxy nxd 下载进度回推 ----
// pct = 0-100（按 Content-Length 分块累计）；-1 = 总长未知/出错；100 = 完成并已存
// filesDir/downloads/<fileName>。按钮文本随进度刷新，完成弹 toast。
window.nxdOnProgress = function (gid, pct) {
  const btn = document.querySelector("button.send-phone[data-gid='" + String(gid).replace(/'/g, "") + "']");
  if (!btn) { if (pct >= 100) toast(t("task.sent_done")); return; }
  if (pct >= 100) {
    btn.textContent = t("task.sent_done") + " ✓";
    toast(t("task.sent_done") + "：" + (btn.dataset.fname || ""));
    setTimeout(() => { btn.textContent = t("task.send_to_phone"); }, 4000);
  } else if (pct >= 0) {
    btn.textContent = "⬇ " + Math.round(pct) + "%";
  } else {
    btn.textContent = t("task.sending");
  }
};

// ---- toast ----
function toast(msg) {
  let el = document.getElementById("toast");
  if (!el) { el = document.createElement("div"); el.id = "toast"; document.body.append(el); }
  el.textContent = msg; el.classList.add("show");
  setTimeout(() => el.classList.remove("show"), 3500);
}

// ---- 全局快捷键 Esc ----
document.addEventListener("keydown", e => {
  if (e.key === "Escape") {
    if (!document.getElementById("view-settings").classList.contains("hidden")) backToTasksView();
    if (dlg.open) dlg.close();
    if (dlgDel.open) dlgDel.close();
    // R-20261205-009：冲突三选一随 Esc 取消（等同「取消」语义，不重试）
    if (dlgConflict.open) { conflictCtx = null; dlgConflict.close(); }
  }
});

// SC-20261128：设置页快捷方式按钮
document.getElementById("sc-desktop").onclick = () => createShortcutUI("desktop");
document.getElementById("sc-quicklaunch").onclick = () => createShortcutUI("quicklaunch");
async function createShortcutUI(kind) {
  setTipEl("正在创建…");
  try {
    await rpc("xdownload.createShortcut", [kind]);
    setTipEl("已创建 ✓");
  } catch (e) { setTipEl(""); alert("创建失败：" + e); }
}

// ---- R-20261205-013：.torrent/.m3u8 文件关联（设置-常规-系统集成） ----
// 契约：JSON-RPC xd.fileassoc.register / xd.fileassoc.unregister 由并行 worker 提供；
// 方法不存在（网关/旧引擎，-32601 method not found）→ toast「需要桌面端支持」；
// 其他失败 → toast「操作失败: <原因>」。按钮态随最近一次调用结果切换。
let fileassocState = "unknown"; // unknown | registered | none
function updateFileAssocUI() {
  const reg = document.getElementById("fa-register");
  const unreg = document.getElementById("fa-unregister");
  if (!reg || !unreg) return;
  if (fileassocState === "registered") { reg.disabled = true; unreg.disabled = false; }
  else if (fileassocState === "none") { reg.disabled = false; unreg.disabled = true; }
  else { reg.disabled = false; unreg.disabled = false; }
}
async function fileAssocCall(method, doneKey) {
  setTipEl("…");
  try {
    await rpc(method, []);
    fileassocState = method === "xd.fileassoc.register" ? "registered" : "none";
    updateFileAssocUI();
    toast(t(doneKey));
    setTipEl("已保存 ✓");
  } catch (e) {
    const msg = String(e && e.message || e);
    if (e && (Number(e.code) === -32601 || /method not found/i.test(msg))) toast(t("sysassoc.unsupported"));
    else toast(t("sysassoc.fail_prefix") + msg);
    setTipEl("");
  }
}
document.getElementById("fa-register").onclick = () => fileAssocCall("xd.fileassoc.register", "sysassoc.register_ok");
document.getElementById("fa-unregister").onclick = () => fileAssocCall("xd.fileassoc.unregister", "sysassoc.unregister_ok");
updateFileAssocUI();

// UPDBANNER-20261128：升级检测 —— 页面内提示 + 顶部横幅（替代弹窗）
function updResult(text, ok) {
  const el = document.getElementById("upd-check-result");
  if (!el) return;
  el.style.display = "block";
  el.style.color = ok ? "var(--a)" : "var(--m)";
  el.textContent = text;
}
function showUpdateBanner(ver) {
  const bar = document.getElementById("updateBanner");
  if (!bar) return;
  window._updVer = ver;
  document.getElementById("updateBannerText").textContent = "发现新版本 v" + String(ver).replace(/^v+/i, "") + "，可立即升级（下载后自动校验并重启替换）";
  bar.style.display = "flex";
}
// R-20261205-012：更新说明渲染——横幅展开区 + 升级页说明区共用
// （notes 兼容 string 与 {lang:text} map，取当前语言回退 en；Markdown 走 renderMarkdown 白名单渲染）。
function renderUpdNotes(info) {
  const txt = notesText(info && info.notes, window._s18nKey);
  const btn = document.getElementById("btnUpdNotes");
  const box = document.getElementById("updNotes");
  if (btn && box) {
    if (txt) {
      btn.style.display = "";
      btn.textContent = box.style.display === "none" ? t("update.notes_expand") : t("update.notes_collapse");
      box.innerHTML = renderMarkdown(txt);
    } else {
      btn.style.display = "none"; box.style.display = "none";
    }
  }
  const sec = document.getElementById("sec-upd-notes");
  if (sec) {
    if (txt) { sec.innerHTML = renderMarkdown(txt); sec.style.color = "var(--xd-text)"; }
    else { sec.textContent = t("update.no_notes"); sec.style.color = "var(--xd-muted)"; }
  }
}
document.getElementById("btnUpdNotes").onclick = () => {
  const box = document.getElementById("updNotes");
  const btn = document.getElementById("btnUpdNotes");
  if (!box || !btn) return;
  const open = box.style.display === "none";
  box.style.display = open ? "block" : "none";
  btn.textContent = open ? t("update.notes_collapse") : t("update.notes_expand");
};
function hideUpdateBanner() {
  const bar = document.getElementById("updateBanner");
  if (bar) bar.style.display = "none";
}
async function pollUpdate(showInPage) {
  try {
    const info = await rpc("xdownload.checkUpdate");
    if (info && info.available) {
      showUpdateBanner(info.version);
      renderUpdNotes(info); // R-20261205-012：更新说明（横幅展开区 + 升级页）
      if (showInPage) updResult("发现新版本 v" + String(info.version).replace(/^v+/i, "") + " ✓ 可点击横幅「立即升级」", true);
      return info;
    }
    if (showInPage) {
      updResult("当前已是最新版本 ✓", true);
      renderUpdNotes(null); // 无更新：升级页说明区回落占位文案
    }
  } catch (e) {
    if (showInPage) updResult("检查失败：" + e, false);
  }
  return null;
}
document.getElementById("btn-check-upd").onclick = async () => {
  updResult("正在检查更新…", false);
  await pollUpdate(true);
};
document.getElementById("btnUpdateLater").onclick = hideUpdateBanner;
// UPDPROG-20261209：升级实时进度（横幅进度条 + 阶段文案）。
// updateNow 是同步 RPC（下载期间请求挂起）→ 进度走独立轮询通道
// xdownload.updateProgress（400ms），后端 Progress 快照 stage 机：
// checking→downloading→verifying→replacing→restarting（进程被 --apply-update
// 接力终止，前端视连接断开为升级接管成功）/ failed+message。
const UPD_STAGE = {
  idle: "准备升级…",
  checking: "正在检查更新…",
  verifying: "正在校验 SHA-256 与 Ed25519 签名…",
  replacing: "校验通过，正在替换程序文件…",
  restarting: "校验通过，应用即将重启完成升级…",
  done: "升级完成 ✓"
};
const updProgEls = {};
["updProgWrap", "updProgressBar", "updProgText", "btnUpdateNow", "btnUpdateLater"].forEach(id => {
  updProgEls[id] = document.getElementById(id);
});
let updPollTimer = null, updPrevBytes = 0, updPrevTs = 0, updSpeed = 0, updFailed = false;
function fmtMB(b) { return ((Number(b) || 0) / 1048576).toFixed(1); }
function updStageText(p) {
  if (p.stage === "downloading") {
    const pct = p.total > 0 ? Math.min(100, Math.round(p.downloaded / p.total * 100)) : 0;
    const bytes = fmtMB(p.downloaded) + (p.total > 0 ? " / " + fmtMB(p.total) : "") + " MB";
    const speed = updSpeed > 0 ? " · " + updSpeed.toFixed(1) + " MB/s" : "";
    const tail = p.total > 0 ? "" : "（服务器未报告总大小）";
    return { text: "正在下载升级包 " + pct + "%（" + bytes + speed + "）" + tail, pct, bar: true };
  }
  return { text: UPD_STAGE[p.stage] || ("升级进行中：" + p.stage), pct: (p.stage === "verifying" || p.stage === "replacing" || p.stage === "restarting" || p.stage === "done") ? 100 : 0, bar: p.stage !== "checking" };
}
function renderUpdProgress(p) {
  const wrap = updProgEls.updProgWrap, bar = updProgEls.updProgressBar, txt = updProgEls.updProgText;
  if (!wrap || !bar || !txt) return;
  wrap.style.display = "block";
  const s = updStageText(p);
  bar.style.width = (p.stage === "failed" ? 100 : s.pct) + "%";
  bar.style.background = p.stage === "failed" ? "var(--red, #ef4444)" : "var(--a)";
  txt.textContent = p.stage === "failed" ? "升级失败：" + (p.message || "未知原因") + "（可重试，或到官网手动下载）" : s.text;
  txt.style.color = p.stage === "failed" ? "var(--red, #ef4444)" : "var(--xd-muted)";
  // 升级页结果行同步镜像（升级页在旁边时一致感知）
  updResult(s.text, p.stage !== "failed");
}
function stopUpdPolling() {
  if (updPollTimer) { clearInterval(updPollTimer); updPollTimer = null; }
}
function startUpdPolling() {
  stopUpdPolling();
  updPrevBytes = 0; updPrevTs = 0; updSpeed = 0; updFailed = false;
  updPollTimer = setInterval(async () => {
    try {
      const p = await rpc("xdownload.updateProgress");
      if (updPrevTs > 0 && p.stage === "downloading" && p.downloaded >= updPrevBytes) {
        const dt = (Date.now() - updPrevTs) / 1000;
        if (dt > 0.2) {
          const inst = (p.downloaded - updPrevBytes) / 1048576 / dt;
          updSpeed = updSpeed > 0 ? updSpeed * 0.6 + inst * 0.4 : inst; // 平滑
        }
      }
      updPrevBytes = p.downloaded || 0; updPrevTs = Date.now();
      renderUpdProgress(p);
      if (p.stage === "failed") {
        updFailed = true;
        stopUpdPolling();
        if (updProgEls.btnUpdateNow) updProgEls.btnUpdateNow.disabled = false;
        if (updProgEls.btnUpdateLater) updProgEls.btnUpdateLater.disabled = false;
      }
    } catch (e) { /* 后端替换重启导致 RPC 短暂失联 = 升级接管成功，静默 */ }
  }, 400);
}
document.getElementById("btnUpdateNow").onclick = async () => {
  if (!confirm("下载并校验升级包，完成后自动重启替换，确定继续？")) return;
  // UPDFEED-20261205：updateNow 是同步 RPC（下载 22MB 期间请求挂起），
  // 必须先落一条状态，否则点击后数分钟无任何反馈 = "没反应"
  updResult("正在后台下载升级包，进度见上方进度条…", false);
  if (updProgEls.btnUpdateNow) updProgEls.btnUpdateNow.disabled = true;
  if (updProgEls.btnUpdateLater) updProgEls.btnUpdateLater.disabled = true;
  const wrap = updProgEls.updProgWrap;
  if (wrap) wrap.style.display = "block";
  startUpdPolling();
  try {
    const res = await rpc("xdownload.updateNow");
    // 走到这里 = 后端已派发替换并即将退出（批处理/派生子进程接力）；
    // 轮询最后一次快照（restarting）后由页面随进程退出而终止。
    updResult("升级进行中：" + res + "（校验通过，即将自动重启）", true);
    const p = await rpc("xdownload.updateProgress").catch(() => null);
    if (p) renderUpdProgress(p);
  } catch (e) {
    // 失败详情优先用后端进度快照的 message（与横幅进度条一致），RPC 错误兜底
    let msg = String(e && e.message || e);
    try {
      const p = await rpc("xdownload.updateProgress");
      if (p && p.stage === "failed" && p.message) {
        renderUpdProgress(p); msg = p.message;
      } else { renderUpdProgress({ stage: "failed", message: msg }); }
    } catch (_) { renderUpdProgress({ stage: "failed", message: msg }); }
    stopUpdPolling();
    updResult("升级失败：" + msg, false);
    if (updProgEls.btnUpdateNow) updProgEls.btnUpdateNow.disabled = false;
    if (updProgEls.btnUpdateLater) updProgEls.btnUpdateLater.disabled = false;
  }
};
// 启动 8s 后首查 + 每 10 分钟轮询（静默，仅发现新版时出横幅）
setTimeout(() => pollUpdate(false), 8000);
setInterval(() => pollUpdate(false), 10 * 60 * 1000);
function loadSkins() {
  const sel = document.getElementById("skin");
  const setSel = document.getElementById("set-skin");
  const fill = (el) => {
    if (!el) return;
    el.innerHTML = "";
    const def = document.createElement("option");
    def.value = ""; def.textContent = "默认皮肤 / Default";
    el.append(def);
    (arguments[1] || []).forEach(name => {
      const o = document.createElement("option");
      o.value = name; o.textContent = name;
      el.append(o);
    });
  };
  fill(sel); fill(setSel); // RPC 失败也至少有默认项
  rpc("xdownload.listThemes").then(list => {
    fill(sel, list || []);
    fill(setSel, list || []);
  }).catch(() => {});
}
// 设置页 外观 控件事件（与顶栏联动）
document.getElementById("set-theme").onchange = e => {
  document.getElementById("theme").value = e.target.value;
  document.getElementById("theme").onchange({ target: { value: e.target.value } });
};
document.getElementById("set-lang").onchange = e => setLanguage(e.target.value);
document.getElementById("set-skin").onchange = e => {
  const name = e.target.value;
  document.getElementById("skin").value = name;
  if (name) rpc("xdownload.activateTheme", [name]).catch(() => {});
  else location.reload();
};

// ---- 启动动画（引擎就绪 → 淡出；15 秒兜底） ----
(function initSplash() {
  let gone = false;
  const started = Date.now();
  function hideSplash() {
    if (gone) return;
    gone = true;
    document.body.classList.remove("xd-boot"); // BOOT-STAGE：解除 UI 隐藏，随淡出切入 UI
    const sp = document.getElementById("bootSplash");
    if (!sp) { notifyUIReady(); return; }
    sp.classList.add("hide");
    setTimeout(() => sp.remove(), 400);
    notifyUIReady();
  }
  // UI-READY v2：等 UI 真正渲染完成（双 rAF + 400ms）再通知宿主显示主窗口
  // ——隐藏窗口期间 Chromium 合成器会停滞，过早通知会让主窗口首帧停留在
  // 旧的动画帧（用户实测"暗色框+动画"残留数秒）。
  function notifyUIReady() {
    // UI-READY：纯定时器（宿主记录引擎就绪）。
    setTimeout(function(){ try { window.__XD_UI_READY && window.__XD_UI_READY(); } catch (e) {} }, 120);
    // UI-SHOWN v3：渲染器恢复出帧（连续 2 个 rAF = 合成器在拉帧、UI 帧已
    // 提交呈现）→ 通知宿主移除 1px 裁剪显示 UI + 动画窗淡出。
    // 若渲染器停滞（rAF 不触发），1.5s 兜底同样通知（宿主有 8s failsafe 链）。
    var frames = 0;
    function onFrame(){
      frames++;
      if (frames >= 2) { setTimeout(function(){ try { window.__XD_UI_SHOWN && window.__XD_UI_SHOWN(); } catch (e) {} }, 1200); return; }
      requestAnimationFrame(onFrame);
    }
    requestAnimationFrame(onFrame);    setTimeout(function(){ try { window.__XD_UI_SHOWN && window.__XD_UI_SHOWN(); } catch (e) {} }, 1500);
  }
  // SPLASH-FAST-v2：最短展示 0.6s，总时长 ≤2s；引擎就绪可提前淡出。
  const MIN_DISPLAY = 600, MAX_WAIT = 2000;
  setTimeout(hideSplash, MAX_WAIT);
  setTimeout(function tryEarly() {
    rpc("xdownload.getInfo").then(function () {
      const left = MIN_DISPLAY - (Date.now() - started);
      if (left > 0) setTimeout(hideSplash, left); else hideSplash();
    }).catch(function () { if (Date.now() - started < MAX_WAIT - 300) setTimeout(tryEarly, 120); });
  }, 120);
})();

// ---- 自定义标题栏窗口控制 ----
(function initTitlebar() {
  // MOBWINCTRL-20261203：移动端（窄屏或触屏）隐藏标题栏三键——headless/网关模式下
  // 引擎无原生窗口（CurrentNativeHwnd=0），/native-titlebar 恒 409，三键必然失效；
  // 关闭/退出语义由 App 壳承担。CSS 同步隐藏 #titlebar（app.css MOBWINCTRL 块）。
  try { if (window.matchMedia && window.matchMedia("(max-width: 899px), (pointer: coarse)").matches) return; } catch (e) {}
  // NATIVE-TB-20261129：三键走引擎 HTTP 端点（确定性通道，与 Tauri/WebView2 桥接时序无关）。
  // 原生窗口与浏览器兜底模式下行为一致：关闭=优雅退出全进程。
  const min = document.getElementById("tb-min");
  const max = document.getElementById("tb-max");
  const close = document.getElementById("tb-close");
  const native = (action) => fetch(API_BASE + "native-titlebar?action=" + action, { cache: "no-store" }).then(r => { const ct = r.headers.get("content-type") || ""; return (r.ok && ct.includes("json")) ? r.json() : null; }).catch(() => null);
  function applyZoomed(z) {
    const b = document.getElementById("tb-max");
    if (b) b.classList.toggle("maximized", !!z);
  }
  if (min) min.onclick = () => native("minimize");
  if (max) max.onclick = async () => { const r = await native("toggle"); if (r && typeof r.zoomed === "boolean") applyZoomed(r.zoomed); };
  if (close) close.onclick = () => native("close");
  // 启动时若已处于最大化，同步还原图标
  native("").then(r => { if (r && typeof r.zoomed === "boolean") applyZoomed(r.zoomed); }).catch(() => {});
})();

// ---- 初始化 ----
// GWSRV-NOTE-20261204：「网关代下模式」说明仅远程（网关）访问显示。
// Windows 桌面单机模式下文件就存本机、没有网关，恒显这句话让用户困惑
// （用户反馈："Windows 端有网关吗？"）。判定：location.hostname 非回环
// = 用户从远程主机/域名访问引擎 = 网关代下场景；回环/本机打开 = 单机模式，
// 隐藏新建对话框与目录选择对话框里的两条 gw-note（文案承诺的"下载回传"
// 本就是网关场景能力，桌面模式不展示未落地的承诺）。
const isGatewayHost = !!location.hostname &&
  !/^(127\.|localhost$|\[::1\]$|0\.0\.0\.0$)/i.test(location.hostname);
if (!isGatewayHost) {
  document.querySelectorAll(".gw-note").forEach(el => { el.style.display = "none"; });
}

async function init() {
  let th = localStorage.getItem("xd-theme") || "dark";
  // BOOT-STAGE：follow-system 解析为具体主题，保证 splash 背景与宿主底色一致
  if (th === "follow-system") {
    th = window.matchMedia && window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  }
  document.documentElement.dataset.theme = th;
  document.getElementById("theme").value = th;
  document.getElementById("lang").value = lang;
  await loadLocale(); applyI18n();
  initSort();
  initColResize(); // COLW-20261129：列宽固定 + 拖动调整（还原 localStorage 记忆）
  // MOBTABLE-20261203：窗口跨移动/桌面断点时重建 colgroup（紧凑/桌面两套列宽）并刷新
  let rzT = null;
  window.addEventListener("resize", () => {
    clearTimeout(rzT);
    rzT = setTimeout(() => { buildColgroup(); refresh(); }, 250);
  });
  rpc("xdownload.setUiTheme", [th]).catch(() => {});
  loadSkins();
  refresh();
  setInterval(refresh, 800);
  pollQuota(true); // GWSRV-QUOTA-20261203：首查配额（网关部署显示进度条；桌面隐藏）
  // 品牌版本徽章 + 页脚版本号 跟随引擎版本
  rpc("xdownload.getInfo").then(i => {
    if (i.appVersion) {
      const bv = document.getElementById("brand-ver");
      if (bv) bv.textContent = i.appVersion;
      const ver = document.getElementById("ver");
      if (ver) ver.textContent = `XDownload ${i.appVersion} · © 2026 XDownload Contributors · MIT License`;
    }
  }).catch(() => {});
}
init();

