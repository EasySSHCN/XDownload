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
  // FB-I18N-20261210：意见反馈对话框（桌面与手机端「我的 → 意见反馈」共用）——此前全部硬编码中文
  "fb.title": "提交反馈", "fb.type_label": "反馈类型", "fb.type_feature": "功能建议", "fb.type_bug": "问题反馈", "fb.type_usage": "使用咨询", "fb.type_other": "其他",
  "fb.contact_label": "联系方式（选填，便于回访邮箱/QQ/微信）", "fb.contact_ph": "选填", "fb.body_label": "反馈内容（5-2000 字）",
  "fb.body_ph": "请描述您的建议或遇到的问题；若为问题，欢迎附上复现步骤", "fb.count": "⏱ 计算字数", "fb.submit": "提交反馈",
  "fb.note": "反馈将加密上传至官网(xdownload.cn)；内测期间官网未部署时，反馈暂存本地不丢失。",
  "fb.count_result": "字数：%s", "fb.too_short": "反馈内容至少 5 个字", "fb.too_long": "反馈内容最多 2000 字", "fb.sent": "反馈已提交，感谢支持！", "fb.fail_prefix": "反馈提交失败：",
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
  "task.send_to_phone": "回传到手机", "task.sent_done": "已回传到手机", "task.sending": "回传中…", "skin.default": "默认皮肤", "fp.dir.desktop": "桌面", "fp.dir.documents": "文档", "fp.dir.downloads": "下载", "fp.dir.pictures": "图片", "fp.dir.music": "音乐", "fp.dir.videos": "视频", "fp.dir.thispc": "此电脑",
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
  //      （用户 1.3.5 版红框复现的真正根因，CSS 全宽链路无罪）。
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
  // MOBUI-20261210：手机布局层分流——移动断点走卡片流 M.renderTasks；下方桌面表格渲染路径原样不动
  if (M.isMobileUI()) { M.renderTasks(tasks); return; }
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
    tr.oncontextmenu = e => { e.preventDefault(); showCtx(e, tr.dataset.fullPath, tr.dataset.gid); };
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
let ctxGid = "";
function showCtx(e, fullPath, gid) {
  ctxPath = fullPath;
  ctxGid = gid || "";
  // 编辑入口只对有 gid 的任务行有意义
  const ed = ctx.querySelector('.ctx-item[data-act="edit"]');
  if (ed) ed.hidden = !ctxGid;
  ctx.style.left = e.clientX + "px"; ctx.style.top = e.clientY + "px"; ctx.hidden = false;
}
document.addEventListener("click", () => ctx.hidden = true);
ctx.addEventListener("click", e => {
  const act = e.target.dataset.act; ctx.hidden = true;
  if (act === "edit") { if (ctxGid) openEditDialog(ctxGid); return; }
  if (!act || !ctxPath) return;
  const openArgs = act === "open-dir" ? [ctxPath, { mode: "dir" }] : [ctxPath];
  rpc("xdownload.openPath", openArgs).catch(e => alert("打开失败：" + e));
});

// ---- 桌面任务编辑（R-20261205-017 / REVIEW-FIX-20261211）：右键「编辑任务」 ----
const dlgEdit = document.getElementById("dlg-edit");
let editGid = "";
function openEditDialog(gid) {
  if (!dlgEdit || !gid) return;
  editGid = gid;
  const fill = d => {
    const det = d || {};
    if (det.isBT) { toast(t("task.edit.bt_unsupported")); return; }
    document.getElementById("edit-urls").value = (det.uris && det.uris[0]) || "";
    document.getElementById("edit-header").value = "";
    document.getElementById("edit-proxy").value = det.proxy || "";
    document.getElementById("edit-proxy-clear").checked = false;
    if (!dlgEdit.open) dlgEdit.showModal();
  };
  Promise.resolve(rpc("xdownload.getTaskDetail", [gid])).then(fill, () => fill(null));
}
document.getElementById("edit-cancel").onclick = () => dlgEdit.close();
document.getElementById("edit-save").onclick = () => {
  const urls = document.getElementById("edit-urls").value.split(/\r?\n/).map(s => s.trim()).filter(Boolean);
  const htxt = document.getElementById("edit-header").value.trim();
  const proxy = document.getElementById("edit-proxy").value.trim();
  const clear = document.getElementById("edit-proxy-clear").checked;
  const payload = { gid: editGid };
  if (urls.length) payload.urls = urls;
  if (htxt) {
    const h = {};
    htxt.split(/\r?\n/).forEach(line => { const i = line.indexOf(":"); if (i > 0) { const k = line.slice(0, i).trim(); if (k) h[k] = line.slice(i + 1).trim(); } });
    if (Object.keys(h).length) payload.header = h;
  }
  if (clear) payload.proxy = ""; else if (proxy) payload.proxy = proxy;
  rpc("xdownload.updateTask", [payload]).then(() => {
    dlgEdit.close(); toast(t("task.edit.ok")); refresh();
  }, e => alert(t("task.edit.fail") + ((e && e.message) || e)));
};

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

// MOBUI-FIX-20261210（D5）：网页端目录选择器里引擎返回的中文文件夹名按当前语言映射（仅显示，path 不变）
function fpDirName(name) {
  const map = {
    "桌面": "fp.dir.desktop", "Desktop": "fp.dir.desktop",
    "我的文档": "fp.dir.documents", "文档": "fp.dir.documents", "Documents": "fp.dir.documents",
    "下载": "fp.dir.downloads", "Downloads": "fp.dir.downloads",
    "图片": "fp.dir.pictures", "Pictures": "fp.dir.pictures",
    "音乐": "fp.dir.music", "Music": "fp.dir.music",
    "视频": "fp.dir.videos", "Videos": "fp.dir.videos",
    "此电脑": "fp.dir.thispc", "This PC": "fp.dir.thispc"
  };
  const k = map[name];
  if (!k) return name;
  const v = t(k);
  return (v && v !== k) ? v : name;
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
        row.textContent = "📌 " + fpDirName(q.name);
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
      tr.innerHTML = "<td>📁 " + fpDirName(r.name) + '</td><td style="color:var(--m);font-size:12px;">' + mt + "</td>";
      tr.style.cursor = "pointer";
      tr.onclick = () => { fpPath = fpJoin(fpPath, r.name); loadFolder(); };
      tb.append(tr);
    });
    if (!rows.length) {
      const empty = document.createElement("tr");
      empty.innerHTML = '<td colspan="2" style="padding:12px;color:var(--m);font-size:12px;">' + t("fp.empty") + "</td>";
      tb.append(empty);
    }    tbl.querySelectorAll("th.fp-th").forEach(th => th.onclick = () => {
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
  if (conflictOpt) {
    payload.options = { "xd-conflict": conflictOpt };
    // MOBUI-20261210：后端 xdownload.addUri 实际读取的是顶层 "xd-conflict"（rpc.go addReq.XdConflict），
    // 此前只写在 options 内导致三选一（覆盖/重命名）从未生效；顶层补写一份，options 内旧键保留兼容。
    payload["xd-conflict"] = conflictOpt;
  }
  try {
    const gid = await rpc("xdownload.addUri", [payload]);
    if (gid) { try { localStorage.setItem("addts_" + gid, String(Date.now())); } catch (e) {} }
    dlg.close(); document.getElementById("urls").value = ""; refresh();
    // P1-4：计费网络下新建的任务同样受「仅 WiFi」策略约束（否则新任务照旧跑满流量）。
    if (meteredOn && wifiOnlyOn()) applyWifiOnlyPause();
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
  // MOBUI-20261210：移动端新建 sheet 的「同名冲突时」选择（桌面断点恒为 null = 跟随设置，行为不变）
  // MOBUI-P2-20261211：新增「取消本次添加」项——选中即放弃提交，不建任务
  const cf = M.newConflictOpt();
  if (cf === "cancel") {
    dlg.close();
    document.getElementById("urls").value = "";
    toast(t("m.new.conflict.cancel_done"));
    return;
  }
  await submitAdd(uris, dir, cf);
};

// ---- 意见反馈（EasySSH 同构对话框） ----
const dlgFb = document.getElementById("dlg-fb");
document.getElementById("fbLink").onclick = () => dlgFb.showModal();
document.getElementById("about-fb").onclick = e => { e.preventDefault(); dlgFb.showModal(); };
document.getElementById("fb-cancel").onclick = () => dlgFb.close();
document.getElementById("fb-count").onclick = () => {
  const n = document.getElementById("fb-body").value.replace(/\s/g, "").length;
  document.getElementById("fb-count-r").textContent = t("fb.count_result").replace("%s", n);   // FB-I18N-20261210
};
document.getElementById("fb-submit").onclick = () => {
  const type = document.getElementById("fb-type").value;
  const contact = document.getElementById("fb-contact").value.trim();
  const body = document.getElementById("fb-body").value.trim();
  const n = body.replace(/\s/g, "").length;
  if (n < 5) { alert(t("fb.too_short")); return; }
  if (n > 2000) { alert(t("fb.too_long")); return; }
  rpc("xdownload.sendFeedback", [contact, type, body])
    .then(() => {
      alert(t("fb.sent"));   // FB-I18N-20261210
      document.getElementById("fb-body").value = "";
      document.getElementById("fb-contact").value = "";
      dlgFb.close();
    })
    .catch(e => alert(t("fb.fail_prefix") + e));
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
  refreshYtdlpStatus(true);   // R-20261205-015：并行拉取 yt-dlp 状态，独立于 getConfig 链，失败只改状态行不影响其它设置填充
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
    "更新说明":"Release notes","检查更新后显示新版本更新说明。":"Update notes appear after checking for updates.",
    "桌面快捷方式":"Desktop shortcut","在桌面创建 XDownload.lnk":"Create XDownload.lnk on the desktop",
    "快捷启动栏快捷方式":"Quick Launch shortcut","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"Create XDownload.lnk in the Windows Quick Launch toolbar",
    "添加":"Add",
    "应用基础行为配置，改动即时保存。":"App behavior settings. Changes are saved instantly.",
    // SHARED-I18N-20261210：下载页「路径」分组与路径选择按钮此前仅有中文（手机端克隆页同样暴露），补齐三语言
    "路径":"Paths","下载保存路径":"Download folder","新任务的默认保存位置（重启应用后生效）":"Default save location for new tasks (takes effect after restart)",
    "缓存路径":"Cache folder","续传数据库与 BT 状态存放位置（重启应用后生效）":"Where the resume database and BT state are stored (takes effect after restart)","浏览…":"Browse…",
    // R-20261205-015：视频站解析（yt-dlp）——静态行文案进本词典；状态行/按钮是动态文案，
    // 由 s18n() 以同一词典取译文（含 {version}/{binary} 占位的模板也在词典里）。
    "视频站解析（yt-dlp）":"Video site parsing (yt-dlp)",
    "启用视频站解析":"Enable video site parsing",
    "命中 YouTube/B站等视频站链接时，调用外部 yt-dlp.exe 解析直链/播放列表后再交给分段引擎":"For YouTube/Bilibili and similar video links, call the external yt-dlp.exe to resolve direct links/playlists, then hand them to the segmented engine",
    "格式选择表达式":"Format expression",
    "yt-dlp -f 表达式；b = 最佳单文件":"yt-dlp -f expression; b = best single file",
    "解析播放列表":"Parse playlists",
    "开启后按条数上限（下方可调，1-50）批量入队":"When on, queue up to the item limit below (1-50) in one go",
    "播放列表最多条目数":"Max playlist items",
    "单个链接最多解析条目数，默认 10":"Max items resolved per link; default 10",
    "解析状态":"Parser status",
    "检测中…":"Checking…",
    "下载 yt-dlp.exe":"Download yt-dlp.exe",
    "下载中…":"Downloading…",
    "已开始下载，完成后状态会自动显示":"Download started; the status updates automatically when it finishes",
    "未检测到 yt-dlp（可一键下载到数据目录，或安装后在 PATH 中）":"yt-dlp not found (download it into the data folder, or install it into PATH)",
    "已检测到 yt-dlp {version}：{binary}":"yt-dlp {version} detected: {binary}",
    "状态获取失败":"Failed to get status",
    "下载启动失败：":"Failed to start download: " };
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
    "更新说明":"更新說明","检查更新后显示新版本更新说明。":"檢查更新後顯示新版本更新說明。",
    "桌面快捷方式":"桌面捷徑","在桌面创建 XDownload.lnk":"在桌面建立 XDownload.lnk",
    "快捷启动栏快捷方式":"快捷啟動列捷徑","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"在 Windows 快捷啟動列（Quick Launch）建立 XDownload.lnk",
    "添加":"新增",
    "应用基础行为配置，改动即时保存。":"應用基礎行為配置，改動即時保存。",
    "路径":"路徑","下载保存路径":"下載儲存路徑","新任务的默认保存位置（重启应用后生效）":"新任務的預設儲存位置（重啟應用後生效）",
    "缓存路径":"快取路徑","续传数据库与 BT 状态存放位置（重启应用后生效）":"續傳資料庫與 BT 狀態存放位置（重啟應用後生效）","浏览…":"瀏覽…",
    // R-20261205-015：视频站解析（yt-dlp）——繁体
    "视频站解析（yt-dlp）":"影片站解析（yt-dlp）",
    "启用视频站解析":"啟用影片站解析",
    "命中 YouTube/B站等视频站链接时，调用外部 yt-dlp.exe 解析直链/播放列表后再交给分段引擎":"命中 YouTube/B站等影片站連結時，呼叫外部 yt-dlp.exe 解析直連/播放清單後再交給分段引擎",
    "格式选择表达式":"格式選擇表達式",
    "yt-dlp -f 表达式；b = 最佳单文件":"yt-dlp -f 表達式；b = 最佳單檔",
    "解析播放列表":"解析播放清單",
    "开启后按条数上限（下方可调，1-50）批量入队":"開啟後按條數上限（下方可調，1-50）批次入列",
    "播放列表最多条目数":"播放清單最多條目數",
    "单个链接最多解析条目数，默认 10":"單一連結最多解析條目數，預設 10",
    "解析状态":"解析狀態",
    "检测中…":"偵測中…",
    "下载 yt-dlp.exe":"下載 yt-dlp.exe",
    "下载中…":"下載中…",
    "已开始下载，完成后状态会自动显示":"已開始下載，完成後狀態會自動顯示",
    "未检测到 yt-dlp（可一键下载到数据目录，或安装后在 PATH 中）":"未偵測到 yt-dlp（可一鍵下載到資料目錄，或安裝後放在 PATH 中）",
    "已检测到 yt-dlp {version}：{binary}":"已偵測到 yt-dlp {version}：{binary}",
    "状态获取失败":"狀態取得失敗",
    "下载启动失败：":"下載啟動失敗：" };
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
    "更新说明":"릴리스 노트","检查更新后显示新版本更新说明。":"업데이트 확인 후 새 버전 릴리스 노트가 표시됩니다.",
    "桌面快捷方式":"바탕 화면 바로 가기","在桌面创建 XDownload.lnk":"바탕 화면에 XDownload.lnk 만들기",
    "快捷启动栏快捷方式":"빠른 실행 바로 가기","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"Windows 빠른 실행(Quick Launch)에 XDownload.lnk 만들기",
    "添加":"추가",
    "应用基础行为配置，改动即时保存。":"앱 동작 설정. 변경 즉시 저장.",
    "路径":"경로","下载保存路径":"다운로드 저장 폴더","新任务的默认保存位置（重启应用后生效）":"새 작업의 기본 저장 위치 (앱 재시작 후 적용)",
    "缓存路径":"캐시 폴더","续传数据库与 BT 状态存放位置（重启应用后生效）":"이어받기 DB와 BT 상태 저장 위치 (앱 재시작 후 적용)","浏览…":"찾아보기…",
    // R-20261205-015：视频站解析（yt-dlp）——韩语
    "视频站解析（yt-dlp）":"동영상 사이트 파싱 (yt-dlp)",
    "启用视频站解析":"동영상 사이트 파싱 사용",
    "命中 YouTube/B站等视频站链接时，调用外部 yt-dlp.exe 解析直链/播放列表后再交给分段引擎":"YouTube/Bilibili 등 동영상 사이트 링크를 만나면 외부 yt-dlp.exe로 직링크/재생목록을 해석한 뒤 분할 엔진에 넘깁니다",
    "格式选择表达式":"형식 선택식",
    "yt-dlp -f 表达式；b = 最佳单文件":"yt-dlp -f 식; b = 최적 단일 파일",
    "解析播放列表":"재생목록 파싱",
    "开启后按条数上限（下方可调，1-50）批量入队":"켜면 아래 항목 수 상한(1-50)까지 한 번에 대기열에 추가",
    "播放列表最多条目数":"재생목록 최대 항목 수",
    "单个链接最多解析条目数，默认 10":"링크당 최대 해석 항목 수, 기본 10",
    "解析状态":"파서 상태",
    "检测中…":"확인 중…",
    "下载 yt-dlp.exe":"yt-dlp.exe 다운로드",
    "下载中…":"다운로드 중…",
    "已开始下载，完成后状态会自动显示":"다운로드를 시작했습니다. 완료되면 상태가 자동으로 표시됩니다",
    "未检测到 yt-dlp（可一键下载到数据目录，或安装后在 PATH 中）":"yt-dlp를 찾지 못했습니다 (데이터 폴더로 내려받거나 설치 후 PATH에 두세요)",
    "已检测到 yt-dlp {version}：{binary}":"yt-dlp {version} 감지됨: {binary}",
    "状态获取失败":"상태를 가져오지 못했습니다",
    "下载启动失败：":"다운로드 시작 실패: " };
  // R-20261205-015②/016：直播录制与 HTTP/3 设置行译文（词典补丁，三语言）
  const EXTRA_SET = {
    en: {
      "HLS 直播录制": "HLS live recording",
      "m3u8 直播流（无 ENDLIST）自动录制为 .ts；点播不受影响": "Record live m3u8 streams (no ENDLIST) to .ts; VOD is unaffected",
      "直播录制上限 (分钟)": "Live recording limit (minutes)",
      "达上限自动截断收尾（默认 30）": "Stop and finalize at the limit (default 30)",
      "HTTP/3（QUIC）": "HTTP/3 (QUIC)",
      "按 Alt-Svc 自动协商；UDP 受限环境自动回退（默认关）": "Negotiated via Alt-Svc; falls back automatically when UDP is blocked (off by default)"
    },
    "zh-TW": {
      "HLS 直播录制": "HLS 直播錄製",
      "m3u8 直播流（无 ENDLIST）自动录制为 .ts；点播不受影响": "m3u8 直播流（無 ENDLIST）自動錄製為 .ts；隨選不受影響",
      "直播录制上限 (分钟)": "直播錄製上限（分鐘）",
      "达上限自动截断收尾（默认 30）": "達上限自動截斷收尾（預設 30）",
      "HTTP/3（QUIC）": "HTTP/3（QUIC）",
      "按 Alt-Svc 自动协商；UDP 受限环境自动回退（默认关）": "依 Alt-Svc 自動協商；UDP 受限環境自動回退（預設關）"
    },
    ko: {
      "HLS 直播录制": "HLS 라이브 녹화",
      "m3u8 直播流（无 ENDLIST）自动录制为 .ts；点播不受影响": "m3u8 라이브 스트림(ENDLIST 없음)을 .ts로 자동 녹화하며 VOD에는 영향 없음",
      "直播录制上限 (分钟)": "라이브 녹화 상한(분)",
      "达上限自动截断收尾（默认 30）": "상한 도달 시 자동 종료(기본 30)",
      "HTTP/3（QUIC）": "HTTP/3(QUIC)",
      "按 Alt-Svc 自动协商；UDP 受限环境自动回退（默认关）": "Alt-Svc로 자동 협상하며 UDP 차단 시 자동 폴백(기본 꺼짐)"
    }
  };
  const dict = key === "en" ? EN : key === "zh-TW" ? TW : key === "ko" ? KO : null;
  if (dict) Object.assign(dict, EXTRA_SET[key] || {});
  window._s18nKey = key; // R-20261129-013：NAT 状态文案按当前语言取值
  window._s18nDict = dict; // R-20261205-015：词典外露，供 yt-dlp 动态状态文案（含 {version}/{binary} 占位）取译文
  // R-20261205-013：文件关联按钮加入 i18n 翻译集（同 .fl/.fh 中文原文映射机制）
  // SHARED-I18N-20261210：路径选择按钮 / 「检查更新」按钮并入同一映射（文案为静态中文原文）
  document.querySelectorAll(".ssection h2, .srow .fl, .srow .fh, .settings-body .desc, #sc-desktop, #sc-quicklaunch, #fa-register, #fa-unregister, #set-dl-browse, #set-cache-browse, #btn-check-upd, .ytdlp-install, #sec-upd-notes").forEach(el => {
    if (!el.dataset.zh) el.dataset.zh = el.textContent.trim();
    // R-20261205-015：yt-dlp 下载按钮处于「下载中…」态时保留进行中文案（不得被词典复位成常态文案）
    if (el.classList.contains("busy")) { el.textContent = (window._s18nDict || {})["下载中…"] || "下载中…"; return; }
    if (dict) el.textContent = dict[el.dataset.zh] || el.dataset.zh;
    else el.textContent = el.dataset.zh;
  });
  // SHARED-I18N-20261210：删除确认框（桌面与手机左滑/详情「删除」共用）。标题在批量态由 JS 动态改写（t("task.remove") + × N），
  // 仅在非批量态按词典重刷，避免覆盖批量标题。
  const DEL = { "删除任务": { "zh-TW": "刪除任務", en: "Delete task", ko: "작업 삭제" }, "取消": { "zh-TW": "取消", en: "Cancel", ko: "취소" } };
  const delTitle = document.getElementById("del-title"), delCancel = document.getElementById("del-cancel");
  if (delTitle && !batchDelMode && DEL["删除任务"][key]) delTitle.textContent = DEL["删除任务"][key];
  if (delCancel && DEL["取消"][key]) delCancel.textContent = DEL["取消"][key];
  // SHARED-I18N-20261210：路径输入框占位符（index.html 内为硬编码中文全角括号；选择器同时命中桌面节点与手机端克隆节点）
  const PH = { "dl": { "zh-CN": "（默认 data\\downloads）", "zh-TW": "（預設 data\\downloads）", en: "(default data\\downloads)", ko: "(기본값 data\\downloads)" },
               "cache": { "zh-CN": "（默认 data\\db）", "zh-TW": "（預設 data\\db）", en: "(default data\\db)", ko: "(기본값 data\\db)" } };
  document.querySelectorAll('input[data-cfg="download.dir"], input[data-cfg="download.cache_dir"]').forEach(el => {
    el.placeholder = (el.dataset.cfg === "download.cache_dir" ? PH.cache : PH.dl)[key] || el.placeholder;
  });
  // SHARED-I18N-20261210：「关于」页反馈行提示文本节点（无 data-i18n；按中文原文幂等替换）
  const aboutFb = document.getElementById("about-fb");
  if (aboutFb && aboutFb.parentNode && aboutFb.parentNode.firstChild && aboutFb.parentNode.firstChild.nodeType === 3) {
    const tn = aboutFb.parentNode.firstChild, HINT = { "页脚「意见反馈」或": { "zh-TW": "頁尾「意見回饋」或", en: 'Footer "Feedback" or ', ko: '푸터의 "피드백" 또는 ' } };
    const src = tn.nodeValue.trim();
    if (HINT[src]) tn.nodeValue = (HINT[src][key] || src) + " ";
    else if (key === "zh-CN") { for (const z in HINT) for (const l in HINT[z]) if (tn.nodeValue === HINT[z][l] + " ") tn.nodeValue = z + " "; }
  }
  // SHARED-I18N-20261210：升级说明「暂无」占位是检查更新时一次性写入的静态文本 → 语言切换后按当前语言重刷（手机端升级页经镜像同步）
  const updNotes = document.getElementById("sec-upd-notes");
  if (updNotes && updNotes.dataset.empty === "1") updNotes.textContent = t("update.no_notes");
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
  // MOBUI-FIX-20261210（真机 D2）：顶栏/外观页下拉「选项文案」此前不随语言切换（en 下主题仍显示浅色/深色，
  // 皮肤默认项仍显示中文）。按 option value 幂等翻译：lang 系列 auto/zh-CN/zh-TW/en/ko 与 theme 系列 light/dark/follow-system
  // 的 value 全局唯一，不会误伤 conflict_policy（rename/overwrite/ask）与 update.channel（stable/beta）。
  const OPT = { auto: "lang.auto", "zh-CN": "lang.zh-CN", "zh-TW": "lang.zh-TW", en: "lang.en", ko: "lang.ko",
                light: "theme.light", dark: "theme.dark", "follow-system": "theme.system" };
  document.querySelectorAll("select").forEach(sel => {
    sel.querySelectorAll("option").forEach(o => { const k = OPT[o.value]; if (!k) return; const v = t(k); if (v && v !== k) o.textContent = v; });
  });
  // 皮肤包默认项（loadSkins 内为硬编码中文「默认皮肤 / Default」，克隆节点同源）→ 按当前语言重刷
  document.querySelectorAll("select").forEach(sel => {
    if (!/skin/i.test(sel.id || "")) return;
    const d = sel.querySelector('option[value=""]');
    if (d) { const v = t("skin.default"); if (v && v !== "skin.default") d.textContent = v; }
  });
  // MOBUI-FIX-20261210（真机 D2 二修）：移动端克隆皮肤 select 可能无 id → 以「value 序列与桌面 #set-skin 全等」判定孪生节点并镜像已翻译文案
  const dsk = document.getElementById("set-skin");
  if (dsk) {
    const dopt = Array.from(dsk.options);
    if (dopt.length) {
      document.querySelectorAll("select").forEach(sel => {
        if (sel === dsk) return;
        const opts = Array.from(sel.options);
        if (opts.length !== dopt.length) return;
        if (!opts.every((o, i) => o.value === dopt[i].value)) return;
        opts.forEach((o, i) => { if (o.textContent !== dopt[i].textContent) o.textContent = dopt[i].textContent; });
      });
    }
  }
  // R-20261205-015：yt-dlp 状态行是动态文案（不进上面 dataset.zh 机制），语言切换后按新词典整行重刷，
  // 否则 en 环境下未刷新前的「检测中…」会露中文。_ytdlpReady 防止词典常量尚未初始化时被早调。
  if (window._ytdlpReady) renderYtdlpStatus();
}
// 挂到 applyI18n 之后
const _origApplyI18n = applyI18n;
applyI18n = function() { _origApplyI18n(); applySettingsI18n(); M.applyI18n(); }; // MOBUI-20261210：末尾追加重刷移动端动态文案（桌面断点下为空操作）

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

// ==== R-20261205-015：视频站解析（yt-dlp）状态 / 一键下载 / 轮询 ====
// 桌面与移动端共用一套逻辑：移动端设置页是 #sec-download 的深克隆（MOBUI buildSet 只剥离 id、保留 class），因此
//   ① 状态文案按 .ytdlp-status 全量重刷（克隆节点同样带该 class，无需补绑）；
//   ② 「下载 yt-dlp.exe」按钮走 document 级点击委托（克隆节点无 id，桌面 id 直绑覆盖不到克隆）；
//   ③ 语言切换时 applySettingsI18n 重刷 .ytdlp-install 文案，进行中（.busy）保留「下载中…」。
const YTDLP_Q = {
  loading: "检测中…",
  found: "已检测到 yt-dlp {version}：{binary}",
  notFound: "未检测到 yt-dlp（可一键下载到数据目录，或安装后在 PATH 中）",
  failed: "状态获取失败",
  install: "下载 yt-dlp.exe",
  installing: "下载中…",
  started: "已开始下载，完成后状态会自动显示",
  installFail: "下载启动失败："
};
window._ytdlpState = { phase: "idle", st: null, inflight: null, installing: false };
window._ytdlpReady = true;                                                     // 词典/状态就绪（applySettingsI18n 用它判断可否重刷状态行）
function s18n(zh) { const d = window._s18nDict; return (d && d[zh]) || zh; }   // 中文原文 → 当前语言（复用 applySettingsI18n 词典）
function renderYtdlpStatus() {                                                 // 状态行：桌面 + 移动克隆一起刷
  const S = window._ytdlpState, els = document.querySelectorAll(".ytdlp-status");
  let txt;
  if (S.phase === "ok" && S.st && S.st.found) txt = s18n(YTDLP_Q.found).replace("{version}", String(S.st.version || "?")).replace("{binary}", String(S.st.binary || ""));
  else if (S.phase === "ok") txt = s18n(YTDLP_Q.notFound);
  else if (S.phase === "error") txt = s18n(YTDLP_Q.failed);
  else txt = s18n(YTDLP_Q.loading);
  els.forEach(el => { el.textContent = txt; el.title = txt; });
}
function refreshYtdlpStatus(silent) {
  const S = window._ytdlpState;
  if (S.inflight) return S.inflight;                                           // 并发去重（打开设置页 + 移动端同步可能同帧触发）
  if (!silent) { S.phase = "loading"; renderYtdlpStatus(); }
  S.inflight = rpc("xdownload.ytdlpStatus").then(st => {
    S.inflight = null; S.st = st || {}; S.phase = "ok"; renderYtdlpStatus(); return S.st;
  }, () => {
    S.inflight = null; S.st = null; S.phase = "error"; renderYtdlpStatus(); return null;
  });
  return S.inflight;
}
function setYtdlpInstallBusy(busy) {                                           // 下载态：全部同名按钮（桌面 + 克隆）
  window._ytdlpState.installing = !!busy;
  document.querySelectorAll(".ytdlp-install").forEach(b => {
    b.disabled = !!busy;
    b.classList.toggle("busy", !!busy);
    b.textContent = s18n(busy ? YTDLP_Q.installing : YTDLP_Q.install);
  });
}
function startYtdlpInstall() {
  const S = window._ytdlpState;
  if (S.installing) return;
  setYtdlpInstallBusy(true);
  const done = () => setYtdlpInstallBusy(false);
  rpc("xdownload.ytdlpInstall").then(() => {
    toast(s18n(YTDLP_Q.started));
    let n = 0;                                                                // 1s 间隔轮询 ytdlpStatus，最多 60 次
    const poll = () => refreshYtdlpStatus(true).then(st => {
      n++;
      if ((st && st.installed) || n >= 60) { done(); if (!(st && st.installed)) refreshYtdlpStatus(true); return; }
      setTimeout(poll, 1000);
    });
    setTimeout(poll, 1000);
  }, err => {
    done();
    toast(s18n(YTDLP_Q.installFail) + (err && err.message ? err.message : err));
  });
}
document.addEventListener("click", e => {                                     // 事件委托：桌面按钮 + 移动端克隆按钮共用
  const b = e.target && e.target.closest ? e.target.closest(".ytdlp-install") : null;
  if (!b || b.disabled) return;
  e.preventDefault();
  startYtdlpInstall();
});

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
    if (txt) { sec.innerHTML = renderMarkdown(txt); sec.style.color = "var(--xd-text)"; sec.removeAttribute("data-empty"); }
    else { sec.textContent = t("update.no_notes"); sec.style.color = "var(--xd-muted)"; sec.setAttribute("data-empty", "1"); }   // SHARED-I18N-20261210：标记「暂无」占位，语言切换后重刷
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

// ==== MOBUI-20261210：手机布局层（《XDownload手机版UI设计方案》第 1.2 版 · 方案A：单 dist 双布局 · M1+M2+M3 WebUI 侧）====
// 边界约定（桌面零回归 = 最高优先级门禁）：
//  · 断点（§3）：matchMedia("(max-width: 767px), (pointer: coarse) and (max-width: 900px)") 命中才挂
//    body.xd-mobile 并动态构建 .m-* 壳层 DOM；桌面（≥900px + pointer:fine）既无该类也无对应
//    节点，app.css 移动段全部规则以 body.xd-mobile 限定 → 样式/DOM 零污染。
//  · 桌面渲染路径 renderTasks 原样保留：仅函数首行按断点分流到 M.renderTasks（卡片流）。
//  · 数据层零改动：rpc / WS / 轮询 / 配置读写 saveSetting / i18n t() / 皮肤包全部复用，仅视图层扩展。
//  · M 为兜底对象：移动模块初始化抛异常时 isMobileUI() 恒 false → 自动退回桌面渲染，不拖垮桌面。
var M = { isMobileUI: function () { return false; }, applyI18n: function () {}, newConflictOpt: function () { return null; } };
try { M = (function () {

  // ---------- 断点（§3）与壳端平台（桥契约 nxdPlatform 由壳在页面加载后注入 → 每次读取不缓存）----------
  const MQ = "(max-width: 767px), (pointer: coarse) and (max-width: 900px)";
  let mql = null;
  try { mql = window.matchMedia(MQ); } catch (e) { mql = null; }
  function isMobileUI() {
    try { return mql ? mql.matches : window.innerWidth < 768; } catch (e) { return false; }
  }
  function platform() { try { return typeof window.nxdPlatform === "string" ? window.nxdPlatform : ""; } catch (e) { return ""; } }
  // android = 本机引擎（升级随 APK）；harmony-gw = 鸿蒙网关代下（详情页「回传到手机」）；空 = 桌面/普通浏览器
  function isAndroid() { return platform() === "android" || !!(window.XdShell && (window.XdShell.pickDownloadDir || window.XdShell.getBootAutostart)); }
  // F8-haptic-20261212：鸿蒙壳（platform="harmony-gw"）；nxdPlatform 注入存在时序窗口，
  // 以壳端 vibrate 能力兜底（Android 壳先由 isAndroid 命中，不会误判）
  function isHarmony() {
    const p = platform();
    if (p === "harmony" || p === "harmony-gw") return true;
    return !isAndroid() && !!(window.XdShell && typeof window.XdShell.vibrate === "function");
  }
  function isGateway() {
    if (platform() === "harmony-gw") return true;
    try { return !!(window.nxd && typeof window.nxd.downloadTask === "function"); } catch (e) { return false; }
  }
  const isShellMobile = () => isAndroid() || platform() === "harmony-gw";

  // ---------- 小工具 ----------
  const h = (tag, cls, html) => { const el = document.createElement(tag); if (cls) el.className = cls; if (html != null) el.innerHTML = html; return el; };
  // 速度模板（R6：单位随词条 m.unit.per_sec，不硬编码 "/s"）
  const perSec = v => t("m.unit.per_sec").replace("%s", fmtSize(v));
  // 时长：语言中性 h:mm:ss / mm:ss + tabular-nums（桌面 fmtHMS 的「时/分/秒」为中文硬编码，移动端不沿用）
  function mFmtDur(sec) {
    let s = Math.max(0, Math.round(Number(sec) || 0));
    const hh = Math.floor(s / 3600); s -= hh * 3600;
    const mm = Math.floor(s / 60); s -= mm * 60;
    const p = n => (n < 10 ? "0" : "") + n;
    return hh ? hh + ":" + p(mm) + ":" + p(s) : p(mm) + ":" + p(s);
  }
  const svg = p => '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + p + '</svg>';
  const ICO = {
    tasks: svg('<path d="M12 4v11"/><path d="m7 11 5 5 5-5"/><path d="M5 20h14"/>'),
    mine: svg('<circle cx="12" cy="8" r="3.5"/><path d="M5 20c0-3.6 3.1-6 7-6s7 2.4 7 6"/>'),
    plus: svg('<path d="M12 5v14M5 12h14"/>'),
    sort: svg('<path d="M4 7h16M7 12h10M10 17h4"/>'),
    back: svg('<path d="M15 5l-7 7 7 7"/>'),
    close: svg('<path d="M6 6l12 12M18 6L6 18"/>'),
    check: svg('<path d="M5 12.5l4.5 4.5L19 7.5"/>'),
    retry: svg('<path d="M20 11a8 8 0 1 0-2.3 5.7"/><path d="M20 5v6h-6"/>'),
    warn: svg('<path d="M12 4 3 20h18L12 4z"/><path d="M12 10v5M12 18h.01"/>'),
    gauge: svg('<path d="M4 16a8 8 0 0 1 16 0"/><path d="M12 16l4-5"/>'),
    clip: svg('<rect x="7" y="5" width="10" height="16" rx="2"/><path d="M9 5V3h6v2"/>'),
    gear: svg('<circle cx="12" cy="12" r="3"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6 7 7M17 17l1.4 1.4M18.4 5.6 17 7M7 17l-1.4 1.4"/>'),
    dl: svg('<path d="M4 13v5h16v-5"/><path d="M12 4v9"/><path d="m8 10 4 4 4-4"/>'),
    bt: svg('<circle cx="6" cy="6" r="2.5"/><circle cx="18" cy="6" r="2.5"/><circle cx="12" cy="18" r="2.5"/><path d="M7.5 8l3.3 7.5M16.5 8l-3.3 7.5M8.5 6h7"/>'),
    net: svg('<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5c3 3 3 14 0 17-3-3-3-14 0-17z"/>'),
    look: svg('<path d="M12 3a9 9 0 1 0 0 18c1.5 0 2-1 1.5-2s0-2 1.5-2h1.5a4 4 0 0 0 4-4c0-5.5-4-10-8.5-10z"/><circle cx="8" cy="10" r="1"/><circle cx="12" cy="7.5" r="1"/><circle cx="16" cy="10" r="1"/>'),
    upd: svg('<circle cx="12" cy="12" r="8.5"/><path d="M12 16V8M8.5 11.5 12 8l3.5 3.5"/>'),
    info: svg('<circle cx="12" cy="12" r="8.5"/><path d="M12 11v5M12 8h.01"/>'),
    fb: svg('<path d="M4 5h16v11H9l-5 4z"/>')
    // BRAND-ICON-20261210：手绘「空态下载箭头」SVG 已移除——空态 LOGO 与品牌图标同源 icon.png（方案 §4.4）
  };
  // BRAND-ICON-20261210（方案 §4.4 品牌资产一致性）：手机布局的品牌展示位（空态 / 「我的」头部 / 关于页）
  // 一律引用 icon.png 同源字节（相对路径，与桌面 splash / titlebar 同一文件），品牌字符恒为文本 XDownload。
  const BRAND_LOGO = (size) => '<img class="m-brand-logo" src="icon.png" width="' + size + '" height="' + size + '" alt="" draggable="false">';
  const BRAND_NAME = "XDownload";
  const GROUP_ICO = { general: ICO.gear, download: ICO.dl, bt: ICO.bt, network: ICO.net, appearance: ICO.look, upgrade: ICO.upd, about: ICO.info };

  // ---------- 状态 ----------
  const RING_C = 125.66, BIG_C = 477.52;       // 进度环周长：2π×20 / 2π×76
  const SWIPE_W = 144, SWIPE_W1 = 72;          // 左滑操作区宽度：暂停/继续 + 删除 / 仅删除
  const PTR_ARM = 52;                          // 下拉刷新触发阈值（px，已含 0.5 阻尼）
  const LIMIT_KEYS = { "download.global_down_limit": 1, "download.task_limit": 1, "bt.up_limit": 1, "bt.seed_rate_limit": 1 };
  const ALL_GROUPS = ["download", "bt", "network", "appearance", "upgrade", "about", "general"];
  let mounted = false, built = false;
  let R = {};                       // 壳层节点引用
  let curTab = "tasks";             // 底部导航当前页：tasks | mine
  let setOpen = "";                 // 我的 → 设置二级页当前分组（空 = 未进入）
  let batchOn = false, batchPending = false;
  let swipeGid = "";                // 当前左滑展开的卡片
  let touching = false, pendTasks = null;   // 手势进行中延迟重渲染（避免节点被替换导致点击丢失）
  let lastDraw = 0, drawTimer = null, lastNet = 0;
  let switchedAt = 0, skelAt = 0;      // 分段切换时刻 / 骨架屏起始时刻（在途旧响应丢弃窗 + 骨架屏最短停留）
  const SKEL_MIN = 400;
  let cardGids = [];                // 当前 DOM 卡片 gid 顺序（键控 diff：顺序/集合不变则原地更新）
  // MOBUI-P2-20261211（§6.2 上滑加载）：卡片渐进渲染——首屏 30 条，滚近底部再追加 30 条。
  // 数据仍来自既有 RPC 全量快照（不改协议）；仅控制 DOM 数量，避免 100+ 卡片一次性重建。
  const PAGE_N = 30;
  let shownN = PAGE_N;
  let firstPaint = {};              // 各分段是否已首绘（未首绘 → 骨架屏）
  let gHist = [], gStat = null, gStatAt = 0; // 全局速度迷你曲线 / getGlobalStat 兜底
  let detGid = "", detOpen = new Set(), detHashSig = null, detFilesSig = "", detUri = "", detDir = "";
  let detFilesAll = [];             // 最近一次详情里的全量文件表（>200 条时勾选并集用）
  let ptrSt = null, ptrLoading = false;
  let noClickUntil = 0;             // 手势/长按后抑制随后的合成 click
  let gestureClick = 0;             // 手势收尾产生的合成 click 待吞标记（仅吞一次；抬手后 400ms 自清）
  let meteredOn = false, meteredOk = false;
  let clipBroken = false, hintDone = false;
  // MOBUI-F1F6-20261211（方案 §7 F1 / §7 F6）：仅 WiFi 策略与剪贴板提示状态
  //  · WIFI_KEY：开关落在 localStorage（引擎配置无 mobile.wifi_only 字段，且本期不改 Go 侧）→ 仅本机生效
  //  · wifiPaused：只记录「被本策略暂停」的 gid —— 与用户手动暂停严格区分，恢复时只 unpause 集合内成员
  //  · clipHint：F6 检测到的剪贴板链接全文（空 = 不显示提示条；显示时按 80 字截断省略）
  const WIFI_KEY = "xd-wifi-only";
  // REVIEW-P2-20261211：wifiPaused 必须落 sessionStorage（键 xd-wifi-paused）并支持重载恢复。
  // 只放内存的后果：WebUI 一刷新（壳重建/切后台回收/手动刷新）集合就空，"恢复"链路永久
  // 失效——之前被本策略暂停的任务停在暂停态没人管。用 sessionStorage 而非 localStorage：
  // 它描述的是「本次页面会话下发的暂停」，不是用户设置；跨会话残留的 gid 早失效，只会污染集合。
  const WIFI_PAUSED_KEY = "xd-wifi-paused";
  let wifiPaused = new Set();

  // 三态读写：任何一次增删都立即回写，保证「暂停成功 → 重载后仍认账」。
  function loadWifiPaused() {
    try {
      const raw = sessionStorage.getItem(WIFI_PAUSED_KEY);
      const arr = raw ? JSON.parse(raw) : [];
      if (Array.isArray(arr)) arr.forEach(g => { if (g) wifiPaused.add(String(g)); });
    } catch (e) { wifiPaused = new Set(); }   // 坏数据（手改/跨版本）→ 视为空集，不阻断启动
  }
  function saveWifiPaused() {
    try { sessionStorage.setItem(WIFI_PAUSED_KEY, JSON.stringify(Array.from(wifiPaused))); } catch (e) {}
  }
  function wifiPausedAdd(g) { if (!wifiPaused.has(g)) { wifiPaused.add(g); saveWifiPaused(); } }
  function wifiPausedDel(g) { if (wifiPaused.delete(g)) saveWifiPaused(); }
  loadWifiPaused();
  let clipHint = "";
  let newSheetX = null;             // 新建 sheet 的移动端增补节点（把手/剪贴板条/冲突策略）
  const setCache = {};              // 设置分组 → 克隆节点缓存
  const savedPos = {};              // 被迁入壳层的桌面节点原位置（卸载时精确归位）

  const refreshBase = refresh;      // 桌面 refresh 原函数（MOBUI 前置包装，桌面路径直通）
  // 轮询节流（§6.0）：可见 ≥1s / 后台 ≥5s；桌面断点下原样直通（零行为差异）
  refresh = function () {
    if (!isMobileUI()) return refreshBase();
    const now = Date.now();
    if (now - lastNet < (document.hidden ? 5000 : 1000)) return Promise.resolve();
    lastNet = now;
    return refreshBase();
  };

  // ---------- F1（方案 §7）仅 WiFi 自动下载：计费网络暂停 / 回 WiFi 恢复 ----------
  function wifiOnlyOn() { try { return localStorage.getItem(WIFI_KEY) === "1"; } catch (e) { return false; } }
  function setWifiOnly(on) { try { localStorage.setItem(WIFI_KEY, on ? "1" : "0"); } catch (e) {} }
  // 暂停时序：tellActive 取快照 → 过滤（跳过已在 wifiPaused 内的 gid，保证同一 gid 不重复 pause）
  //          → 串行 aria2.pause（引擎无 pauseAll）→ 每个成功才入集合 → 汇总一条 toast + 立即重绘。
  // 去重依据是集合本身：重复收到 metered=true（如 WiFi→5G→WiFi 抖动）不会重复暂停、不会重复计数。
  function applyWifiOnlyPause() {
    if (!wifiOnlyOn()) return Promise.resolve(0);
    let list = null;
    try { list = rpc("aria2.tellActive"); } catch (e) { return Promise.resolve(0); }
    return Promise.resolve(list).then(rows => {
      const gids = (Array.isArray(rows) ? rows : [])
        .map(tk => (tk && tk.gid ? String(tk.gid) : ""))
        .filter(g => g && !wifiPaused.has(g));
      if (!gids.length) return 0;
      let n = 0;
      return gids.reduce((p, g) => p.then(() => Promise.resolve(rpc("aria2.pause", [g])).then(
        () => { wifiPausedAdd(g); n++; },          // 暂停成功 → 记为「我们暂停的」并落 sessionStorage
        () => { }                                  // 单个失败不影响其余，且不入集合（后续事件可重试）
      )), Promise.resolve()).then(() => {
        if (n) { mToast(t("m.wifi.paused").replace("%s", n)); lastNet = 0; refresh(); }
        return n;
      });
    }).catch(() => 0);
  }
  // 残留清理（REVIEW-P2-20261211）：切回 WiFi 时先按引擎真值校验集合里的 gid——
  // 集合可能来自上一次页面会话（sessionStorage 恢复），任务也许已被删除或早已完成。
  // status=removed/complete/error，或 tellStatus 直接报错（任务不存在）→ 视为残留移出集合。
  // 只做一次串行校验（每个 gid 一条 tellStatus），失败不阻断后续 unpause。
  const WIFI_RESIDUAL_ST = { removed: 1, complete: 1, error: 1 };
  function pruneWifiPaused() {
    if (!wifiPaused.size) return Promise.resolve(0);
    const gids = Array.from(wifiPaused);
    let dropped = 0;
    return gids.reduce((p, g) => p.then(() => Promise.resolve(rpc("aria2.tellStatus", [g])).then(
      st => {
        const s = st && st.status ? String(st.status) : "";
        if (WIFI_RESIDUAL_ST[s]) { wifiPausedDel(g); dropped++; }  // 终态：再 unpause 无意义
      },
      () => { wifiPausedDel(g); dropped++; }                       // 任务不存在 → 同样是残留
    )), Promise.resolve()).then(() => dropped).catch(() => dropped);
  }
  // 恢复时序：先清残留 → 只 unpause wifiPaused 内成员 → 成功即移出集合（失败保留 →
  // 下次网络事件/开关关闭再试）→ 最后汇总 toast。
  function resumeWifiPaused() {
    if (!wifiPaused.size) return Promise.resolve(0);
    return pruneWifiPaused().then(() => {
      if (!wifiPaused.size) return 0;
      const gids = Array.from(wifiPaused);
      let n = 0;
      return gids.reduce((p, g) => p.then(() => Promise.resolve(rpc("aria2.unpause", [g])).then(
        () => { wifiPausedDel(g); n++; },
        () => { }
      )), Promise.resolve()).then(() => {
        if (n) { mToast(t("m.wifi.resumed").replace("%s", n)); lastNet = 0; refresh(); }
        return n;
      });
    }).catch(() => 0);
  }

  // ---------- 桥函数（三端契约，签名不得偏离）----------
  // 壳 → WebUI：系统分享接收后打开新建 sheet 并填入 url（可含多行，每行一个）
  window.nxdOpenNewTask = function (url) {
    try {
      // 外部投递（分享/开机通知）时若正停在设置子页，先收起再开 sheet，避免被设置层压住。
      const setView = document.getElementById("m-view-set");
      if (typeof setOpen !== "undefined" && setOpen && typeof closeSet === "function") { try { closeSet(); } catch (e) {} }
      openNewSheet(url == null ? "" : String(url));
    } catch (e) { console.warn("nxdOpenNewTask", e); }
  };
  // Android 返回键 → WebUI 问询：sheet/详情页/批量态打开则同步关闭并返回 true，否则 false
  window.nxdAndroidBack = function () {
    // MOBUI-FIX-20261210（真机 D10）：逐步隔离异常——原实现 back() 内任一子步骤（如 closeTopDialog）抛错即整体 false → 壳退出 APP。
    try { if (closeTopDialog()) return true; } catch (e) { }
    try { if (detGid) { closeDetail(); return true; } } catch (e) { }
    try { if (setOpen) { closeSet(); return true; } } catch (e) { }
    try { if (batchOn) { exitBatch(); return true; } } catch (e) { }
    try { if (swipeGid) { swipeClose(); return true; } } catch (e) { }
    return false;
  };
  // 壳 → WebUI：桌面小组件点按「直达任务页」（MainActivity 读到 EXTRA_OPEN_TASKS 后注入）。
  // 复用返回栈 back() 逐层收起（对话框 → 详情 → 设置二级页 → 批量 → 左滑，至多 5 层），
  // 再把底部导航切到「任务」、分段切到「进行中」——小组件展示的正是进行中任务的速度/进度。
  // 只做「定位」，不新建/不改任何任务；桌面断点直接返回 false（桌面无小组件入口，不干扰布局）。
  window.nxdOpenTasks = function () {
    try {
      if (!isMobileUI()) return false;
      // 壳层还没构建（启动遮罩窗口）→ 返回 false 交壳侧重试；否则 showTab 会碰到空节点引用
      if (!mounted) return false;
      for (let i = 0; i < 6 && back(); i++) { }   // 每轮收一层，上限 6 防死循环
      if (typeof showTab === "function" && curTab !== "tasks") showTab("tasks");
      if (typeof switchTab === "function" && activeTab !== "active") switchTab("active");
      try { refresh(); } catch (e) { }
      return true;
    } catch (e) { console.warn("nxdOpenTasks", e); return false; }
  };
  // Android ConnectivityManager 网络类型变化 → 计费网络提示条（F1：横幅恒保留；开关开启时另加「暂停/恢复」策略）
  window.nxdOnNetworkMetered = function (metered) {
    try {
      const on = !!metered;
      if (on && !meteredOn) meteredOk = false;      // 进入新的计费周期：重新提示
      meteredOn = on;
      if (!mounted) { if (on) toast(t("m.wifi.billing_warn")); return; }   // 桌面断点：退化为 toast
      R.metered.classList.toggle("show", on && !meteredOk);
      // F1：计费网络 + 「仅 WiFi」开 → 暂停在跑任务；回到非计费网络 → 恢复「被本策略暂停」的任务
      if (on) { if (wifiOnlyOn()) applyWifiOnlyPause(); }
      else resumeWifiPaused();
    } catch (e) {}
  };
  // F4 契约（android-shell → WebUI，方案 §8 SAF）。壳建 JS 桥时直接调用；用 evaluateJavascript 时
  // 只传纯路径字符串（含 \ 与 ' 的路径需壳侧转义）。WebUI 只写 download.dir 并复用既有 saveCfg 落盘。
  window.nxdOnDirPicked = function (path) {
    try {
      const p = String(path == null ? "" : path);
      if (!p) { mToast(t("m.saf.fail")); return; }
      document.querySelectorAll('input[data-cfg="download.dir"]').forEach(el => { if (el.value !== p) el.value = p; });
      // 与 mSave 同一 RPC（xdownload.saveConfig 点路径补丁），成功/失败改用 SAF 专属词条反馈
      lastNet = 0;
      Promise.resolve(rpc("xdownload.saveConfig", [{ download: { dir: p } }]))
        .then(() => mToast(t("m.saf.ok")), e => mToast(t("m.saf.fail") + String(e || "")));
    } catch (e) { try { mToast(t("m.saf.fail") + String(e || "")); } catch (_) {} }
  };
  // F4 失败回调：壳侧 need_all_files = 目录可映射但裸路径写探测失败（scoped storage）。
  // 先看是否已拿「所有文件访问权限」：没拿就引导授权（授权返回后壳会自动重试并补投 nxdOnDirPicked）；
  // 已拿仍失败说明目标目录本身不可写（只读卷/虚拟目录），提示换目录，避免反复引导成死循环。
  window.nxdOnDirPickFailed = function (msg) {
    const m = msg == null ? "" : String(msg);
    try {
      if (m === "need_all_files") {
        let granted = false;
        try { granted = !!(window.XdShell && window.XdShell.hasAllFilesAccess && window.XdShell.hasAllFilesAccess()); } catch (e) { granted = false; }
        if (!granted && window.XdShell && window.XdShell.requestAllFilesAccess) {
          mToast(t("m.saf.need_all"));
          window.XdShell.requestAllFilesAccess();
          return;
        }
        mToast(t("m.saf.not_writable"));
        return;
      }
      mToast(t("m.saf.fail") + (m ? "：" + m : ""));
    } catch (e) {}
  };
  // window.nxd.downloadTask(taskId, fileName) 与 window.nxdOnProgress(...)：鸿蒙既有回传桥，
  // WebUI 侧零改动（详情页「回传到手机」按钮沿用 .send-phone[data-gid] 约定，进度回调自动命中）。

  // ---------- 壳层 DOM（仅移动模式构建；桌面不存在）----------
  function build() {
    if (built) return;
    built = true;
    const root = document.createElement("div");
    root.id = "m-root";
    root.innerHTML = `
<div class="m-metered" id="m-metered">${ICO.warn}<span class="m-metered-t" data-i18n="m.wifi.billing_warn"></span><button type="button" class="m-tbtn" id="m-metered-ok" data-i18n="m.wifi.continue"></button></div>
<div class="m-view" id="m-view-tasks">
  <div class="m-batchbar m-hide" id="m-batchbar">
    <div class="m-batch-r1"><button type="button" class="m-icobtn" id="m-batch-exit">${ICO.close}</button><span class="m-batch-n" id="m-batch-n"></span><button type="button" class="m-tbtn" id="m-batch-all" data-i18n="m.batch.all"></button></div>
    <div class="m-batch-r2" id="m-batch-r2"><button type="button" class="m-btn" id="m-batch-pause" data-i18n="task.pause"></button><button type="button" class="m-btn" id="m-batch-resume" data-i18n="task.resume"></button><button type="button" class="m-btn m-btn-danger" id="m-batch-del" data-i18n="task.remove"></button></div>
    <div class="m-batch-sum m-hide" id="m-batch-sum"></div>
  </div>
  <div class="m-scroll" id="m-scroll">
    <div class="m-ptr" id="m-ptr"><span class="m-ptr-ico">${ICO.retry}</span><span class="m-ptr-txt" id="m-ptr-txt" data-i18n="m.refresh"></span></div>
    <div class="m-ptr-inner" id="m-ptr-inner">
      <div class="m-speed" id="m-speed"><span class="m-spd-ico">${ICO.gauge}</span><span class="m-spd-lab" data-i18n="m.speed.global"></span><span class="m-spd-val" id="m-spd-val">—</span><svg class="m-spd-mini" id="m-spd-mini" viewBox="0 0 72 24" preserveAspectRatio="none" aria-hidden="true"></svg></div>
      <div id="m-quota-slot"></div>
      <div class="m-segrow">
        <div class="m-seg" role="tablist" id="m-seg">
          <button type="button" class="m-segb" role="tab" data-tab="active"><span class="m-segl" data-i18n="m.tab.active"></span><span class="m-segc" data-n="active" hidden>0</span></button>
          <button type="button" class="m-segb" role="tab" data-tab="waiting"><span class="m-segl" data-i18n="m.tab.waiting"></span><span class="m-segc" data-n="waiting" hidden>0</span></button>
          <button type="button" class="m-segb" role="tab" data-tab="stopped"><span class="m-segl" data-i18n="m.tab.done"></span><span class="m-segc" data-n="stopped" hidden>0</span></button>
        </div>
        <button type="button" class="m-icobtn" id="m-sortbtn">${ICO.sort}</button>
      </div>
      <div class="m-skel" id="m-skel">${'<div class="m-skel-i"><span class="m-skel-ring"></span><span class="m-skel-l1"></span><span class="m-skel-l2"></span></div>'.repeat(4)}</div>
      <div class="m-cards m-hide" id="m-cards"></div>
      <div class="m-empty m-hide" id="m-empty">${BRAND_LOGO(64)}<span data-i18n="m.empty.hint"></span></div>
    </div>
  </div>
</div>
<div class="m-view m-hide" id="m-view-mine">
  <div class="m-scroll" id="m-mine-scroll"><div class="m-brand" id="m-brand">${BRAND_LOGO(48)}<div class="m-brand-t"><span class="m-brand-name">${BRAND_NAME}</span><p class="m-ver" id="m-mine-ver"></p></div></div><div id="m-upd-slot"></div><div class="m-list" id="m-mine-list"></div></div>
  <div class="m-sub" id="m-set-page">
    <header class="m-subbar"><button type="button" class="m-icobtn" id="m-set-back">${ICO.back}</button><span class="m-subtitle" id="m-set-title"></span></header>
    <div class="m-setbody" id="m-set-body"><div id="m-set-extra"></div></div>
  </div>
</div>
<div class="m-detail" id="m-detail">
  <header class="m-subbar"><button type="button" class="m-icobtn" id="m-det-back">${ICO.back}</button><span class="m-subtitle" id="m-det-title"></span></header>
  <div class="m-scroll" id="m-det-body"></div>
</div>
<nav class="m-nav" id="m-nav">
  <button type="button" class="m-navbtn on" id="m-nav-tasks">${ICO.tasks}<span class="m-nav-lab" data-i18n="m.nav.tasks"></span><span class="m-dot m-hide"></span></button>
  <button type="button" class="m-fab" id="m-fab">${ICO.plus}</button>
  <button type="button" class="m-navbtn" id="m-nav-mine">${ICO.mine}<span class="m-nav-lab" data-i18n="m.nav.mine"></span><span class="m-dot m-hide"></span></button>
</nav>
<dialog id="m-dlg-sort" class="m-sheet"></dialog>
<dialog id="m-dlg-menu" class="m-sheet"></dialog>
<dialog id="m-dlg-edit" class="m-sheet"></dialog>
<svg width="0" height="0" style="position:absolute" aria-hidden="true"><defs><linearGradient id="m-grad" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#8b5cf6"/><stop offset="1" stop-color="#22c55e"/></linearGradient></defs></svg>`;
    const q = id => root.querySelector("#" + id);
    R = { root,
      metered: q("m-metered"), meteredOk: q("m-metered-ok"),
      viewTasks: q("m-view-tasks"), viewMine: q("m-view-mine"),
      batchbar: q("m-batchbar"), batchN: q("m-batch-n"), batchAll: q("m-batch-all"), batchPause: q("m-batch-pause"),
      batchResume: q("m-batch-resume"), batchDel: q("m-batch-del"), batchSum: q("m-batch-sum"), batchExit: q("m-batch-exit"),
      scroll: q("m-scroll"), ptr: q("m-ptr"), ptrTxt: q("m-ptr-txt"), inner: q("m-ptr-inner"),
      spdVal: q("m-spd-val"), spdMini: q("m-spd-mini"), quotaSlot: q("m-quota-slot"),
      seg: q("m-seg"), sortBtn: q("m-sortbtn"), skel: q("m-skel"), cards: q("m-cards"), empty: q("m-empty"),
      mineScroll: q("m-mine-scroll"), updSlot: q("m-upd-slot"), mineList: q("m-mine-list"), mineVer: q("m-mine-ver"),
      setPage: q("m-set-page"), setTitle: q("m-set-title"), setBody: q("m-set-body"), setExtra: q("m-set-extra"), setBack: q("m-set-back"),
      detail: q("m-detail"), detBody: q("m-det-body"), detTitle: q("m-det-title"), detBack: q("m-det-back"),
      navTasks: q("m-nav-tasks"), navMine: q("m-nav-mine"), navMineDot: q("m-nav-mine").querySelector(".m-dot"), fab: q("m-fab"),
      sortDlg: q("m-dlg-sort"), menuDlg: q("m-dlg-menu"), editDlg: q("m-dlg-edit")
    };
    // 「我的」分组列表：下载 / BT / 网络 / 外观 / 升级 / 关于 / 常规 + 意见反馈
    ALL_GROUPS.forEach(g => {
      const b = h("button", "m-row m-nav-row");
      b.type = "button"; b.dataset.s = g;
      b.innerHTML = '<span class="m-row-ico">' + (GROUP_ICO[g] || ICO.gear) + '</span><span class="m-row-lab"></span><span class="m-row-val"></span><span class="m-chev" aria-hidden="true">›</span>';
      b.addEventListener("click", () => openSet(g));
      R.mineList.appendChild(b);
    });
    // W-19（1.4.21）迁移入口：仅旧壳（XdShell.exportLegacy 桥存在）在「我的」页追加
    // 「迁移到新版」行（m.mig.* 词条，四语言）；桌面浏览器/新版原生 UI 不出现。
    if (window.XdShell && typeof window.XdShell.exportLegacy === "function") {
      const mb = h("button", "m-row m-nav-row");
      mb.type = "button"; mb.dataset.s = "migrate";
      mb.innerHTML = '<span class="m-row-ico">' + (GROUP_ICO.about || ICO.gear) + '</span><span class="m-row-lab"></span><span class="m-row-val"></span><span class="m-chev" aria-hidden="true">›</span>';
      mb.addEventListener("click", () => openSet("migrate"));
      R.mineList.appendChild(mb);
    }
    const fb = h("button", "m-row");
    fb.type = "button";
    fb.innerHTML = '<span class="m-row-ico">' + ICO.fb + '</span><span class="m-row-lab"></span><span class="m-chev" aria-hidden="true">›</span>';
    fb.addEventListener("click", () => { if (!dlgFb.open) dlgFb.showModal(); });
    R.mineList.appendChild(fb);
    R.fbRow = fb;

    // ---- 事件绑定（一次性；卡片/连接列表用事件委托，重渲染不重绑）----
    R.seg.addEventListener("click", e => { const b = e.target.closest(".m-segb"); if (b) switchTab(b.dataset.tab); });
    R.sortBtn.addEventListener("click", openSort);
    R.menuDlg.addEventListener("click", onCardMenuClick);
    R.editDlg.addEventListener("click", onEditSheetClick);
    R.detBody.addEventListener("change", onDetFilesChange);
    // MOBUI-P2-20261211（§6.2 上滑加载）：滚近底部追加下一批卡片（数据仍是全量快照）
    R.scroll.addEventListener("scroll", () => {
      if (shownN >= lastTasks.length) return;
      if (R.scroll.scrollTop + R.scroll.clientHeight >= R.scroll.scrollHeight - 120) {
        shownN += PAGE_N;
        renderCards(applySort(lastTasks));
      }
    }, { passive: true });
    R.fab.addEventListener("click", () => openNewSheet(""));
    R.navTasks.addEventListener("click", () => showTab("tasks"));
    R.navMine.addEventListener("click", () => showTab("mine"));
    R.batchExit.addEventListener("click", exitBatch);
    R.batchAll.addEventListener("click", () => {
      if (!lastTasks.length) return;
      const all = lastTasks.every(tk => selectedGids.has(tk.gid));
      selectedGids.clear();
      if (!all) lastTasks.forEach(tk => selectedGids.add(tk.gid));
      updateSelUI(); renderBatchBar(); renderCards(applySort(lastTasks));
    });
    R.batchPause.addEventListener("click", () => batchRun("aria2.pause", "batch.pause_done"));
    R.batchResume.addEventListener("click", () => batchRun("aria2.unpause", "batch.resume_done"));
    R.batchDel.addEventListener("click", batchDelete);
    // F1：「仍要下载」= 本次放行（恢复本策略暂停的任务）但不改动开关状态；下一计较费周期仍会重新提示
    R.meteredOk.addEventListener("click", () => {
      meteredOk = true; R.metered.classList.remove("show");
      resumeWifiPaused();
    });
    R.setBack.addEventListener("click", closeSet);
    R.detBack.addEventListener("click", closeDetail);
    R.scroll.addEventListener("touchstart", onTS, { passive: true });
    R.scroll.addEventListener("touchmove", onTM, { passive: false });
    R.scroll.addEventListener("touchend", onTE, { passive: true });
    R.scroll.addEventListener("touchcancel", onTE, { passive: true });
    R.cards.addEventListener("click", onCardClick);
    // MOBUI-REVIEW：长按进入批量态时批量栏插入使内容整体下移，抬手处的合成 click 会落到卡片之外
    //（分段/排序/导航/另一张卡）→ 在根节点捕获阶段吞掉这一次合成 click；否则长按第一张卡会误切分段/
    // 误开排序 sheet，且 switchTab→exitBatch 让刚进入的批量态立刻退出。仅吞一次且抬手 400ms 后失效，
    // 新手势的 pointerdown 立即解除 → 紧接着的真实点击（如批量栏按钮）不受影响
    const clearGestureClick = () => { gestureClick = 0; };
    R.root.addEventListener("click", e => { if (gestureClick) { gestureClick = 0; e.preventDefault(); e.stopImmediatePropagation(); } }, true);
    document.addEventListener("pointerdown", clearGestureClick, true);
    document.addEventListener("touchstart", clearGestureClick, true);
    R.cards.addEventListener("contextmenu", e => { if (e.target.closest(".m-card")) e.preventDefault(); });
    R.sortDlg.addEventListener("click", e => {
      const b = e.target.closest(".m-opt");
      if (!b) { if (e.target === R.sortDlg) R.sortDlg.close(); return; }   // 点空白（backdrop）关闭
      const k = b.dataset.k;
      // 与桌面表头一致的三态循环：升序 → 降序 → 取消；换列则从升序开始
      if (!k) sortState = { key: null, dir: 1 };
      else if (sortState.key === k) { if (sortState.dir > 0) sortState.dir = -1; else sortState = { key: null, dir: 1 }; }
      else sortState = { key: k, dir: 1 };
      updateSortHeader();
      R.sortDlg.close();
      draw(lastTasks);
    });
    R.detBody.addEventListener("click", onDetClick);
    // F6：新建 sheet 关闭（取消/添加/返回键）→ 清空剪贴板检测态，下次打开重新探测（不缓存旧链接）
    dlg.addEventListener("close", clearClipHint);
    // 回到前台：丢弃后台节流窗（5s）遗留的延后绘制并立即按最新数据刷新——
    // 否则用户在后台切回的瞬间可能看到骨架屏或旧列表滞留数秒
    document.addEventListener("visibilitychange", () => {
      if (document.hidden || !mounted) return;
      if (drawTimer) { clearTimeout(drawTimer); drawTimer = null; }
      lastNet = 0; lastDraw = 0; refresh();
    });
    // 批量删除确认框关闭：删除确认后选择集清空 → 自动退出批量态
    dlgDel.addEventListener("close", () => {
      if (mounted && batchOn && batchPending) { batchPending = false; if (!selectedGids.size) exitBatch(); }
    });
  }
  // ---------- 导航：底部导航（任务/我的）与分段切换（同步桌面 activeTab/.tab 状态）----------
  function taskOf(gid) { return (lastTasks || []).find(tk => tk.gid === gid) || null; }
  function navText(group) {
    const b = document.querySelector('.settings-nav .sitem[data-s="' + group + '"]');
    return b ? String(b.textContent).trim() : group;
  }
  function showTab(tab) {
    curTab = tab;
    R.viewTasks.classList.toggle("m-hide", tab !== "tasks");
    R.viewMine.classList.toggle("m-hide", tab !== "mine");
    R.navTasks.classList.toggle("on", tab === "tasks");
    R.navMine.classList.toggle("on", tab === "mine");
    if (tab === "mine") R.navMineDot.classList.add("m-hide");   // 回到任务页由 renderChrome 按横幅状态重新给出红点
    swipeClose();
    if (batchOn) exitBatch();
    if (tab === "mine") renderMine(); else draw(lastTasks);
  }
  function switchTab(tab) {
    if (activeTab === tab) return;
    activeTab = tab;
    document.querySelectorAll(".tab").forEach(x => x.classList.toggle("active", x.dataset.tab === tab));
    firstPaint[tab] = false;          // 切换分段 → 先出骨架屏，数据到达再出卡片（§6.1）
    lastTasks = []; cardGids = []; shownN = PAGE_N; switchedAt = skelAt = Date.now();
    swipeClose();
    if (batchOn) exitBatch();
    if (drawTimer) { clearTimeout(drawTimer); drawTimer = null; }   // 旧分段的延后绘制不得占据骨架屏快速通道
    draw([]);
    lastNet = 0;
    refresh();
  }

  // ---------- 视图模型（卡片/详情共用；速度/百分比口径与桌面 renderTasks 对齐）----------
  function vmOf(tk) {
    const total = Number(tk.totalLength) || 0, done = Number(tk.completedLength) || 0;
    const pct = total > 0 ? Math.min(100, Math.round(done * 100 / total)) : 0;
    const st = tk.status === "done" ? "complete" : String(tk.status || "");
    let spd = Number(tk.downloadSpeed) || 0;
    if (st !== "active") {
      // 非活动态速度：沿用桌面口径——localStorage 最后记录优先；完成任务无记录时按已用时长推算
      let s = Number(localStorage.getItem("spd_" + tk.gid) || 0);
      if (!s && st === "complete" && done > 0) {
        const secs = Number(tk.elapsed) || 0, addTs = Number(localStorage.getItem("addts_" + tk.gid) || 0);
        if (!secs && addTs) s = done / Math.max(0.5, (Date.now() - addTs) / 1000);
        else if (secs > 0) s = done / secs;
      }
      spd = s;
    }
    const elapsedSec = Number(tk.elapsed) || (Number(tk.created) ? Math.max(0, Math.floor(Date.now() / 1000) - Number(tk.created)) : 0);
    const eta = st === "active" && spd > 0 && total > done ? (total - done) / spd : 0;
    const f0 = (tk.files && tk.files[0]) || {};
    const path = String(f0.path || tk.gid);
    const stCls = st === "active" || st === "paused" || st === "complete" || st === "error" ? st : "other";
    return { tk, st, stCls, total, done, pct, spd, elapsedSec, eta, path, full: String(f0.fullPath || ""), name: path.split(/[\\/]/).pop() || path };
  }

  // ---------- 卡片流（§6.1：键控原地更新——gid 序列不变则不重建 DOM，避免点击丢失/滑动复位）----------
  function cardHtml(v) {
    return '<div class="m-cardwrap" data-gid="' + escapeHtml(v.tk.gid) + '" data-sw="0" data-w="' + (v.st === "complete" ? SWIPE_W1 : SWIPE_W) + '">' +
      '<div class="m-cardacts"><button type="button" class="m-act m-act-a" data-act="toggle"></button>' +
      '<button type="button" class="m-act m-act-del" data-act="del">' + escapeHtml(t("task.remove")) + '</button></div>' +
      '<div class="m-card st-' + v.stCls + '">' +
        '<span class="m-cchk" aria-hidden="true">' + ICO.check + '</span>' +
        '<div class="m-ring"><svg viewBox="0 0 48 48" aria-hidden="true"><circle class="m-rt" cx="24" cy="24" r="20"></circle>' +
          '<g class="m-rrot"><circle class="m-rp" cx="24" cy="24" r="20"></circle></g></svg>' +
          '<div class="m-rin"><span class="m-rtxt"></span><span class="m-ric m-ric-ok">' + ICO.check + '</span><span class="m-ric m-ric-err">' + ICO.warn + '</span></div></div>' +
        '<div class="m-cbody"><span class="m-cname"></span>' +
          '<div class="m-cm1"><span class="m-csize"></span><span class="m-ceta"></span></div>' +
          '<div class="m-cm2"><span class="m-cspd"></span><span class="m-cstat"></span></div>' +
          '<div class="m-cbar"><i></i></div><span class="m-cerr"></span></div>' +
        '<button type="button" class="m-copen m-hide" data-act="open"></button>' +
        // MOBUI-P2-20261211（§6.2 卡片 ⋮ 菜单）：详情/复制链接/暂停继续/打开文件/打开目录/删除
        '<button type="button" class="m-cmenu" data-act="menu">⋮</button>' +
      '</div></div>';
  }
  function fillCard(wrap, v) {
    let r = wrap._r;
    if (!r) {
      const card = wrap.lastElementChild;
      r = wrap._r = { card, rp: card.querySelector(".m-rp"), rtxt: card.querySelector(".m-rtxt"), name: card.querySelector(".m-cname"),
        size: card.querySelector(".m-csize"), eta: card.querySelector(".m-ceta"), spd: card.querySelector(".m-cspd"), stat: card.querySelector(".m-cstat"),
        bar: card.querySelector(".m-cbar i"), err: card.querySelector(".m-cerr"), open: card.querySelector(".m-copen"), menu: card.querySelector(".m-cmenu"), actA: wrap.querySelector(".m-act-a"), del: wrap.querySelector(".m-act-del") };
    }
    const tk = v.tk;
    r.card.className = "m-card st-" + v.stCls + (selectedGids.has(tk.gid) ? " sel" : "") + (v.st === "error" && tk.errorMessage ? " has-err" : "");
    r.rp.style.strokeDashoffset = (RING_C * (1 - (v.st === "complete" ? 1 : v.pct / 100))).toFixed(2);
    r.rtxt.textContent = v.pct + "%";
    r.name.textContent = v.name;
    r.name.title = v.path;
    r.size.textContent = v.total > 0 ? fmtSize(v.done) + " / " + fmtSize(v.total) : fmtSize(v.done) + " · " + t("m.card.unknown");
    r.eta.textContent = v.st === "active" && v.eta > 0 ? t("m.card.eta").replace("%s", mFmtDur(v.eta)) : "";
    r.spd.textContent = v.st === "active" && v.spd > 0 ? "↓ " + perSec(v.spd) : "";
    r.stat.textContent = v.st === "paused" ? t("m.card.paused") : v.st === "complete" ? t("m.tab.done") : v.st === "error" ? (tk.errorMessage ? "" : t("m.card.failed")) : String(tk.statusText || "");
    r.bar.style.width = (v.st === "complete" ? 100 : v.pct) + "%";
    r.err.textContent = v.st === "error" ? String(tk.errorMessage || "") : "";
    r.open.textContent = t("m.card.open");
    r.open.classList.toggle("m-hide", v.st !== "complete");
    if (r.menu) { r.menu.setAttribute("aria-label", t("m.menu.title")); r.menu.title = t("m.menu.title"); }
    // 左滑操作区：未完成 = 暂停/继续/重试 + 删除；已完成 = 仅删除（打开走卡片右侧按钮）
    const two = v.st !== "complete";
    r.actA.classList.toggle("m-hide", !two);
    r.actA.textContent = v.st === "active" ? t("task.pause") : v.st === "error" ? t("m.card.retry") : t("task.resume");
    r.del.textContent = t("task.remove");
    wrap.dataset.w = two ? SWIPE_W : SWIPE_W1;
  }
  function renderCards(list) {
    const cont = R.cards;
    const vms = list.slice(0, shownN).map(x => vmOf(x));
    let same = vms.length === cardGids.length;
    if (same) for (let i = 0; i < vms.length; i++) if (vms[i].tk.gid !== cardGids[i]) { same = false; break; }
    if (!same) { cont.innerHTML = vms.map(cardHtml).join(""); cardGids = vms.map(v => v.tk.gid); }
    for (let i = 0; i < vms.length; i++) {
      sampleSpeed(vms[i].tk.gid, vms[i].spd);
      if (vms[i].st === "active" && vms[i].spd > 0) { try { localStorage.setItem("spd_" + vms[i].tk.gid, String(vms[i].spd)); } catch (e) {} }
      fillCard(cont.children[i], vms[i]);
    }
    if (swipeGid) { const w = wrapOf(swipeGid); if (w) setSwipe(w, true, true); else swipeGid = ""; }
  }

  // ---------- F8 完成轻震：活动集合里消失的 gid 经 tellStopped 核对为 complete 才震 ----------
  // 暂停/删除同样会让 gid 从 active 消失，直接按「消失」震会误报；故只在引擎侧确认为
  // status=complete 时给一次 done（与 F3 前台服务的 completedNames 判据一致）。
  let hapticPrevActive = null, hapticDoneBusy = false;
  function hapticDoneCheck(list) {
    const now = new Set();
    (list || []).forEach(tk => { if (tk && tk.status === "active") now.add(tk.gid); });
    const prev = hapticPrevActive;
    hapticPrevActive = now;
    if (!prev || hapticDoneBusy || !hapticOn() || !shellFn("vibrate")) return;
    const gone = [];
    prev.forEach(g => { if (!now.has(g)) gone.push(g); });
    if (!gone.length) return;
    hapticDoneBusy = true;                // 同一窗口只挂一次核对（tellStopped 只读）
    try {
      Promise.resolve(rpc("aria2.tellStopped")).then(arr => {
        if ((arr || []).some(tk => tk && tk.status === "complete" && gone.indexOf(tk.gid) >= 0)) haptic("done");
      }).catch(() => { }).then(() => { hapticDoneBusy = false; });
    } catch (e) { hapticDoneBusy = false; }
  }
  // ---------- 渲染节流（§6.0：可见 ≥1s / 后台 ≥5s；手势进行中延迟到 touchend）----------
  function renderTasks(tasks) {
    tasks = tasks || [];
    // 切换分段瞬间仍在途的旧分段响应：状态与当前分段不符则丢弃（WS 快照在入口已按当前分段过滤）
    if (tasks.length && tasks.some(tk => !statusMatches(tk.status))) return;
    if (!firstPaint[activeTab] && !tasks.length && Date.now() - switchedAt < 450) return;   // 空列表的在途响应同理，不提前结束骨架屏
    lastTasks = tasks;
    if (touching) { pendTasks = tasks; return; }
    if (!firstPaint[activeTab]) {
      // 骨架屏期间数据到达：立即出卡片（不等节流窗），但骨架屏至少停留 400ms 防闪烁
      // （丢弃此前节流窗遗留的延后绘制——后台时该窗可达 5s，否则骨架屏会被它拖住）
      const rest = SKEL_MIN - (Date.now() - skelAt);
      if (rest > 0) {
        if (drawTimer) clearTimeout(drawTimer);
        drawTimer = setTimeout(() => { drawTimer = null; draw(lastTasks, true); }, rest);
        return;
      }
      draw(lastTasks, true);
      return;
    }
    const wait = (document.hidden ? 5000 : 1000) - (Date.now() - lastDraw);
    if (wait > 0) {
      if (!drawTimer) drawTimer = setTimeout(() => { drawTimer = null; draw(lastTasks, true); }, wait);
      return;
    }
    draw(lastTasks, true);
  }
  function flushPending() {
    if (pendTasks == null) return;
    const p = pendTasks; pendTasks = null;
    renderTasks(p);
  }
  // fromData=true 表示本次绘制携带该分区的真实数据（骨架屏 → 卡片/空态）；否则仅按已知状态重绘
  function draw(tasks, fromData) {
    lastDraw = Date.now();
    syncPlatform();
    if (detGid) updateDetail();          // 详情页跟随列表节流原地刷新（2s 轮询写入 detailCache 后经 refresh 到达这里）
    if (setOpen) syncSetMirrors();       // 设置二级页的只读镜像（升级结果/进度/说明、NAT、版本、关联按钮态）不随底部分页门控
    if (curTab !== "tasks") return;
    renderChrome();
    const list = applySort(tasks || []);
    if (fromData && activeTab === "active") hapticDoneCheck(list);   // F8：完成轻震（仅活动页比对）
    const pending = !fromData && !firstPaint[activeTab];     // 该分段尚无数据到达 → 骨架屏
    if (fromData) firstPaint[activeTab] = true;
    R.skel.classList.toggle("m-hide", !pending);
    R.empty.classList.toggle("m-hide", pending || list.length > 0);
    R.cards.classList.toggle("m-hide", pending || list.length === 0);
    if (pending) return;
    if (!list.length) { cardGids = []; R.cards.innerHTML = ""; swipeGid = ""; }
    else renderCards(list);
    renderBatchSum();
    // 手势引导：首个非空列表提示一次（本地记忆）
    if (!hintDone && list.length) {
      hintDone = true;
      try {
        if (!localStorage.getItem("xd-m-hint")) { mToast(t("m.gesture.swipe_hint")); localStorage.setItem("xd-m-hint", "1"); }
      } catch (e) { mToast(t("m.gesture.swipe_hint")); }
    }
  }

  // ---------- 顶栏状态：分段计数 / 全局速度条（迷你曲线）/ 「我的」红点 ----------
  function tabCounts() {
    const c = {};
    if (wsTasks && Date.now() - lastWsAt < 3000) {
      for (const tk of wsTasks) {
        const s = tk.status;
        const k = s === "active" ? "active" : s === "paused" ? "waiting" : (s === "complete" || s === "error" || s === "done") ? "stopped" : "";
        if (k) c[k] = (c[k] || 0) + 1;
      }
    } else if (gStat && Date.now() - gStatAt < 6000) {
      c.active = Number(gStat.numActive) || 0; c.waiting = Number(gStat.numWaiting) || 0; c.stopped = Number(gStat.numStopped) || 0;
    } else if (firstPaint[activeTab]) {
      c[activeTab] = lastTasks.length;      // 无全局数据源时仅当前分段可知
    }
    return c;
  }
  function pollStat() {
    if (Date.now() - gStatAt < 5000) return;
    gStatAt = Date.now();
    rpc("aria2.getGlobalStat").then(g => { gStat = g; gStatAt = Date.now(); }).catch(() => { gStat = null; });
  }
  function miniSvg(hist) {
    if (hist.length < 2) return "";
    const W = 72, H = 24, max = Math.max.apply(null, hist.concat([1]));
    const step = W / 39, x0 = W - (hist.length - 1) * step;
    const pts = hist.map((v, i) => (x0 + i * step).toFixed(1) + "," + (H - 2 - (v / max) * (H - 4)).toFixed(1));
    return '<polyline points="' + pts.join(" ") + '" fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke"></polyline>';
  }
  function renderChrome() {
    R.seg.querySelectorAll(".m-segb").forEach(b => b.classList.toggle("on", b.dataset.tab === activeTab));
    const c = tabCounts();
    R.seg.querySelectorAll(".m-segc").forEach(s => {
      const n = c[s.dataset.n], has = n != null;
      s.hidden = !has;
      if (has) s.textContent = n > 999 ? "999+" : String(n);
    });
    // 全局速度：WS 全量快照 → aria2.getGlobalStat → 当前分段兜底
    let sp = -1;
    if (wsTasks && Date.now() - lastWsAt < 3000) { sp = 0; for (const tk of wsTasks) if (tk.status === "active") sp += Number(tk.downloadSpeed) || 0; }
    else if (gStat && Date.now() - gStatAt < 6000) sp = Number(gStat.downloadSpeed) || 0;
    if (sp < 0) {
      sp = 0; for (const tk of lastTasks) if (tk.status === "active") sp += Number(tk.downloadSpeed) || 0;
      if (!document.hidden) pollStat();
    }
    gHist.push(sp); if (gHist.length > 40) gHist.splice(0, gHist.length - 40);
    R.spdVal.textContent = sp > 0 ? perSec(sp) : "—";
    R.spdMini.innerHTML = miniSvg(gHist);
    // 「我的」入口红点：升级横幅可见即提示（§9）；用户正停留在「我的」页时不显示（提示对象就是当前页）
    const ub = document.getElementById("updateBanner");
    R.navMineDot.classList.toggle("m-hide", !(ub && ub.style.display !== "none") || curTab === "mine");
    if (setOpen) syncSetMirrors();
  }
  function syncPlatform() {
    // nxdPlatform 由壳在页面加载后注入：每次渲染对齐 body 类，不缓存
    const on = isAndroid();
    if (document.body.classList.contains("xd-android") !== on) document.body.classList.toggle("xd-android", on);
  }

  // ---------- 「我的」页（分组列表 + 升级横幅 + 版本号）----------
  function renderMine() {
    if (!built) return;
    R.mineList.querySelectorAll(".m-nav-row").forEach(b => {
      const g = b.dataset.s;
      b.querySelector(".m-row-lab").textContent = g === "migrate" ? t("m.mig.title") : navText(g);
      let val = "";
      if (g === "appearance") {
        const sl = document.getElementById("set-lang"), o = sl && sl.selectedOptions && sl.selectedOptions[0];
        val = o ? String(o.textContent).trim() : "";
      } else if (g === "upgrade" || g === "about") {
        const bv = document.getElementById("brand-ver");
        val = bv ? String(bv.textContent).trim() : "";
      }
      b.querySelector(".m-row-val").textContent = val;
    });
    R.fbRow.querySelector(".m-row-lab").textContent = t("misc.feedback");
    // 版本号取标题栏 #brand-ver（getInfo 后为 vX.Y.Z）；缺节点时退回页脚 #ver
    const bv0 = document.getElementById("brand-ver"), ver = document.getElementById("ver");
    R.mineVer.textContent = bv0 ? "v" + String(bv0.textContent).trim().replace(/^v+/i, "") : (ver ? String(ver.textContent).trim().split("·")[0].trim() : "");
  }

  // ---------- 任务操作（RPC 与桌面完全一致）----------
  function toggleTask(tk) {
    const m = tk.status === "active" ? "aria2.pause" : "aria2.unpause";   // unpause 对 error 任务 = 重试
    haptic(tk.status === "active" ? "pause" : "resume");                 // F8：关键操作触觉反馈
    lastNet = 0;
    Promise.resolve(rpc(m, [tk.gid])).then(() => refresh(), () => refresh());
  }
  function openPath(p, isDir) {
    if (!p) return;
    // 与桌面右键菜单同口径：打开目录传 {mode:"dir"}，打开文件仅传路径
    rpc("xdownload.openPath", isDir ? [p, { mode: "dir" }] : [p]).catch(err => mToast(t("m.open_fail") + err));
  }
  function openFile(tk) {
    const p = (tk.files && tk.files[0] && tk.files[0].fullPath) || "";
    if (!p) { mToast(t("m.open_fail")); return; }
    openPath(p);
  }

  // ---------- 批量多选（§6.2：长按进入；全选/暂停/继续/删除 + 已选计数 + 聚合摘要）----------
  function enterBatch(gid) {
    batchOn = true;
    swipeClose();
    if (gid && taskOf(gid)) selectedGids.add(gid);
    // 触感反馈：仅在存在真实用户激活时调用（无激活时 Chromium 会拦截并在控制台报错）
    try { if (navigator.vibrate && (!navigator.userActivation || navigator.userActivation.isActive)) navigator.vibrate(12); } catch (e) {}
    updateSelUI();
    R.batchbar.classList.remove("m-hide");
    R.cards.classList.add("batch");
    renderBatchBar();
    renderCards(applySort(lastTasks));
  }
  function exitBatch() {
    if (!batchOn) return;
    batchOn = false; batchPending = false;
    selectedGids.clear(); updateSelUI();
    R.batchbar.classList.add("m-hide");
    R.cards.classList.remove("batch");
    renderCards(applySort(lastTasks));
  }
  function batchRun(method, tipKey) {
    if (!selectedGids.size) return;
    haptic(method === "aria2.pause" ? "pause" : "resume");   // F8：批量暂停/继续同样给一次轻震
    batchPending = true;
    Promise.resolve(runBatch(method, tipKey)).then(() => { if (mounted && batchOn && !selectedGids.size) exitBatch(); }, () => {});
  }
  function batchDelete() {
    const gids = Array.from(selectedGids);
    if (!gids.length) return;
    batchPending = true; batchDelMode = true; batchPaths.clear();
    const names = [];
    gids.forEach(g => {
      const tk = taskOf(g);
      if (!tk) return;
      const f0 = (tk.files && tk.files[0]) || {};
      names.push(String(f0.path || g));
      if (f0.fullPath) batchPaths.set(g, f0.fullPath);
    });
    setDelTitle(t("task.remove") + " × " + gids.length);
    document.getElementById("del-name").textContent = names.length > 1 ? names[0] + " " + t("batch.and_more").replace("%s", names.length - 1) : (names[0] || "");
    dlgDel.showModal();     // 复用桌面「仅删记录 / 记录+文件 / 取消」三选确认
  }
  function renderBatchBar() {
    if (!batchOn) return;
    R.batchN.textContent = t("m.batch.selected").replace("%s", selectedGids.size);
    const all = lastTasks.length > 0 && lastTasks.every(tk => selectedGids.has(tk.gid));
    R.batchAll.setAttribute("aria-pressed", all ? "true" : "false");
    R.batchPause.classList.toggle("m-hide", activeTab !== "active");     // 「等待」页无暂停语义
    R.batchResume.classList.toggle("m-hide", activeTab !== "waiting");
    renderBatchSum();
  }
  function renderBatchSum() {
    if (!batchOn || !built) return;
    const sel = applySort(lastTasks).filter(tk => selectedGids.has(tk.gid));
    if (!sel.length) { R.batchSum.classList.add("m-hide"); R.batchSum.innerHTML = ""; return; }
    const vs = sel.map(vmOf);
    const sz = v => v.total > 0 ? v.total : v.done;
    const sum = f => vs.reduce((a, v) => a + f(v), 0);
    let html = "<div>" + escapeHtml(t("agg.total")) + "  " + fmtSize(sum(sz)) + " · " + escapeHtml(perSec(sum(v => v.spd))) + "</div>";
    if (vs.length >= 2) html += "<div>" + escapeHtml(t("agg.avg").replace("%s", vs.length)) + "  " + fmtSize(sum(sz) / vs.length) + " · " + escapeHtml(perSec(sum(v => v.spd) / vs.length)) + "</div>";
    if (R.batchSum.innerHTML !== html) R.batchSum.innerHTML = html;
    R.batchSum.classList.remove("m-hide");
  }

  // ---------- 手势：下拉刷新 / 左滑操作 / 长按多选（touch 实现；touch-action: pan-y 保留纵向原生滚动）----------
  function wrapOf(gid) { for (const w of Array.from(R.cards.children)) if (w.dataset.gid === gid) return w; return null; }
  function setSwipe(wrap, open, instant) {
    const card = wrap && wrap.lastElementChild;
    if (!card) return;
    const x = open ? -(Number(wrap.dataset.w) || SWIPE_W) : 0;
    wrap.dataset.sw = String(x);
    if (instant) {
      card.style.transition = "none"; card.style.transform = "translateX(" + x + "px)";
      void card.offsetWidth; card.style.transition = "";
    } else card.style.transform = "translateX(" + x + "px)";
  }
  function swipeClose() {
    swipeGid = "";
    if (!built) return;
    for (const w of Array.from(R.cards.children)) if (Number(w.dataset.sw)) setSwipe(w, false, false);
  }
  function closeOtherSwipes(gid) {
    for (const w of Array.from(R.cards.children)) if (w.dataset.gid !== gid && Number(w.dataset.sw)) setSwipe(w, false, false);
  }
  // 移动端 toast 统一入口：记录「#toast 节点由移动层首次创建」——桌面 toast() 是首次调用才惰性创建该节点，
  // 卸载时若它确由移动层创建则移除，保证回到桌面后 body 子节点集合与挂载前完全一致
  let mToastOwn = false;
  function mToast(msg) { if (!document.getElementById("toast")) mToastOwn = true; toast(msg); }
  function setPull(px) {
    R.inner.style.transform = px > 0.5 ? "translateY(" + px.toFixed(1) + "px)" : "";
    if (!ptrLoading) R.ptrTxt.textContent = px >= PTR_ARM ? t("m.refresh.doing") : t("m.refresh");
    R.ptr.classList.toggle("armed", px >= PTR_ARM);
  }
  function startPtr() {
    ptrLoading = true;
    R.ptr.classList.add("loading");
    R.ptrTxt.textContent = t("m.refresh.loading");
    R.inner.classList.remove("drag");
    R.inner.style.transform = "translateY(40px)";     // 加载态固定高度保持指示器可见
    lastNet = 0;
    const t0 = Date.now();
    Promise.resolve(refresh()).catch(() => {}).then(() => {
      setTimeout(() => { if (!mounted) return; ptrLoading = false; R.ptr.classList.remove("loading"); setPull(0); }, Math.max(500, 700 - (Date.now() - t0)));
    });
  }
  function onTS(e) {
    if (!mounted || e.touches.length !== 1) { ptrSt = null; return; }
    const tp = e.touches[0];
    const card = e.target.closest ? e.target.closest(".m-card") : null;
    touching = true;
    const wrap = card ? card.parentElement : null;
    ptrSt = { x0: tp.clientX, y0: tp.clientY, lock: "", card, gid: wrap ? wrap.dataset.gid : "", base: wrap ? (Number(wrap.dataset.sw) || 0) : 0, cur: 0, pull: 0, vy0: null, lp: 0, moved: false };
    // 长按 480ms → 进入批量多选（§6.2）
    if (card && !batchOn) {
      ptrSt.lp = setTimeout(() => {
        const g = ptrSt;
        if (g && !g.moved && g.card && !g.lock) { noClickUntil = Date.now() + 700; gestureClick = 1; enterBatch(g.gid); g.lock = "lp"; }
      }, 480);
    }
  }
  function onTM(e) {
    const g = ptrSt;
    if (!g) return;
    const tp = e.touches[0];
    if (!tp) return;
    const dx = tp.clientX - g.x0, dy = tp.clientY - g.y0;
    if (!g.lock) {
      if (Math.abs(dx) < 8 && Math.abs(dy) < 8) return;
      g.moved = true;
      g.lock = Math.abs(dx) > Math.abs(dy) * 1.2 ? "h" : "v";
      if (g.lp) { clearTimeout(g.lp); g.lp = 0; }
      if (g.lock === "h" && g.card && !batchOn) { g.card.parentElement.classList.add("swiping"); closeOtherSwipes(g.gid); }
    }
    if (g.lock === "lp") return;
    if (g.lock === "h") {
      if (!g.card || batchOn) return;
      if (e.cancelable) e.preventDefault();
      const W = Number(g.card.parentElement.dataset.w) || SWIPE_W;
      let x = g.base + dx;
      if (x > 0) x *= 0.3;                        // 回拉橡皮筋
      if (x < -W) x = -W + (x + W) * 0.3;         // 过拉橡皮筋
      g.cur = x;
      g.card.style.transform = "translateX(" + x.toFixed(1) + "px)";
    } else if (g.lock === "v") {
      if (ptrLoading || batchOn) return;
      if (R.scroll.scrollTop > 0) { g.vy0 = null; if (g.pull) { g.pull = 0; setPull(0); } return; }
      if (g.vy0 == null) g.vy0 = tp.clientY;      // 滚到顶后才开始计量下拉位移
      const dy2 = tp.clientY - g.vy0;
      if (dy2 <= 0) { if (g.pull) { g.pull = 0; setPull(0); } return; }
      if (e.cancelable) e.preventDefault();
      R.inner.classList.add("drag");
      g.pull = dy2 * 0.5;                         // 0.5 阻尼
      setPull(g.pull);
    }
  }
  function onTE() {
    const g = ptrSt;
    ptrSt = null;
    if (!g) return;
    if (g.lp) { clearTimeout(g.lp); g.lp = 0; }
    try {
      if (g.lock === "h" && g.card && !batchOn) {
        const wrap = g.card.parentElement, W = Number(wrap.dataset.w) || SWIPE_W;
        wrap.classList.remove("swiping");
        const open = g.cur < -W / 2;
        setSwipe(wrap, open, false);
        swipeGid = open ? g.gid : "";
        if (Math.abs(g.cur - g.base) > 4) { noClickUntil = Date.now() + 400; gestureClick = 1; }
      } else if (g.lock === "v") {
        R.inner.classList.remove("drag");
        if (g.pull >= PTR_ARM) startPtr(); else setPull(0);
      }
    } finally {
      touching = false;
      if (gestureClick) setTimeout(() => { gestureClick = 0; }, 400);   // 合成 click 紧随 touchend；之后到达的都是新手势
      flushPending();
    }
  }
  function onCardClick(e) {
    const wrap = e.target.closest(".m-cardwrap");
    if (!wrap) return;
    if (Date.now() < noClickUntil) { e.preventDefault(); e.stopPropagation(); return; }   // 手势/长按后的合成 click 不当作点击
    const gid = wrap.dataset.gid, tk = taskOf(gid);
    const btn = e.target.closest("[data-act]");
    if (btn) {
      e.stopPropagation();
      if (!tk) return;
      if (btn.dataset.act === "toggle") { setSwipe(wrap, false, false); if (swipeGid === gid) swipeGid = ""; toggleTask(tk); }
      else if (btn.dataset.act === "del") { setSwipe(wrap, false, false); if (swipeGid === gid) swipeGid = ""; askDel(tk); }
      else if (btn.dataset.act === "open") openFile(tk);
      else if (btn.dataset.act === "menu") openCardMenu(tk);
      return;
    }
    if (!e.target.closest(".m-card")) return;
    if (batchOn) {
      if (tk) { if (selectedGids.has(gid)) selectedGids.delete(gid); else selectedGids.add(gid); updateSelUI(); renderBatchBar(); renderCards(applySort(lastTasks)); }
      return;
    }
    if (swipeGid) { swipeClose(); return; }       // 有展开卡片时，首次点击先收起
    openDetail(gid);
  }
  // ---------- 任务详情全屏页（§6.3；数据源复用桌面 detailCache / startDetailLoop / speedSvg / segBarHtml）----------
  function detSrc(gid, d) {
    const dir = String(d.dir || ""), out = String(d.out || "");
    return { gid, status: d.status || "", totalLength: d.totalLength, completedLength: d.completedLength, downloadSpeed: d.downloadSpeed,
      created: d.created, elapsed: d.elapsed, errorMessage: d.errorMessage || "",
      files: [{ path: out || gid, fullPath: dir ? dir.replace(/[\\/]+$/, "") + "/" + out : "" }] };
  }
  function kvRow(id, key, ddHtml) {
    return '<div class="m-kv-row" id="m-det-r-' + id + '"><dt>' + escapeHtml(t(key)) + '</dt><dd id="m-det-' + id + '">' + (ddHtml || "") + '</dd></div>';
  }
  function buildDetail() {
    const eh = k => escapeHtml(t(k));
    R.detBody.innerHTML =
      '<div class="m-hero st-other"><div class="m-big-ring"><svg viewBox="0 0 168 168" aria-hidden="true"><circle class="m-bt" cx="84" cy="84" r="76"></circle>' +
        '<g class="m-rrot"><circle class="m-bp" cx="84" cy="84" r="76"></circle></g></svg>' +
        '<div class="m-big-in"><b class="m-big-pct">0%</b><span class="m-big-sub"></span></div></div>' +
        '<div class="m-hero-meta"><span id="m-det-eta"></span><span id="m-det-size"></span></div></div>' +
      '<div class="m-acts" id="m-det-acts">' +
        '<button type="button" class="m-btn m-btn-pri" id="m-det-toggle" data-a="toggle"></button>' +
        '<button type="button" class="m-btn m-hide" data-a="openfile">' + eh("ctx.open_file") + '</button>' +
        '<button type="button" class="m-btn" data-a="opendir">' + eh("task.detail_open_dir") + '</button>' +
        '<button type="button" class="m-btn m-btn-pri send-phone m-hide" data-a="send">' + eh("task.send_to_phone") + '</button>' +
        '<button type="button" class="m-btn m-btn-danger" data-a="del">' + eh("task.remove") + '</button></div>' +
      '<section class="m-sec"><h3 class="m-sechd">' + eh("task.detail_speed_curve") + '</h3><div class="m-chart" id="m-det-chart"></div></section>' +
      '<section class="m-sec"><dl class="m-kv">' +
        kvRow("url", "task.detail_url", '<code class="td-uri"></code><button type="button" class="m-btn-mini" data-a="copy">' + eh("task.detail_copy") + '</button>') +
        kvRow("dir", "task.detail_dir", '<code class="td-uri"></code><button type="button" class="m-btn-mini" data-a="opendir">' + eh("task.detail_open_dir") + '</button>') +
        kvRow("created", "task.detail_created") + kvRow("elapsed", "task.detail_elapsed") + kvRow("remaining", "task.detail_remaining") + kvRow("avg", "task.detail_avg_speed") +
        '<div class="m-kv-row m-hide" id="m-det-r-seeds"><dt>' + eh("task.detail_seeds") + '</dt><dd id="m-det-seeds"></dd></div>' +
        '<div class="m-kv-row m-hide" id="m-det-r-peers"><dt>' + eh("task.detail_peers") + '</dt><dd id="m-det-peers"></dd></div>' +
        '<div class="m-kv-row m-hide" id="m-det-r-seg"><dt>' + eh("task.detail_segments") + '</dt><dd id="m-det-seg"></dd></div>' +
      '</dl></section>' +
      '<section class="m-sec"><h3 class="m-sechd">' + escapeHtml(t("m.hash.title")) + '</h3><dl class="m-kv" id="m-det-hash"></dl></section>' +
      '<section class="m-sec m-hide" id="m-det-files-sec"><h3 class="m-sechd">' + eh("task.detail_files") + '</h3><ul class="m-files" id="m-det-files"></ul></section>' +
      '<section class="m-sec"><h3 class="m-sechd">' + eh("task.detail_conns") + '</h3><div id="m-det-conns"></div></section>';
  }
  function hashHtml(gid, actual) {
    const g = escapeHtml(gid), dt = '<dt>' + escapeHtml(t("m.hash.title")) + '</dt>';
    if (!actual) return '<div class="m-kv-row">' + dt + '<dd><span class="td-nodata">' + escapeHtml(t("m.hash.none_hint")) + '</span>' +
      '<input type="text" class="hash-input" id="hash-in-' + g + '" disabled style="flex:1 1 100%;min-width:0"></dd></div>';
    return '<div class="m-kv-row">' + dt + '<dd><code class="td-uri hash-actual" title="' + escapeHtml(actual) + '">' + escapeHtml(actual) + '</code>' +
      '<input type="text" class="hash-input" id="hash-in-' + g + '" placeholder="' + escapeHtml(t("m.hash.expected_ph")) + '" style="flex:1 1 100%;min-width:0" spellcheck="false" autocapitalize="off" autocomplete="off">' +
      '<span class="hash-result" id="hash-res-' + g + '"></span></dd></div>';
  }
  // R-20261205-011 同款即时判定（桌面 updateHashResult 的移动端词条版：m.hash.*）
  function mHashResult(gid, actual) {
    const res = document.getElementById("hash-res-" + gid), inp = document.getElementById("hash-in-" + gid);
    if (!res || !inp) return;
    const v = normalizeHash(inp.value);
    if (!v) { res.textContent = ""; res.className = "hash-result"; return; }
    if (!/^[0-9a-f]{32,64}$/.test(v)) { res.textContent = t("m.hash.bad_format"); res.className = "hash-result bad"; return; }
    if (v === normalizeHash(actual)) { res.textContent = t("m.hash.ok"); res.className = "hash-result ok"; }
    else { res.textContent = t("m.hash.mismatch"); res.className = "hash-result mismatch"; }
  }
  // 连接列表：健康度色点 + 地址 + 来源 + 状态徽标 + 下行速度；点开看全字段（展开态按行键保留）
  function connsHtml(conns) {
    if (!conns.length) return '<p class="m-conns-none">' + escapeHtml(t("conn.none")) + '</p>';
    const cnt = { good: 0, fine: 0, slow: 0, idle: 0, fail: 0 };
    let sum = 0;
    for (const c of conns) { cnt[c.level] = (cnt[c.level] || 0) + 1; sum += (c.score || 0); }
    const avg = Math.round(sum / conns.length);
    let html = '<div class="conn-summary">' + escapeHtml(t("conn.health_avg")) +
      ' <b class="conn-score lvl-' + scoreLevel(avg) + '">' + avg + '</b><span class="conn-chips">' +
      ["good", "fine", "slow", "idle", "fail"].map(l => '<span class="conn-chip lvl-' + l + '">' + escapeHtml(t("conn.level_" + l)) + ' ' + (cnt[l] || 0) + '</span>').join("") + '</span></div>';
    const full = [
      ["conn.col_source", c => shortSrc(c) || "—"],
      ["conn.col_health", c => (c.score || 0) + " · " + t("conn.level_" + c.level)],
      ["conn.col_age", c => mFmtDur(Math.round(c.ageSec || 0))],
      ["conn.col_down", c => c.downBps > 0 ? perSec(c.downBps) : "—"],
      ["conn.col_downbytes", c => fmtSize(c.bytesDown || 0)],
      ["conn.col_up", c => c.upBps > 0 ? perSec(c.upBps) : "—"],
      ["conn.col_upbytes", c => fmtSize(c.bytesUp || 0)],
      ["conn.col_note", c => connNote(c) || "—"]
    ];
    conns.forEach((c, i) => {
      const key = i + "|" + String(c.addr || ""), open = detOpen.has(key);
      html += '<button type="button" class="m-conn' + (open ? " open" : "") + '" data-k="' + escapeHtml(key) + '" aria-expanded="' + (open ? "true" : "false") + '">' +
        '<span class="m-dot lvl-' + escapeHtml(c.level || "idle") + '"></span>' +
        '<span class="m-conn-main"><span class="m-conn-addr">' + escapeHtml(c.addr || "—") + '</span><span class="m-conn-src">' + escapeHtml(shortSrc(c) || "") + '</span></span>' +
        '<span class="m-conn-st"><span class="conn-badge st-' + escapeHtml(c.state) + '">' + escapeHtml(t("conn.state_" + c.state)) + '</span></span>' +
        '<span class="m-conn-dl">' + (c.downBps > 0 ? escapeHtml(perSec(c.downBps)) : "—") + '</span></button>';
      if (open) html += '<div class="m-conn-full"><dl class="m-kv">' + full.map(([k, f]) => '<div class="m-kv-row"><dt>' + escapeHtml(t(k)) + '</dt><dd>' + escapeHtml(f(c)) + '</dd></div>').join("") + '</dl></div>';
    });
    return html;
  }
  function updateDetail() {
    if (!detGid) return;
    const gid = detGid, d = detailCache[gid] || {}, q = sel => R.detBody.querySelector(sel);
    const v = vmOf(taskOf(gid) || detSrc(gid, d));
    q(".m-hero").className = "m-hero st-" + v.stCls;
    q(".m-bp").style.strokeDashoffset = (BIG_C * (1 - (v.st === "complete" ? 1 : v.pct / 100))).toFixed(2);
    q(".m-big-pct").textContent = v.pct + "%";
    q(".m-big-sub").textContent = v.st === "active" ? (v.spd > 0 ? "↓ " + perSec(v.spd) : "") :
      v.st === "paused" ? t("m.card.paused") : v.st === "complete" ? t("m.tab.done") : v.st === "error" ? t("m.card.failed") : "";
    const el = Number(d.elapsed) || v.elapsedSec;
    q("#m-det-eta").textContent = v.st === "active" && v.eta > 0 ? t("task.detail_remaining") + " " + mFmtDur(v.eta) : t("task.detail_elapsed") + " " + mFmtDur(el);
    q("#m-det-size").textContent = v.total > 0 ? fmtSize(v.done) + " / " + fmtSize(v.total) : fmtSize(v.done) + " · " + t("m.card.unknown");
    const tog = q("#m-det-toggle"), gw = isGateway();
    tog.classList.toggle("m-hide", v.st === "complete");
    tog.textContent = v.st === "active" ? t("task.pause") : v.st === "error" ? t("m.card.retry") : t("task.resume");
    // 桥契约：harmony-gw → 「回传到手机」；desktop / android → 「打开文件 / 打开目录」
    q('[data-a="openfile"]').classList.toggle("m-hide", gw || v.st !== "complete");
    R.detBody.querySelectorAll('[data-a="opendir"]').forEach(b => b.classList.toggle("m-hide", gw));
    const snd = q('[data-a="send"]');
    snd.classList.toggle("m-hide", !gw || v.st !== "complete");
    snd.dataset.gid = gid; snd.dataset.fname = v.name;
    q("#m-det-chart").innerHTML = speedSvg(gid);
    detUri = String((d.uris && d.uris[0]) || "");
    detDir = String(d.dir || v.full.replace(/[\\/][^\\/]*$/, "") || "");
    q("#m-det-url code").textContent = detUri || "—";
    q("#m-det-dir code").textContent = detDir || "—";
    q("#m-det-created").textContent = d.created ? new Date(Number(d.created) * 1000).toLocaleString() : "—";
    q("#m-det-elapsed").textContent = mFmtDur(el);
    q("#m-det-remaining").textContent = Number(d.remaining) > 0 ? mFmtDur(d.remaining) : "—";
    q("#m-det-avg").textContent = Number(d.avgSpeed) > 0 ? perSec(Number(d.avgSpeed)) : "—";
    const bt = d.isBT && d.bt ? d.bt : null;
    q("#m-det-r-seeds").classList.toggle("m-hide", !bt);
    q("#m-det-r-peers").classList.toggle("m-hide", !bt);
    if (bt) {
      q("#m-det-seeds").textContent = String(bt.seeds != null ? bt.seeds : "—");
      q("#m-det-peers").textContent = String(bt.peers != null ? bt.peers : "—");
    }
    const seg = d.segments || null;
    q("#m-det-r-seg").classList.toggle("m-hide", !seg);
    if (seg) q("#m-det-seg").innerHTML = (seg.done != null && seg.total != null ? escapeHtml(seg.done + " / " + seg.total + " ") : "") + segBarHtml(Array.isArray(seg.list) ? seg.list : null);
    // 校验对比：已算哈希变化时才重建（期望值 localStorage 回填，输入不被轮询打断）
    const actual = taskHash(d), sig = actual ? "y:" + actual : "n";
    if (sig !== detHashSig) {
      detHashSig = sig;
      q("#m-det-hash").innerHTML = hashHtml(gid, actual);
      const hi = q("#m-det-hash .hash-input:not([disabled])");
      if (hi) {
        try { hi.value = localStorage.getItem("xd-expected-hash-" + gid) || ""; } catch (e) {}
        hi.oninput = () => { try { localStorage.setItem("xd-expected-hash-" + gid, hi.value); } catch (e) {} mHashResult(gid, actual); };
        mHashResult(gid, actual);
      }
    }
    const files = bt && Array.isArray(bt.files) ? bt.files : null;
    q("#m-det-files-sec").classList.toggle("m-hide", !files || !files.length);
    detFilesAll = files || [];
    if (files && files.length) {
      // 签名只含结构性字段：completed 每轮都变，会让勾选态被重绘覆盖、焦点丢失。
      const fs = files.map(f => (f.index != null ? f.index : "") + "|" + (f.path || "") + "|" + (f.length || "") + "|" + (f.selected !== false)).join(",");
      if (fs !== detFilesSig) {
        detFilesSig = fs;
        // BT 文件选择（1.4.12）：每条带勾选框，改动即调用 xdownload.selectFiles；
        // 后端返回 index/selected；旧后端缺字段时按数组位置与"全选"降级。
        q("#m-det-files").innerHTML = files.slice(0, 200).map((f, i) => {
          const idx = (f.index != null ? f.index : i);
          const sel = f.selected !== false;
          return '<li class="m-file"><label class="m-file-l"><input type="checkbox" data-file-idx="' + idx + '"' + (sel ? " checked" : "") + '>' +
            '<span class="td-fname">' + escapeHtml(f.path || "") + '</span></label>' +
            '<span class="td-fsize">' + fmtSize(f.completed) + " / " + fmtSize(f.length) + '</span></li>';
        }).join("") +
          (files.length > 200 ? '<li><span class="td-fname">…</span></li>' : "");
      }
    }
    q("#m-det-conns").innerHTML = connsHtml(d.connections || []);
  }
  function openDetail(gid) {
    if (!gid || !taskOf(gid)) return;
    if (detGid !== gid) {
      detGid = gid; expandedGid = gid;                 // 复用桌面详情轮询的存活判定（expandedGid）
      detOpen = new Set(); detHashSig = null; detFilesSig = "";
      buildDetail();
      updateDetail();
      R.detBody.scrollTop = 0;
    }
    R.detTitle.textContent = vmOf(taskOf(gid)).name;
    R.detail.classList.add("show");
    try { if (document.activeElement && document.activeElement.blur) document.activeElement.blur(); } catch (e) {}
    startDetailLoop(gid);                             // 2s 连接快照轮询（桌面同款）
    // 首屏不等 2s 定时器：立即拉一次详情
    Promise.resolve(rpc("xdownload.getTaskDetail", [gid])).then(dd => { detailCache[gid] = dd; if (detGid === gid) updateDetail(); }, () => {});
  }
  function closeDetail() {
    if (!detGid) return;
    detGid = ""; expandedGid = null;
    R.detail.classList.remove("show");
    stopDetailLoop();
    lastNet = 0; refresh();
  }
  function onDetClick(e) {
    const conn = e.target.closest(".m-conn");
    if (conn) {
      const k = conn.dataset.k;
      if (detOpen.has(k)) detOpen.delete(k); else detOpen.add(k);
      updateDetail();
      return;
    }
    const act = e.target.closest("[data-a]");
    if (!act || !detGid) return;
    const gid = detGid, tk = taskOf(gid) || detSrc(gid, detailCache[gid] || {});
    const a = act.dataset.a;
    if (a === "toggle") toggleTask(tk);
    else if (a === "openfile") openFile(tk);
    else if (a === "opendir") openPath(detDir, true);
    else if (a === "send") {
      try { window.nxd.downloadTask(gid, act.dataset.fname || ""); act.textContent = t("task.sending"); }
      catch (err) { mToast(t("m.open_fail") + err); }
    }
    else if (a === "del") askDel(tk);
    else if (a === "copy") {
      copyText(detUri); act.textContent = t("task.detail_copied");
      setTimeout(() => { act.textContent = t("task.detail_copy"); }, 1200);
    }
  }

  // ---------- BT 文件选择（1.4.12）：详情页文件勾选 → xdownload.selectFiles ----------
  function onDetFilesChange(e) {
    const cb = e.target && e.target.closest ? e.target.closest("input[data-file-idx]") : null;
    if (!cb || !detGid) return;
    const idxs = [];
    R.detBody.querySelectorAll("#m-det-files input[data-file-idx]").forEach(x => { if (x.checked) idxs.push(Number(x.dataset.fileIdx)); });
    // 列表只渲染前 200 条：未渲染但原本被选中的文件保持选中（selectFiles 是全集语义）
    const shown = new Set(idxs);
    (detFilesAll || []).slice(200).forEach(f => {
      const i = (f.index != null ? f.index : -1);
      if (i >= 0 && f.selected !== false) shown.add(i);
    });
    const finalIdxs = Array.from(shown).sort((a, b) => a - b);
    if (!finalIdxs.length) {
      cb.checked = true; // 不允许全部取消（引擎语义：至少选一个）
      mToast(t("m.files.keep_one"));
      return;
    }
    rpc("xdownload.selectFiles", [{ gid: detGid, indices: finalIdxs }]).then(() => {
      Promise.resolve(rpc("xdownload.getTaskDetail", [detGid])).then(d => { if (d) { detailCache[detGid] = d; updateDetail(); } }, () => {});
    }, err => { cb.checked = !cb.checked; mToast(t("m.files.fail") + ((err && err.message) || err)); });
  }

  // ---------- 排序菜单 sheet（名称/进度/大小/速度/时长；升降序状态与桌面表头共享 sortState）----------
  function openSort() {
    if (R.sortDlg.open) return;
    const row = (k, on, val) => '<button type="button" class="m-opt" role="radio" aria-checked="' + (on ? "true" : "false") + '" data-k="' + k + '"><span>' +
      escapeHtml(t(k ? "m.sort." + k : "m.sort.default")) + '</span><span class="m-opt-val">' + escapeHtml(val) + '</span></button>';
    let html = '<div class="m-handle"></div><h3 class="m-sheet-t">' + escapeHtml(t("m.sort.title")) + '</h3>';
    html += row("", !sortState.key, "");
    for (const k of ["name", "progress", "size", "speed", "elapsed"]) html += row(k, sortState.key === k, sortState.key === k ? t(sortState.dir > 0 ? "m.sort.asc" : "m.sort.desc") : "");
    R.sortDlg.innerHTML = html;
    R.sortDlg.showModal();
  }

  // ---------- 任务中途编辑 sheet（R-20261205-017：换源/请求头/代理，位图进度不丢） ----------
  function openEditSheet(tk) {
    if (!tk || !R.editDlg) return;
    const gid = tk.gid;
    const build = detail => {
      const d = detail || {};
      const uris = String((d.uris && d.uris[0]) || (tk.uris && tk.uris[0]) || "");
      const proxy = String(d.proxy || "");
      R.editDlg.innerHTML =
        '<div class="m-handle"></div><h3 class="m-sheet-t">' + escapeHtml(t("m.edit.title")) + '</h3>' +
        '<label class="m-field-l">' + escapeHtml(t("m.edit.urls")) + '</label>' +
        '<textarea id="m-edit-urls" class="m-input" rows="3" spellcheck="false"></textarea>' +
        '<label class="m-field-l">' + escapeHtml(t("m.edit.header")) + '</label>' +
        '<textarea id="m-edit-header" class="m-input" rows="2" spellcheck="false" placeholder="' +
          escapeHtml(t("m.edit.header_ph")) + '"></textarea>' +
        '<label class="m-field-l">' + escapeHtml(t("m.edit.proxy")) + '</label>' +
        '<input id="m-edit-proxy" class="m-input" type="text" placeholder="' + escapeHtml(t("m.edit.proxy_ph")) + '">' +
        '<label class="m-check"><input id="m-edit-proxy-clear" type="checkbox"> <span>' + escapeHtml(t("m.edit.proxy_clear")) + '</span></label>' +
        '<div class="m-notes">' + escapeHtml(t("m.edit.keep_hint")) + '</div>' +
        '<div class="m-edit-acts"><button type="button" class="m-btn" data-e="cancel">' + escapeHtml(t("task.cancel")) + '</button>' +
        '<button type="button" class="m-btn m-btn-pri" data-e="save">' + escapeHtml(t("m.edit.save")) + '</button></div>';
      R.editDlg.querySelector("#m-edit-urls").value = uris;
      R.editDlg.querySelector("#m-edit-proxy").value = proxy;
      R.editDlg._gid = gid;
      if (!R.editDlg.open) R.editDlg.showModal();
    };
    Promise.resolve(rpc("xdownload.getTaskDetail", [gid])).then(d => build(d), () => build(null));
  }
  function saveEditSheet() {
    const el = R.editDlg;
    if (!el) return;
    const gid = el._gid || "";
    const urls = String((el.querySelector("#m-edit-urls") || {}).value || "")
      .split(/\r?\n/).map(s => s.trim()).filter(Boolean);
    const htxt = String((el.querySelector("#m-edit-header") || {}).value || "").trim();
    const proxy = String((el.querySelector("#m-edit-proxy") || {}).value || "").trim();
    const payload = { gid };
    if (urls.length) payload.urls = urls;
    if (htxt) {
      const h = {};
      htxt.split(/\r?\n/).forEach(line => {
        const i = line.indexOf(":");
        if (i > 0) {
          const k = line.slice(0, i).trim(), v = line.slice(i + 1).trim();
          if (k) h[k] = v;
        }
      });
      if (Object.keys(h).length) payload.header = h;
    }
    const proxyClear = !!(el.querySelector("#m-edit-proxy-clear") || {}).checked;
    if (proxyClear) payload.proxy = "";        // 显式清空任务级代理（回落全局）
    else if (proxy) payload.proxy = proxy;
    rpc("xdownload.updateTask", [payload]).then(() => {
      mToast(t("m.edit.ok"));
      try { el.close(); } catch (e) { }
      lastNet = 0;
      refresh();
    }, e => mToast(t("m.edit.fail") + ((e && e.message) || e)));
  }
  function onEditSheetClick(e) {
    const b = e.target.closest("[data-e]");
    if (!b) { if (e.target === R.editDlg) R.editDlg.close(); return; }
    if (b.dataset.e === "cancel") { R.editDlg.close(); return; }
    saveEditSheet();
  }

  // ---------- 卡片 ⋮ 菜单（MOBUI-P2-20261211，§6.2：详情/复制链接/暂停·继续/打开文件/打开目录/删除） ----------
  function openCardMenu(tk) {
    if (!tk || !R.menuDlg) return;
    const v = vmOf(tk);
    const rows = [];
    rows.push(["detail", t("m.menu.detail")]);
    rows.push(["edit", t("m.menu.edit")]);
    rows.push(["copy", t("m.menu.copy")]);
    rows.push(["toggle", v.st === "active" ? t("task.pause") : v.st === "error" ? t("m.card.retry") : t("task.resume")]);
    if (v.st === "complete") rows.push(["openfile", t("ctx.open_file")]);
    rows.push(["opendir", t("task.detail_open_dir")]);
    rows.push(["del", t("task.remove")]);
    R.menuDlg.innerHTML = '<div class="m-handle"></div><h3 class="m-sheet-t">' + escapeHtml(v.name) + '</h3>' +
      rows.map(r => '<button type="button" class="m-opt' + (r[0] === "del" ? " m-opt-danger" : "") + '" data-a="' + r[0] + '"><span>' +
        escapeHtml(r[1]) + '</span></button>').join("");
    R.menuDlg._tk = tk;
    if (!R.menuDlg.open) R.menuDlg.showModal();
  }
  function onCardMenuClick(e) {
    const b = e.target.closest(".m-opt[data-a]");
    if (!b || !R.menuDlg) return;
    const tk = R.menuDlg._tk;
    const a = b.dataset.a;
    try { R.menuDlg.close(); } catch (err) { }
    if (!tk) return;
    if (a === "detail") openDetail(tk.gid);
    else if (a === "edit") openEditSheet(tk);
    else if (a === "copy") {
      const u = (tk.uris && tk.uris[0]) || (tk.files && tk.files[0] && (tk.files[0].fullPath || tk.files[0].path)) || "";
      copyText(String(u || ""));
      mToast(t("m.menu.copied"));
    }
    else if (a === "toggle") toggleTask(tk);
    else if (a === "openfile") openFile(tk);
    else if (a === "opendir") openPath(String(tk.dir || ""), true);
    else if (a === "del") askDel(tk);
  }

  // ---------- 新建任务 bottom sheet（§6.4：多行 URL / 保存路径 / 冲突策略 + 剪贴板提示条）----------
  function newConflictOpt() {
    const s = newSheetX && newSheetX.sel;
    return s && s.value ? s.value : null;
  }
  function mountNewSheet(on) {
    const form = document.getElementById("form-new");
    if (!form) return;
    if (on && !newSheetX) {
      const handle = h("div", "m-handle");
      form.prepend(handle);
      const clip = h("button", "m-clip", ICO.clip + '<span class="m-clip-t"></span>');
      clip.type = "button";
      clip.addEventListener("click", onClipPaste);
      form.insertBefore(clip, document.getElementById("urls"));
      // F6（方案 §7 F6 / §6.4）：剪贴板智能提示条——仅在用户主动打开 sheet 时探测一次，点按填入，不静默读取
      const chint = h("button", "m-cliphint m-hide",
        ICO.clip + '<span class="m-cliphint-t"></span><span class="m-cliphint-b"></span>');
      chint.type = "button";
      chint.addEventListener("click", fillClipHint);
      form.insertBefore(chint, document.getElementById("urls"));
      const field = h("div", "m-field", '<span></span><select id="m-new-conflict"><option value=""></option><option value="rename"></option><option value="overwrite"></option><option value="cancel"></option></select>');
      const pr = form.querySelector(".path-row");
      if (pr && pr.nextSibling) form.insertBefore(field, pr.nextSibling); else form.appendChild(field);
      newSheetX = { handle, clip, chint, chintT: chint.querySelector(".m-cliphint-t"), chintB: chint.querySelector(".m-cliphint-b"),
                    field, sel: field.querySelector("select"), lab: field.querySelector("span") };
    } else if (!on && newSheetX) {
      newSheetX.handle.remove(); newSheetX.clip.remove(); newSheetX.chint.remove(); newSheetX.field.remove();
      newSheetX = null; clipHint = "";
      return;
    }
    mNewSheetI18n();
  }
  function mNewSheetI18n() {
    const x = newSheetX;
    if (!x) return;
    x.lab.textContent = t("m.new.conflict");
    const opts = [t("m.new.conflict.default"), t("m.new.conflict.rename"), t("m.new.conflict.overwrite"), t("m.new.conflict.cancel")];
    Array.from(x.sel.options).forEach((o, i) => { if (opts[i] != null) o.textContent = opts[i]; });
    x.clip.querySelector(".m-clip-t").textContent = t("m.clip.paste");
    x.clip.classList.toggle("m-hide", clipBroken);
    // F6：提示条文案「检测到链接：<url 截断>」+ 填入按钮；无检测结果则整条隐藏
    const short = clipHint.length > 80 ? clipHint.slice(0, 77) + "…" : clipHint;
    x.chintT.textContent = clipHint ? t("m.clip.hint") + " " + short : "";
    x.chintB.textContent = t("m.clip.fill");
    x.chint.classList.toggle("m-hide", !clipHint);
  }
  // F6：清空检测态（关闭 sheet / 填入后）
  function clearClipHint() {
    clipHint = "";
    if (newSheetX && newSheetX.chint) newSheetX.chint.classList.add("m-hide");
    if (newSheetX && newSheetX.chintT) newSheetX.chintT.textContent = "";
  }
  function fillClipHint() {
    const ta = document.getElementById("urls");
    const v = clipHint;
    clearClipHint();
    if (!ta || !v) return;
    const cur = ta.value.replace(/\s+$/, "");
    ta.value = cur ? cur + "\n" + v : v;
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  }
  // F6：仅在「用户主动打开新建 sheet + 输入框为空」时读一次剪贴板。
  // 无 Clipboard API / 权限被拒 / 无匹配链接 → 静默（不弹 toast、不报错），绝不后台静默轮询。
  function probeClipHint() {
    clearClipHint();
    const ta = document.getElementById("urls");
    if (!ta || String(ta.value || "").trim()) return;
    let read = null;
    try { read = navigator.clipboard && navigator.clipboard.readText ? navigator.clipboard.readText() : null; } catch (e) { read = null; }
    if (!read) return;
    Promise.resolve(read).then(txt => {
      if (!newSheetX || !dlg.open) return;                       // sheet 已关：丢弃晚到结果
      const ta2 = document.getElementById("urls");
      if (!ta2 || String(ta2.value || "").trim()) return;        // 用户已开始输入：不再打扰
      const lines = String(txt || "").split(/\r?\n/).map(s => s.trim()).filter(Boolean);
      const link = lines.find(s => /(https?:\/\/|magnet:)/i.test(s)) || "";
      if (!link) return;                                         // 剪贴板里没有链接 → 不显示
      clipHint = link;
      mNewSheetI18n();
    }, () => { });                                               // 权限失败：静默
  }
  // 剪贴板：仅在新建 sheet 内、且用户点击提示条时才读取并填入（不做静默读取）
  function onClipPaste() {
    const ta = document.getElementById("urls");
    const deny = () => { clipBroken = true; mNewSheetI18n(); mToast(t("m.clip.denied")); try { ta.focus(); } catch (e) {} };
    let read = null;
    try { read = navigator.clipboard && navigator.clipboard.readText ? navigator.clipboard.readText() : null; } catch (e) { read = null; }
    if (!read) { deny(); return; }
    Promise.resolve(read).then(txt => {
      const lines = String(txt || "").split(/\r?\n/).map(s => s.trim()).filter(Boolean);
      const links = lines.filter(s => /^(https?:\/\/|ftp:\/\/|magnet:|ed2k:)/i.test(s));
      const add = (links.length ? links : lines).join("\n");
      if (!add) { mToast(t("m.clip.empty")); return; }   // 剪贴板可读但为空（与「被拦截」区分提示）
      const cur = ta.value.replace(/\s+$/, "");
      ta.value = cur ? cur + "\n" + add : add;
      ta.dispatchEvent(new Event("input", { bubbles: true }));
    }, deny);
  }
  function openNewSheet(text) {
    const ta = document.getElementById("urls");
    if (!isMobileUI()) {          // 桌面断点：直接打开桌面新建对话框（同 btn-new），预填 url
      if (text) { const cur = ta.value.replace(/\s+$/, ""); ta.value = cur ? cur + "\n" + String(text) : String(text); }
      if (!dlg.open) dlg.showModal();
      return;
    }
    if (curTab !== "tasks") showTab("tasks");
    if (detGid) closeDetail();
    if (batchOn) exitBatch();
    swipeClose();
    mountNewSheet(true);
    if (text) { const cur = ta.value.replace(/\s+$/, ""); ta.value = cur ? cur + "\n" + String(text) : String(text); }
    if (!dlg.open) dlg.showModal();
    // F6：打开后探测一次剪贴板（仅移动端且输入框为空；分享预填时 value 非空 → 自动跳过）
    if (newSheetX) probeClipHint();
  }

  // ---------- 设置二级页（§6.5：克隆桌面 #sec-<group> 并去重 id；值镜像自桌面孪生控件）----------
  function holdRepeat(btn, fn) {          // 长按连发（380ms 后每 90ms 一步）
    let t1 = null, t2 = null;
    const stop = () => { if (t1) { clearTimeout(t1); t1 = null; } if (t2) { clearInterval(t2); t2 = null; } };
    btn.addEventListener("pointerdown", e => { e.preventDefault(); fn(); t1 = setTimeout(() => { t2 = setInterval(fn, 90); }, 380); });
    ["pointerup", "pointerleave", "pointercancel"].forEach(ev => btn.addEventListener(ev, stop));
    btn.addEventListener("contextmenu", e => e.preventDefault());
  }
  function mSave(path, val) {             // 与桌面 saveSetting 同构；移动端结果走 toast 反馈
    const keys = path.split("."), patch = {};
    let o = patch;
    for (let i = 0; i < keys.length - 1; i++) { o[keys[i]] = {}; o = o[keys[i]]; }
    o[keys[keys.length - 1]] = val;
    lastNet = 0;
    Promise.resolve(rpc("xdownload.saveConfig", [patch])).then(() => mToast(t("m.set.saved")), e => mToast(t("m.set.save_fail") + e));
  }
  function mirrorToDesktop(el) {          // 双向一致：移动端改动同步回桌面控件值（切回桌面不丢态）
    const isList = el.hasAttribute("data-cfg-list");
    const d = document.querySelector('#view-settings [' + (isList ? "data-cfg-list" : "data-cfg") + '="' + (isList ? el.dataset.cfgList : el.dataset.cfg) + '"]');
    if (!d) return;
    if (el.classList.contains("switch")) d.setAttribute("aria-checked", el.getAttribute("aria-checked") || "false");
    else d.value = el.value;
  }
  function syncLimits(S) {
    S.limits.forEach(x => {
      const v = Number(x.inp.value) || 0;
      x.rg.value = String(Math.min(20480, v));
      x.val.textContent = v > 0 ? "" : t("m.set.unlimited");
    });
  }
  function syncSelOpts(S) {               // 下拉选项文案跟桌面孪生（已由 applySettingsI18n 翻译）
    S.clone.querySelectorAll("select[data-cfg]").forEach(c => {
      const d = document.querySelector('#view-settings select[data-cfg="' + c.dataset.cfg + '"]');
      if (!d) return;
      Array.from(c.options).forEach(o => { const t2 = d.querySelector('option[value="' + o.value + '"]'); if (t2) o.textContent = t2.textContent; });
    });
  }
  function syncSkinSel(S) {
    const d = document.getElementById("set-skin"), c = S.idOf["set-skin"];
    if (!d || !c) return;
    if (c.options.length !== d.options.length) {
      c.innerHTML = "";
      Array.from(d.options).forEach(o => { const n = document.createElement("option"); n.value = o.value; n.textContent = o.textContent; c.appendChild(n); });
    }
    c.value = d.value;
  }
  function mirrorInto(S) {                // 桌面控件值 → 移动克隆
    S.clone.querySelectorAll("[data-cfg]").forEach(el => {
      const d = document.querySelector('#view-settings [data-cfg="' + el.dataset.cfg + '"]');
      if (!d) return;
      if (el.classList.contains("switch")) el.setAttribute("aria-checked", d.getAttribute("aria-checked") || "false");
      else el.value = d.value;
    });
    S.clone.querySelectorAll("[data-cfg-list]").forEach(el => { const d = document.querySelector('#view-settings [data-cfg-list="' + el.dataset.cfgList + '"]'); if (d) el.value = d.value; });
    const o = S.idOf;
    if (o["set-lang"]) o["set-lang"].value = lang;
    if (o["set-theme"]) o["set-theme"].value = localStorage.getItem("xd-theme") || "dark";
    syncSelOpts(S); syncSkinSel(S); syncLimits(S);
  }
  // ---------- MOBUI-F1F4F5：手机专属设置项（只往「下载」分组的移动克隆里注入，桌面 #sec-* 原样不动）----------
  function shellFn(name) {                 // 壳端 JS 桥存在性探测（不缓存：壳可能在页面加载后才注入）
    try { return !!(window.XdShell && typeof window.XdShell[name] === "function"); } catch (e) { return false; }
  }
  // ---------- F8 触觉反馈：壳端 `XdShell.getHaptic/vibrate/setHaptic`（开关落 xd-shell/haptic，默认开）----------
  // 桌面浏览器没有 XdShell → haptic() 直接 no-op；缓存**按需失效**：设置页每次 openSet() 置 null 重读
  // 壳端真值（壳可能被系统设置/其它入口改动），开关点完即写缓存，平时不重复回读。
  let hapticCache = null;
  function hapticOn() {
    if (hapticCache === null) {
      hapticCache = true;                  // 与壳侧 SharedPreferences 默认值一致：开
      if (shellFn("getHaptic")) { try { if (window.XdShell.getHaptic() === false) hapticCache = false; } catch (e) { } }
    }
    return hapticCache;
  }
  function haptic(kind) {                  // kind = pause / resume / delete / done（未知值壳侧按 10ms）
    if (!hapticOn() || !shellFn("vibrate")) return;
    try { window.XdShell.vibrate(String(kind || "")); } catch (e) { }
  }
  // F1/F4/F5 新词条的中文原文：applySettingsI18n 会按 .fl/.fh 的中文原文复位文案（其词典只含既有中文键），
  // 原文为空时会被复位成空串。这里预置原文 + data-i18n 双轨，任何执行顺序下都不会出现空白标签。
  const PHONE_SRC = {
    "m.phone.title": "手机",
    "m.wifi.only": "仅 WiFi 自动下载",
    "m.wifi.only_desc": "计费网络下自动暂停进行中的任务，回到 WiFi 后自动恢复；开关仅保存在本机（不写入引擎配置）",
    "m.boot.title": "开机自启下载服务",
    "m.boot.desc": "开机后自动拉起下载服务（由系统管理）",
    "m.haptic.title": "触觉反馈",
    "m.haptic.desc": "关键操作轻震",
    "m.saf.pick": "选择目录"
  };
  function buildPhoneRows(S) {
    const clone = S.clone;
    // F4（§8 SAF）：路径行的按钮容器（input + 浏览…）末尾追加「选择目录」——仅在 android 平台显示
    const dirIn = clone.querySelector('input[data-cfg="download.dir"]');
    if (dirIn) {
      // 放在路径行「下方单独一行」：塞进 flex 容器会溢出到可视区外（真机 20:30 实证看不到按钮）。
      const row = h("div", "srow m-saf-row"), host = h("div", "");
      host.style.cssText = "display:flex;justify-content:flex-end;width:100%";
      const b = h("button", "m-tbtn m-saf-pick m-hide", PHONE_SRC["m.saf.pick"]);
      host.appendChild(b); row.appendChild(host);
      dirIn.closest(".srow").insertAdjacentElement("afterend", row);
      b.type = "button";
      b.addEventListener("click", () => {
        if (!shellFn("pickDownloadDir")) { mToast(t("m.saf.fail")); return; }
        try { window.XdShell.pickDownloadDir(); }
        catch (e) { mToast(t("m.saf.fail") + String(e || "")); }
      });
      S.safBtn = b;
    }
    // F1 / F5：单独一张「手机」分组卡片，插在下载分组末尾
    const grp = h("div", "m-grp"), h2 = h("h2", "m-phone-h2", PHONE_SRC["m.phone.title"]);
    h2.dataset.i18n = "m.phone.title";
    h2.dataset.zh = PHONE_SRC["m.phone.title"];   // 见 PHONE_SRC 注释：applySettingsI18n 会按中文原文复位，必须留非空原文
    const bx = h("div", "m-grpbox");
    const mk = (key, desc) => {
      const r = h("div", "srow");
      r.innerHTML = '<div><div class="fl"></div><div class="fh"></div></div>';
      const fl = r.querySelector(".fl"), fh = r.querySelector(".fh");
      fl.dataset.i18n = key; fl.dataset.zh = PHONE_SRC[key]; fl.textContent = PHONE_SRC[key];
      fh.dataset.i18n = desc; fh.dataset.zh = PHONE_SRC[desc]; fh.textContent = PHONE_SRC[desc];
      return r;
    };
    // F1：仅 WiFi 自动下载
    const r1 = mk("m.wifi.only", "m.wifi.only_desc"), sw = h("button", "switch");
    sw.type = "button"; sw.setAttribute("role", "switch"); sw.setAttribute("aria-checked", wifiOnlyOn() ? "true" : "false");
    r1.appendChild(sw);
    sw.addEventListener("click", () => {
      const on = sw.getAttribute("aria-checked") !== "true";
      sw.setAttribute("aria-checked", on ? "true" : "false");
      setWifiOnly(on);
      if (on) { if (meteredOn) applyWifiOnlyPause(); }     // 当前已在计费网络 → 立即按新策略暂停
      else resumeWifiPaused();                             // 关开关 → 立即恢复本策略暂停的任务
      mToast(t("m.set.saved"));
    });
    // F5：开机自启（Android 且壳提供 getBootAutostart 才显示）
    const r2 = mk("m.boot.title", "m.boot.desc"), sw2 = h("button", "switch");
    r2.classList.add("m-hide");
    sw2.type = "button"; sw2.setAttribute("role", "switch"); sw2.setAttribute("aria-checked", "false");
    r2.appendChild(sw2);
    sw2.addEventListener("click", () => {
      const on = sw2.getAttribute("aria-checked") !== "true";
      if (!shellFn("setBootAutostart")) { mToast(t("m.saf.fail")); return; }   // 壳未提供写接口：如实报错，不留假开关态
      sw2.setAttribute("aria-checked", on ? "true" : "false");
      try {
        const r = window.XdShell.setBootAutostart(on);
        if (r && typeof r.then === "function") r.then(() => mToast(t("m.set.saved")), () => mToast(t("m.set.save_fail")));
        else mToast(t("m.set.saved"));
      } catch (e) { mToast(t("m.set.save_fail") + String(e || "")); }
    });
    // F8：触觉反馈（Android / 鸿蒙壳均显示，默认开；开关落 xd-shell/haptic）
    const r3 = mk("m.haptic.title", "m.haptic.desc"), sw3 = h("button", "switch");
    r3.classList.add("m-hide");
    sw3.type = "button"; sw3.setAttribute("role", "switch"); sw3.setAttribute("aria-checked", hapticOn() ? "true" : "false");
    r3.appendChild(sw3);
    sw3.addEventListener("click", () => {
      const on = sw3.getAttribute("aria-checked") !== "true";
      if (!shellFn("setHaptic")) { mToast(t("m.saf.fail")); return; }   // 壳未提供写接口：如实报错，不留假开关态
      sw3.setAttribute("aria-checked", on ? "true" : "false");
      try {
        const r = window.XdShell.setHaptic(on);
        const applyVal = v => {
          // 桥返回非布尔（部分 WebView 不回传返回值）→ 回读壳端真值，避免开关假态
          if (v !== true && v !== false) { try { v = window.XdShell.getHaptic(); } catch (e) { } }
          hapticCache = v !== false; sw3.setAttribute("aria-checked", hapticCache ? "true" : "false");
        };
        if (r && typeof r.then === "function") r.then(applyVal, () => mToast(t("m.set.save_fail")));
        else applyVal(r);
        mToast(t("m.set.saved"));
      } catch (e) { mToast(t("m.set.save_fail") + String(e || "")); }
      if (on) haptic("resume");           // 打开时立刻轻震一次，作为手感确认（缓存已在上面置 true）
    });
    bx.append(r1, r2, r3); grp.append(h2, bx); clone.appendChild(grp);
    S.phoneBox = bx; S.wifiSw = sw; S.bootSw = sw2; S.bootRow = r2; S.hapticSw = sw3; S.hapticRow = r3;
    decoratePhoneRows(S);   // 构建即按平台落一次可见性（syncCloneTexts 时序不可依赖）
    // F5 初始值：读一次壳端状态（同步值或 Promise 皆可）
    if (shellFn("getBootAutostart")) {
      try {
        const v = window.XdShell.getBootAutostart();
        const set = x => sw2.setAttribute("aria-checked", x ? "true" : "false");
        if (v && typeof v.then === "function") v.then(set, () => { }); else set(v);
      } catch (e) { }
    }
  }
  // 平台/语言/壳桥变化时的刷新（openSet 与语言切换都会走到；幂等）
  function decoratePhoneRows(S) {
    if (!S || !S.clone) return;   // 不依赖 S.group（buildPhoneRows 调用时 group 可能尚未赋值）
    // 文案：data-i18n 直取词典（这些新键不在 applySettingsI18n 的中文原文映射里，必须由这里落本地化文）
    if (S.clone) S.clone.querySelectorAll("[data-i18n]").forEach(el => { el.textContent = t(el.dataset.i18n); });
    if (S.safBtn) {
      S.safBtn.textContent = t("m.saf.pick");
      // 可见性只看平台：桥方法若缺失，点击时再明确报错（避免注入时序导致入口消失）
      S.safBtn.classList.toggle("m-hide", !isAndroid());
    }
    if (S.bootRow) S.bootRow.classList.toggle("m-hide", !isAndroid());
    if (S.hapticRow) S.hapticRow.classList.toggle("m-hide", !((isAndroid() || isHarmony()) && shellFn("setHaptic")));
    if (S.hapticSw) S.hapticSw.setAttribute("aria-checked", hapticOn() ? "true" : "false");
    if (S.wifiSw) S.wifiSw.setAttribute("aria-checked", wifiOnlyOn() ? "true" : "false");
  }
  function syncCloneTexts(S) {
    const o = S.idOf;
    ["sc-desktop", "sc-quicklaunch", "fa-register", "fa-unregister", "btn-check-upd", "set-dl-browse", "set-cache-browse"].forEach(id => {   // SHARED-I18N-20261210：路径按钮随桌面孪生译文
      const d = document.getElementById(id), c = o[id];
      if (d && c && c.textContent !== d.textContent) c.textContent = d.textContent;
    });
    if (o["about-fb"]) o["about-fb"].textContent = t("misc.feedback");   // SHARED-I18N-20261210：语言切换后重刷（克隆缓存只在首次构建时译过一次）
    // MOBUI-F1F4F5：手机专属行（F1/F5 开关 + F4 SAF 按钮文案与可见性）。
    // 放在 yt-dlp 状态刷新之前：后者依赖引擎 RPC，桌面断点/无引擎时逻辑独立，绝不能因它异常而丢掉这段文案刷新
    decoratePhoneRows(S);
    // R-20261205-015：yt-dlp 状态行在克隆里已剥离 id → 按 class 重刷；下载分组首次打开时补拉一次状态
    if (S.group === "download") {
      try { renderYtdlpStatus(); if (window._ytdlpState.phase === "idle") refreshYtdlpStatus(true); } catch (e) { }
    }
    syncSelOpts(S); syncSkinSel(S); syncLimits(S);
    S.badges.forEach(b => { b.textContent = t("m.set.sys_managed"); });
    if (S.apkNote) S.apkNote.querySelector("span").textContent = t("m.upd.apk_only");
  }
  function buildSet(group) {
    if (setCache[group]) return setCache[group];
    const src = document.getElementById("sec-" + group);
    if (!src) return null;
    const clone = src.cloneNode(true);
    const S = { group, clone, idOf: {}, limits: [], badges: [] };
    clone.removeAttribute("id");
    clone.removeAttribute("class");
    clone.className = "ssection m-setsec";            // 保留 ssection 以复用 applySettingsI18n 的分组标题翻译
    clone.querySelectorAll("[id]").forEach(el => { S.idOf[el.id] = el; el.removeAttribute("id"); });
    // 按小标题（h2）切分为分组卡片
    const kids = Array.from(clone.children);
    if (group === "upgrade") {
      // SHARED-I18N-20261210：更新说明由 R.setExtra 的 .m-notes 镜像桌面 #sec-upd-notes（随语言切换重刷）；
      // 克隆里残留的「更新说明」小标题 + 说明副本是检查更新时一次性写入的静态文本 → 重复显示且不随语言切换，移除
      const ni = kids.findIndex(el => el === S.idOf["sec-upd-notes"]);
      if (ni >= 0) { kids.splice(ni, 1); if (kids[ni - 1] && kids[ni - 1].tagName === "H2") kids.splice(ni - 1, 1); }
    }
    clone.innerHTML = "";
    let box = null;
    for (const ch of kids) {
      if (ch.tagName === "H2" || !box) {
        const grp = h("div", "m-grp");
        if (ch.tagName === "H2") grp.appendChild(ch);
        box = h("div", "m-grpbox");
        grp.appendChild(box);
        clone.appendChild(grp);
      }
      if (ch.tagName !== "H2") box.appendChild(ch);
    }
    clone.querySelectorAll(".srow").forEach(row => {
      const direct = Array.from(row.children);
      if (row.querySelector('[data-cfg="download.dir"], [data-cfg="download.cache_dir"]')) row.classList.add("m-row-path");
      else if (direct.some(el => el.tagName === "TEXTAREA" || (el.tagName === "INPUT" && el.type === "text"))) row.classList.add("m-row-stack");
    });
    // 数值 → stepper（− / 数值 / +）；限速字段 → slider + 数值双模
    clone.querySelectorAll('input[type="number"][data-cfg]').forEach(inp => {
      const row = inp.closest(".srow");
      const step = Number(inp.getAttribute("step")) || 1;
      const dec = (String(inp.getAttribute("step") || "").split(".")[1] || "").length;
      const min = inp.getAttribute("min"), max = inp.getAttribute("max");
      const wrap = h("div", "m-step");
      inp.parentNode.insertBefore(wrap, inp);
      const minus = h("button", "m-step-btn", "−"), plus = h("button", "m-step-btn", "+");
      minus.type = "button"; plus.type = "button";
      minus.setAttribute("aria-label", t("m.set.dec")); plus.setAttribute("aria-label", t("m.set.inc"));
      wrap.append(minus, inp, plus);
      const bump = dir => {
        let v = Number(inp.value); if (!isFinite(v)) v = 0;
        v += dir * step;
        if (min != null && min !== "") v = Math.max(Number(min), v);
        if (max != null && max !== "") v = Math.min(Number(max), v);
        inp.value = v.toFixed(dec);
        inp.dispatchEvent(new Event("change", { bubbles: true }));
      };
      holdRepeat(minus, () => bump(-1)); holdRepeat(plus, () => bump(1));
      if (LIMIT_KEYS[inp.dataset.cfg] && row) {
        row.classList.add("m-row-limit");
        const sl = h("div", "m-slider"), rg = document.createElement("input"), val = h("span", "m-slider-val");
        rg.type = "range"; rg.min = "0"; rg.max = "20480"; rg.step = "64";
        rg.setAttribute("aria-label", String((row.querySelector(".fl") || {}).textContent || "").trim());
        sl.append(rg, val);
        row.appendChild(sl);
        rg.addEventListener("input", () => { inp.value = rg.value; inp.dispatchEvent(new Event("change", { bubbles: true })); syncLimits(S); });
        S.limits.push({ inp, rg, val });
      }
    });
    // 标量 / 开关 / 列表绑定（读写口径与桌面一致）
    clone.querySelectorAll("[data-cfg]").forEach(el => {
      if (el.classList.contains("switch")) {
        el.addEventListener("click", () => {
          const on = el.getAttribute("aria-checked") !== "true";
          el.setAttribute("aria-checked", on ? "true" : "false");
          mirrorToDesktop(el); mSave(el.dataset.cfg, on);
        });
      } else {
        el.addEventListener("change", () => { mirrorToDesktop(el); mSave(el.dataset.cfg, el.type === "number" ? Number(el.value) : el.value); });
      }
    });
    clone.querySelectorAll("[data-cfg-list]").forEach(el => el.addEventListener("change", () => {
      mirrorToDesktop(el);
      mSave(el.dataset.cfgList, String(el.value || "").split("\n").map(s => s.trim()).filter(Boolean));
    }));
    const o = S.idOf;
    if (o["set-lang"]) o["set-lang"].addEventListener("change", e => setLanguage(e.target.value));
    if (o["set-theme"]) o["set-theme"].addEventListener("change", e => {
      const d = document.getElementById("set-theme");
      if (d && d.onchange) d.onchange({ target: { value: e.target.value } });
    });
    if (o["set-skin"]) o["set-skin"].addEventListener("change", e => {
      // 桌面 #set-skin.onchange 读取已不存在的 #skin 节点（既有缺陷，不动桌面）；移动端直接调激活 RPC
      const name = e.target.value;
      if (name) rpc("xdownload.activateTheme", [name]).catch(() => {}); else location.reload();
    });
    if (o["set-dl-browse"]) o["set-dl-browse"].addEventListener("click", () => {
      mPickFolder((o["set-dl-dir"] || {}).value, p => { const i = o["set-dl-dir"]; if (i) { i.value = p; mirrorToDesktop(i); mSave("download.dir", p); } });
    });
    if (o["set-cache-browse"]) o["set-cache-browse"].addEventListener("click", () => {
      mPickFolder((o["set-cache-dir"] || {}).value, p => { const i = o["set-cache-dir"]; if (i) { i.value = p; mirrorToDesktop(i); mSave("download.cache_dir", p); } });
    });
    // 系统集成按钮 / 立即检查 / 反馈：直接触发桌面孪生控件（复用其处理器，结果区由镜像同步）
    ["sc-desktop", "sc-quicklaunch", "fa-register", "fa-unregister", "btn-check-upd"].forEach(id => {
      if (o[id]) o[id].addEventListener("click", () => { const d = document.getElementById(id); if (d && !d.disabled) d.click(); });
    });
    if (o["about-fb"]) {
      o["about-fb"].addEventListener("click", e => { e.preventDefault(); if (!dlgFb.open) dlgFb.showModal(); });
      o["about-fb"].textContent = t("misc.feedback");
      // SHARED-I18N-20261210：手机端无页脚，去掉「页脚…或」提示文本节点，仅留可点的反馈入口
      const pn = o["about-fb"].parentNode;
      if (pn && pn.firstChild && pn.firstChild.nodeType === 3) pn.firstChild.nodeValue = "";
    }
    if (group === "general") {
      // 壳端只读：开机自启/桌面快捷方式/快速启动栏/文件关联 → 「由系统管理」（仅 android / harmony-gw 生效）
      clone.querySelectorAll(".srow").forEach(row => {
        // 常规分组仅「开机自启动」一个 switch；其余四个系统按钮行按 id 命中
        const hasSwitch = !!row.querySelector(".switch"), hasBtn = ["sc-desktop", "sc-quicklaunch", "fa-register", "fa-unregister"].some(id => row.contains(o[id]));
        if (!hasSwitch && !hasBtn) return;
        row.classList.add("m-ro-row");
        const b = h("span", "m-badge", escapeHtml(t("m.set.sys_managed")));
        row.appendChild(b);
        S.badges.push(b);
      });
    }
    if (group === "upgrade") {
      const chk = o["btn-check-upd"] && o["btn-check-upd"].closest(".srow");
      if (chk) chk.classList.add("m-apk-hide");
    }
    // MOBUI-F1F4F5：下载分组追加手机专属行（F1 仅 WiFi / F5 开机自启 / F4 SAF 选择目录）。
    // 必须放在上面 [data-cfg] 绑定之后：这些开关走 localStorage / 壳桥，不能进 mSave(点路径) 的通用绑定。
    if (group === "download") buildPhoneRows(S);
    setCache[group] = S;
    return S;
  }
  function mPickFolder(startPath, cb) {   // 目录选择：复用桌面 #dlg-folder + loadFolder（仅本次选择回调不同）
    const sel = document.getElementById("fp-select"), fp = document.getElementById("dlg-folder");
    if (!sel || !fp) return;
    const prev = sel.onclick;
    sel.onclick = () => { const p = fpPath; fp.close(); sel.onclick = prev; if (p) cb(p); };
    fpPath = String(startPath || "");
    if (!fp.open) fp.showModal();
    loadFolder();
  }
  function openSet(group) {
    // 2026-12-11 nit 5：进设置页即作废触觉缓存 → hapticOn() 重读壳端 getHaptic()
    // （回读结果由 decoratePhoneRows 统一落到开关 aria-checked 上，这里不重复写，桌面浏览器无 XdShell 时保持默认开）
    hapticCache = null;
    hapticOn();
    if (group === "migrate") { openMigrateSet(); return; }   // W-19（1.4.21）：迁移页不走 buildSet 克隆链
    const S = buildSet(group);
    if (!S) return;
    setOpen = group;
    R.setTitle.textContent = navText(group);
    R.setExtra.innerHTML = "";
    if (group === "about") {
      // BRAND-ICON-20261210：关于页顶部品牌位（LOGO 同源 icon.png + 文本 XDownload），其下为桌面「关于」分组克隆
      R.setExtra.append(h("div", "m-brand m-brand-card", BRAND_LOGO(64) + '<span class="m-brand-name">' + BRAND_NAME + '</span>'));
    }
    if (group === "upgrade") {
      S.res = h("div", "m-res"); S.prog = h("div", "m-updprog", '<div class="m-upd-bar"><i></i></div><div class="m-upd-txt"></div>'); S.notes = h("div", "m-notes");
      S.apkNote = h("div", "m-note", ICO.info + "<span></span>");
      R.setExtra.append(S.apkNote, S.res, S.prog, S.notes);
    }
    Array.from(R.setBody.querySelectorAll(".m-setsec")).forEach(el => el.remove());
    R.setBody.appendChild(S.clone);         // 同一克隆节点缓存复用（事件绑定不丢）
    // 词典翻译失败不得阻断后续同步：否则 clone 的开关态/数值镜像/手机专属行文案会整批丢失
    try { applySettingsI18n(); } catch (e) { }   // 新克隆的标签/分组标题随桌面词典翻译
    syncCloneTexts(S);
    R.setPage.classList.add("show");
    R.setBody.scrollTop = 0;
    lastNet = 0;
    Promise.resolve(rpc("xdownload.getConfig")).then(cfg => { if (cfg) { fillSettings(cfg); if (setOpen === group) { mirrorInto(S); syncSetMirrors(); } } }, () => {});
    syncSetMirrors();
  }
  function closeSet() { if (!setOpen) return; setOpen = ""; R.setPage.classList.remove("show"); }

  // ---------- W-19（1.4.21）：迁移到新版二级页 ----------
  // 仅旧壳可达（入口行已按 XdShell.exportLegacy 存在性建出）。契约与
  // android-shell LegacyExport.kt（xdownload-legacy-export@1 顶层白名单，
  // files/gatewayHost 为可选透传键）与 internal/migrate/export.go 解析侧一致：
  //   · 任务白名单 kind/urls/name/status/totalBytes/completedBytes/savePathHint/
  //     sha256/createdAt…（无 headers/proxy 等敏感键——由壳端整批扫描兜底）；
  //   · 无源任务（BT 种子文件）WebUI 侧跳过并计数；URL 含敏感参数的任务由壳端
  //     条目级判 url-sensitive 不入 tasks.json（不静默丢整批）。
  const MIG_APPVER = "1.4.21";
  let migBusy = false;
  function migDom() {
    const sec = document.createElement("div");
    sec.className = "m-setsec";
    sec.innerHTML =
      '<p class="m-note" style="display:block">' + escapeHtml(t("m.mig.desc")) + '</p>' +
      '<div class="srow"><label style="display:flex;align-items:center;gap:8px"><input type="checkbox" id="mig-files">' +
      '<span>' + escapeHtml(t("m.mig.files")) + '</span></label></div>' +
      '<p class="m-note" style="display:block">' + escapeHtml(t("m.mig.files_hint")) + '</p>' +
      '<div class="srow"><button type="button" class="m-btn m-btn-pri" id="mig-export"></button>' +
      '<button type="button" class="m-btn m-hide" id="mig-cancel"></button></div>' +
      '<p class="m-note" id="mig-prog" style="display:none"></p>' +
      '<p class="m-note" id="mig-result" style="display:none"></p>';
    return sec;
  }
  function openMigrateSet() {
    if (!(window.XdShell && typeof window.XdShell.exportLegacy === "function")) { mToast(t("m.mig.unavailable")); return; }
    hapticCache = null; hapticOn();
    setOpen = "migrate";
    R.setTitle.textContent = t("m.mig.title");
    R.setExtra.innerHTML = "";
    Array.from(R.setBody.querySelectorAll(".m-setsec")).forEach(el => el.remove());
    const sec = migDom();
    R.setBody.appendChild(sec);
    const btn = sec.querySelector("#mig-export"), cbtn = sec.querySelector("#mig-cancel"),
      prog = sec.querySelector("#mig-prog"), res = sec.querySelector("#mig-result"), fchk = sec.querySelector("#mig-files");
    btn.textContent = t("m.mig.export");
    cbtn.textContent = t("m.mig.cancel");
    R.setBody._migEls = { btn, cbtn, prog, res };
    btn.addEventListener("click", () => { if (!migBusy) runMigrateExport(!!fchk.checked); });
    cbtn.addEventListener("click", () => { try { window.XdShell.cancelLegacyExport(); } catch (e) { } });
    R.setPage.classList.add("show");
    R.setBody.scrollTop = 0;
  }
  function migTaskRow(d, tk, includeFiles, files) {
    const uris = (Array.isArray(d.uris) ? d.uris : []).filter(u => typeof u === "string" && u.trim());
    if (!uris.length) return null;   // 无源任务（如 .torrent BT）跳过，不阻断整批
    let kind;
    if (uris[0].indexOf("magnet:") === 0) kind = "magnet";
    else if (d.isBT) kind = "bittorrent";
    else if (tk.pieces_total != null) kind = "hls";
    else kind = /^https:/i.test(uris[0]) ? "https" : "http";
    const stMap = { complete: "completed", active: "downloading", paused: "paused", error: "error" };
    const status = stMap[String(tk.status || "")] || "paused";
    const f0 = (tk.files && tk.files[0]) || {};
    const name = String(d.out || f0.path || uris[0].split("?")[0].split("/").pop() || "task");
    const task = {
      kind: kind, urls: uris, name: name, status: status,
      totalBytes: Number(tk.totalLength) || 0, completedBytes: Number(tk.completedLength) || 0,
      createdAt: Number(tk.created) || 0
    };
    if (d.dir) task.savePathHint = String(d.dir);
    if (typeof d.sha256 === "string" && /^[0-9a-fA-F]{64}$/.test(d.sha256)) task.sha256 = d.sha256;
    if (includeFiles && status === "completed" && kind !== "bittorrent" && d.out && f0.fullPath) {
      files.push({ out: String(d.out), source: String(f0.fullPath) });
    }
    return task;
  }
  async function runMigrateExport(includeFiles) {
    const els = R.setBody._migEls || {};
    migBusy = true;
    if (els.btn) { els.btn.disabled = true; els.btn.textContent = t("m.mig.collecting"); }
    if (els.prog) { els.prog.style.display = "block"; els.prog.textContent = t("m.mig.collecting"); }
    if (els.res) els.res.style.display = "none";
    const finish = () => {
      migBusy = false;
      if (els.cbtn) els.cbtn.classList.add("m-hide");
      if (els.btn) { els.btn.disabled = false; els.btn.textContent = t("m.mig.export"); }
    };
    try {
      // W-19 r4（CH-A r3 复验实证：空任务点击 2s 复位、零落盘、失败原因不可见）：
      // ① collect 阶段 RPC 失败必须带 method 名（此前 catch 只透出裸 message，真机无法归因）；
      // ② exportLegacy 调用后挂 10s 结果看门狗——壳端回调丢失（nxdOnExportResult 未达）不再静默，
      //    UI 明确提示「导出桥无响应」并复位可重试，同时区分「collect 失败」与「壳未回调」两类故障。
      const lists = await Promise.all([
        rpc("aria2.tellActive").catch(e => { throw new Error("rpc aria2.tellActive 失败: " + ((e && e.message) || e)); }),
        rpc("aria2.tellWaiting").catch(e => { throw new Error("rpc aria2.tellWaiting 失败: " + ((e && e.message) || e)); }),
        rpc("aria2.tellStopped").catch(e => { throw new Error("rpc aria2.tellStopped 失败: " + ((e && e.message) || e)); }),
      ]);
      const all = [].concat(lists[0] || [], lists[1] || [], lists[2] || []);
      const tasks = [], files = []; let skipped = 0;
      for (const tk of all) {
        let d = null;
        try { d = await rpc("xdownload.getTaskDetail", [tk.gid]); } catch (e) { }
        const row = d ? migTaskRow(d, tk, includeFiles, files) : null;
        if (row) tasks.push(row); else skipped++;
      }
      // W-19 r3（CH-A R2 复验实证）：空任务不得复用「环境不支持」文案拦截导出——
      // 复验机 W0R 实证 db/downloads 均空（0 任务）→ 此处 throw 误报 m.mig.unavailable
      // 且未调壳桥、tasks.json/manifest.json 零落盘（W2R FAIL 根因）。壳端
      // LegacyExport.buildExport 允许 tasks:[]（写 tasks(tasks:[])+manifest），
      // 全新安装导出即落盘两件套、taskCount=0。桥探测兜底：调用点再验一次。
      if (!(window.XdShell && typeof window.XdShell.exportLegacy === "function")) throw new Error(t("m.mig.unavailable"));
      let downloadDir = "";
      try { const i = await rpc("xdownload.getInfo"); if (i && i.downloadDir) downloadDir = String(i.downloadDir); } catch (e) { }
      const options = {
        schema: "xdownload-legacy-export@1",
        exportedAt: Math.floor(Date.now() / 1000),
        appVersion: MIG_APPVER, platform: "android", mode: "local",
        settings: downloadDir ? { downloadDir: downloadDir } : {},
        tasks: tasks
      };
      if (includeFiles && files.length) options.files = files;
      if (els.prog) els.prog.textContent = t("m.mig.exporting");
      if (els.cbtn) els.cbtn.classList.remove("m-hide");
      window.nxdOnExportProgress = function (payload) {
        try {
          const p = typeof payload === "string" ? JSON.parse(payload) : payload;
          if (p && p.phase === "copy" && els.prog) {
            els.prog.textContent = t("m.mig.progress").replace("%s", String((Number(p.done) || 0) + 1)).replace("%s", String(p.total || 0));
          }
        } catch (e) { }
      };
      let exportResultSeen = false;
      window.nxdOnExportResult = function (payload) {
        exportResultSeen = true;
        if (exportWatchdog) { clearTimeout(exportWatchdog); exportWatchdog = null; }
        finish();
        let msg = t("m.mig.failed").replace("%s", "bad payload");
        try {
          const p = typeof payload === "string" ? JSON.parse(payload) : payload;
          msg = p && p.ok
            ? t("m.mig.done").replace("%s", (p.dir || "") + " · " + (p.taskCount != null ? p.taskCount : "?") + " · " + (p.fileCount != null ? p.fileCount : "?"))
            : t("m.mig.failed").replace("%s", String((p && p.code) || "") + (p && p.detail ? " " + p.detail : ""));
        } catch (e) { }
        if (els.res) { els.res.style.display = "block"; els.res.textContent = msg; }
        if (els.prog) els.prog.style.display = "none";
        mToast(msg);
      };
      window.XdShell.exportLegacy(JSON.stringify(options));
      // r4 看门狗：壳端 10s 未回调 nxdOnExportResult → 显式报「导出桥无响应」，复位可重试。
      var exportWatchdog = setTimeout(function () {
        exportWatchdog = null;
        if (exportResultSeen || !migBusy) return;
        finish();
        var msg = t("m.mig.failed").replace("%s", "导出桥无响应（10s 未收到结果回调，可重试）");
        if (els.res) { els.res.style.display = "block"; els.res.textContent = msg; }
        if (els.prog) els.prog.style.display = "none";
        mToast(msg);
      }, 10000);
    } catch (e) {
      finish();
      if (els.prog) els.prog.style.display = "none";
      mToast(t("m.mig.failed").replace("%s", String(e && e.message || e)));
    }
  }

  // 只读镜像：升级页结果/进度/更新说明、NAT 状态、版本、文件关联按钮态（数据仍由桌面既有函数产出）
  function syncSetMirrors() {
    const g = setOpen, S = g && setCache[g];
    if (!S) return;
    const o = S.idOf, txt = (c, d) => { if (c && d && c.textContent !== d.textContent) c.textContent = d.textContent; };
    if (g === "upgrade") {
      const src = document.getElementById("upd-check-result");
      if (src && S.res) {
        const show = src.style.display !== "none" && !!String(src.textContent || "").trim();
        S.res.style.display = show ? "block" : "none";
        if (show) { S.res.textContent = src.textContent; S.res.style.color = src.style.color; S.res.style.borderColor = src.style.color; }
      }
      const pw = document.getElementById("updProgWrap"), pb = document.getElementById("updProgressBar"), pt = document.getElementById("updProgText");
      if (S.prog && pw) {
        const show = !!pw.style.display && pw.style.display !== "none";
        S.prog.style.display = show ? "block" : "none";
        if (show) {
          S.prog.querySelector("i").style.width = pb.style.width;
          S.prog.querySelector("i").style.background = pb.style.background;
          const tx = S.prog.querySelector(".m-upd-txt");
          tx.textContent = pt.textContent; tx.style.color = pt.style.color;
        }
      }
      const nt = document.getElementById("sec-upd-notes");
      if (nt && S.notes) { if (S.notes.innerHTML !== nt.innerHTML) S.notes.innerHTML = nt.innerHTML; S.notes.style.color = nt.style.color; }
      // 桥 nxdPlatform==="android"：引擎自升级在非 Windows 短路 → 隐藏「立即检查」，如实说明随 APK 更新
      const apk = isAndroid();
      S.clone.classList.toggle("m-android", apk);
      if (S.apkNote) S.apkNote.classList.toggle("m-hide", !apk);
      if (S.res) S.res.classList.toggle("m-hide", apk);
    }
    if (g === "bt") txt(o["nat-status"], document.getElementById("nat-status"));
    if (g === "about") txt(o["about-ver"], document.getElementById("brand-ver"));
    if (g === "general") {
      ["sc-desktop", "sc-quicklaunch", "fa-register", "fa-unregister"].forEach(id => { const d = document.getElementById(id), c = o[id]; if (d && c) c.disabled = d.disabled; });
      S.clone.classList.toggle("m-readonly", isShellMobile());
    }
    if (g === "appearance") syncSkinSel(S);
  }

  // ---------- 返回栈（§5：弹层 → 详情页 → 设置二级页 → 批量态 → 交还壳）----------
  function closeTopDialog() {
    if (R.editDlg && R.editDlg.open) { R.editDlg.close(); return true; }
    if (R.menuDlg && R.menuDlg.open) { R.menuDlg.close(); return true; }
    if (R.sortDlg && R.sortDlg.open) { R.sortDlg.close(); return true; }
    const order = [["dlg-conflict", "conflict-cancel"], ["dlg-folder", "fp-cancel"], ["dlg-del", "del-cancel"], ["dlg-fb", "fb-cancel"], ["dlg-new", "btn-cancel"]];
    for (const [id, cancel] of order) {
      const d = document.getElementById(id);
      if (d && d.open) { const c = document.getElementById(cancel); if (c) c.click(); else d.close(); return true; }
    }
    return false;
  }
  function back() {
    if (closeTopDialog()) return true;    // ① sheet / 对话框（含排序 sheet）
    if (!mounted) return false;
    if (detGid) { closeDetail(); return true; }        // ② 详情页 → 返回列表
    if (setOpen) { closeSet(); return true; }          // ③ 设置二级页 → 返回「我的」
    if (batchOn) { exitBatch(); return true; }         // ④ 批量态 → 退出多选
    if (swipeGid) { swipeClose(); return true; }       // 左滑展开的卡片先收起
    return false;                                     // ⑤ 交还壳默认行为
  }

  // ---------- i18n：静态节点走 data-i18n（桌面 applyI18n 统一翻译）；动态文案在此重刷 ----------
  function ovr(sel, key, isPh) {
    const el = document.querySelector(sel);
    if (!el) return;
    if (el.dataset.mOrig == null) el.dataset.mOrig = isPh ? el.placeholder : el.textContent;
    const v = t(key);
    if (isPh) el.placeholder = v; else el.textContent = v;
  }
  const OVR = [   // [选择器, m.* 键, 是否 placeholder]：共享对话框在移动端改用短键文案（卸载时还原）
    ["#dlg-title", "m.new.title"], ["#urls", "m.new.url_ph", 1], ["#btn-add", "m.new.add"], ["#btn-cancel", "m.new.cancel"],
    ["#dlg-new .path-row label", "m.new.save_to"],
    ["#del-record", "m.del.record"], ["#del-both", "m.del.both"],
    ["#dlg-conflict h3", "m.conflict.title"], ["#dlg-conflict p", "m.conflict.hint"],
    ["#conflict-cancel", "m.conflict.cancel"], ["#conflict-overwrite", "m.conflict.overwrite"], ["#conflict-rename", "m.conflict.rename"],
    ["#fp-title", "m.store.picker"]
  ];
  function applyI18n() {
    if (!mounted) return;
    // MOBUI-REVIEW：静态 [data-i18n] 节点自刷。运行期动态挂载（桌面→移动：旋转/分屏/折叠屏展开收起）时
    // init() 的全局翻译早已执行完毕，壳层节点晚于它创建 → 不自刷则底部导航/分段/批量栏文案全部空白
    R.root.querySelectorAll("[data-i18n]").forEach(el => { el.textContent = t(el.dataset.i18n); });
    if (ptrLoading) R.ptrTxt.textContent = t("m.refresh.loading");
    for (const [sel, key, isPh] of OVR) ovr(sel, key, isPh);
    mNewSheetI18n();
    R.fab.setAttribute("aria-label", t("task.new_download"));
    R.sortBtn.setAttribute("aria-label", t("m.sort.title"));
    R.detBack.setAttribute("aria-label", t("m.detail.back"));
    R.setBack.setAttribute("aria-label", t("m.detail.back"));
    R.batchExit.setAttribute("aria-label", t("m.batch.exit"));
    if (R.sortDlg.open) { R.sortDlg.close(); openSort(); }
    renderMine();
    if (detGid) { buildDetail(); updateDetail(); }
    if (setOpen) { R.setTitle.textContent = navText(setOpen); syncCloneTexts(setCache[setOpen]); }   // 二级页标题跟随语言切换
    swipeClose();
    draw(lastTasks);
    renderBatchBar();
  }
  function restoreDlgText() {             // 卸载：还原被移动端覆写的无 data-i18n 文案并清掉临时属性（桌面 DOM 精确复原）
    for (const [sel, key, isPh] of OVR) {
      const el = document.querySelector(sel);
      if (!el || el.dataset.mOrig == null) continue;
      if (isPh) el.placeholder = el.dataset.mOrig; else el.textContent = el.dataset.mOrig;
      delete el.dataset.mOrig;
    }
    const ti = document.getElementById("del-title");
    if (ti && ti.dataset.mOrig != null) { ti.textContent = ti.dataset.mOrig; delete ti.dataset.mOrig; }
  }
  function setDelTitle(txt) {              // 删除确认标题：桌面 #del-title 无 data-i18n → 移动端用 task.remove 词条，首次覆写前留存原文
    const ti = document.getElementById("del-title");
    if (!ti) return;
    if (ti.dataset.mOrig == null) ti.dataset.mOrig = ti.textContent;
    ti.textContent = txt;
  }
  function askDel(tk) { haptic("delete"); setDelTitle(t("task.remove")); askDelete(tk); }

  // ---------- 挂载 / 卸载（断点变化动态切换；卸载时被迁入的桌面节点按原位置精确归位）----------
  function relocate(on) {
    const qb = document.getElementById("quota-bar"), ub = document.getElementById("updateBanner");
    if (on) {
      if (qb && qb.parentNode !== R.quotaSlot) { if (savedPos.quota == null) savedPos.quota = qb.nextSibling; R.quotaSlot.appendChild(qb); }
      if (ub && ub.parentNode !== R.updSlot) { if (savedPos.upd == null) savedPos.upd = ub.nextSibling; R.updSlot.appendChild(ub); }
    } else {
      try { if (qb && savedPos.quota != null && qb.parentNode !== document.body) document.body.insertBefore(qb, savedPos.quota); } catch (e) {}
      try { if (ub && savedPos.upd != null && ub.parentNode !== document.body) document.body.insertBefore(ub, savedPos.upd); } catch (e) {}
    }
  }
  function mount() {
    if (mounted) return;
    build();
    mounted = true;
    document.body.classList.add("xd-mobile");
    const splash = document.getElementById("bootSplash");
    document.body.insertBefore(R.root, splash || null);   // 壳层插在启动遮罩之前（遮罩之前仍被 xd-boot 规则隐藏）
    relocate(true);
    mountNewSheet(true);
    syncPlatform();
    curTab = "tasks";
    firstPaint = {};
    skelAt = Date.now(); switchedAt = 0;
    if ((lastTasks || []).length) firstPaint[activeTab] = true;   // 已有数据：免骨架直出
    applyI18n();
    showTab("tasks");
    R.metered.classList.toggle("show", meteredOn && !meteredOk);
    lastNet = 0; lastDraw = 0;
    refresh();
  }
  function unmount() {
    if (!mounted) return;
    closeDetail(); closeSet(); exitBatch(); swipeClose();
    if (R.sortDlg && R.sortDlg.open) R.sortDlg.close();
    if (drawTimer) { clearTimeout(drawTimer); drawTimer = null; }
    touching = false; pendTasks = null; ptrSt = null; ptrLoading = false;
    mountNewSheet(false);
    relocate(false);
    R.root.remove();
    document.body.classList.remove("xd-mobile", "xd-android");
    mounted = false;
    if (mToastOwn) {                    // 还原移动层创建的 #toast 节点（仍在展示则待其收起后移除）
      mToastOwn = false;
      const tst = document.getElementById("toast");
      if (tst) { const kill = () => { if (mounted) return; if (tst.classList.contains("show")) { setTimeout(kill, 400); return; } if (tst.parentNode) tst.remove(); }; kill(); }
    }
    if (typeof _origApplyI18n === "function") { try { _origApplyI18n(); } catch (e) {} }   // 还原被移动端覆写的 data-i18n 文案
    try { applySettingsI18n(); } catch (e) {}   // MOBUI-REVIEW：设置页文案（分组标题/下拉选项）卸载后重刷——挂载期间克隆节点的同选择器可能先于桌面孪生被命中
    restoreDlgText();
    refreshBase();                       // 立即按桌面路径重绘
  }
  // 断点监听：命中 → 挂载；离开 → 卸载（折叠屏展开/分屏/旋转动态切换）
  if (mql) {
    const onChange = () => { if (isMobileUI()) mount(); else unmount(); };
    if (mql.addEventListener) mql.addEventListener("change", onChange);
    else if (mql.addListener) mql.addListener(onChange);
  }
  if (isMobileUI()) mount();
  return { isMobileUI: isMobileUI, renderTasks: renderTasks, applyI18n: applyI18n, newConflictOpt: newConflictOpt };
})(); } catch (e) {
  console.warn("MOBUI-20261210 mobile layer init failed, fallback to desktop:", e);
  try {
    document.body.classList.remove("xd-mobile", "xd-android");
    var mRootEl = document.getElementById("m-root"); if (mRootEl) mRootEl.remove();
  } catch (_) {}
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

