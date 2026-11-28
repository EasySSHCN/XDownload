// XDownload WebUI — vanilla JS client over aria2-compatible JSON-RPC.
"use strict";

const TOKEN = new URLSearchParams(location.search).get("token") || "";
let lang = localStorage.getItem("xd-lang") || "auto";
let L = {};

// 启动确认：JS 正在执行
console.log("XDownload app.js loading...");

// ---- i18n ----
async function loadLocale() {
  const ids = lang === "auto" ? [(navigator.language || "zh-CN").toLowerCase()] : [lang];
  const map = { "zh-cn": "zh-CN", "zh-tw": "zh-TW", "zh": "zh-CN", "ko": "ko", "en": "en" };
  for (const id of ids) {
    const key = map[id] || (["zh-CN","zh-TW","en","ko"].includes(id) ? id : "zh-CN");
    try { const r = await fetch(`/ui/locales/${key}.json`); if (r.ok) { L = await r.json(); return; } } catch(e){}
  }
  L = {};
}
// 内置兜底词典（locale 文件缺键时不再显示原始 key）
const I18N_DEFAULTS = {
  "misc.tip": "就绪", "app.name": "XDownload",
  "task.active": "正在下载", "task.waiting": "等待中", "task.stopped": "已完成/已停止",
  "task.name": "文件名", "task.progress": "进度", "task.size": "大小", "task.speed": "速度", "task.elapsed": "已用时长", "task.sort_hint": "点击排序（再点切换升/降序）",
  "task.new_download": "新建下载", "task.cancel": "取消", "task.add": "添加任务",
  "task.pause": "暂停", "task.resume": "继续", "task.remove": "删除",
  "ctx.open_file": "打开文件", "ctx.open_dir": "打开下载目录"
};
function t(key) { return L[key] || I18N_DEFAULTS[key] || key; }

// ---- RPC ----
function rpc(method, params = []) {
  const body = { jsonrpc: "2.0", id: Date.now(), method,
    params: params.length ? ["token:" + TOKEN, ...params] : [] };
  return fetch("/jsonrpc", {
    method: "POST",
    headers: { "Content-Type": "application/json", "Authorization": "Bearer " + TOKEN },
    body: JSON.stringify(body),
  }).then(r => r.json()).then(j => {
    if (j.error) throw new Error(j.error.message);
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
  document.title = t("app.name");
}

// ---- 任务列表渲染 ----
let activeTab = "active";
const tabMethods = { active: "aria2.tellActive", waiting: "aria2.tellWaiting", stopped: "aria2.tellStopped" };
const tabStatuses = { active: ["running","probing"], waiting: ["paused"], stopped: ["done","error"] };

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
    const ws = new WebSocket(`ws://127.0.0.1:16800/ws?token=${TOKEN}`);
    ws.onmessage = ev => {
      const snap = JSON.parse(ev.data);
      wsTasks = snap.tasks; lastWsAt = Date.now();
      for (const t of snap.tasks) {
        // 记录每任务最后已知速度（完成后仍可显示；兼容 speed/downloadSpeed 字段名）
        const sp = Number(t.downloadSpeed || t.speed || 0);
        if (sp > 0) {
          try { localStorage.setItem("spd_" + t.gid, String(sp)); } catch (e) {}
        }
        if (t.status === "done" && !seenDone.has(t.gid)) {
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

function renderTasks(tasks) {
  tasks = applySort(tasks || []);
  const body = document.getElementById("task-body");
  body.innerHTML = "";
  document.getElementById("empty").hidden = tasks.length > 0;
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
    const total = Number(tk.totalLength) || 0, done = Number(tk.completedLength) || 0;
    const pct = total > 0 ? Math.round(done * 100 / total) : 0;
    // 完成任务速度：优先实时记录；无记录则用 elapsed 推算平均速度
    let speedCell, spdNum;
    if (activeTab === "stopped") {
      let spd = Number(localStorage.getItem("spd_" + tk.gid) || 0);
      if (!spd && tk.status === "done") {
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
    tr.innerHTML = `
      <td>${tk.files?.[0]?.path || tk.gid}</td>
      <td><div class="progress-track"><div class="progress-fill" style="width:${pct}%"></div></div> ${pct}%</td>
      <td>${total > 0 ? fmtSize(done) + " / " + fmtSize(total) : fmtSize(done) + "（总大小未知）"}</td>
      <td>${speedCell}</td>
      <td>${fmtElapsed(tk.created, tk.elapsed)}</td>`;
    const act = document.createElement("td");
    if (activeTab === "active") {
      const b = document.createElement("button"); b.className = "mini"; b.textContent = t("task.pause");
      b.onclick = () => rpc("aria2.pause", [tk.gid]).then(refresh); act.append(b);
    } else if (activeTab === "waiting") {
      const b = document.createElement("button"); b.className = "mini"; b.textContent = t("task.resume");
      b.onclick = () => rpc("aria2.unpause", [tk.gid]).then(refresh); act.append(b);
    }
    const rm = document.createElement("button"); rm.className = "mini"; rm.textContent = t("task.remove");
    rm.onclick = () => askDelete(tk);
    act.append(rm);
    tr.append(act);
    tr.oncontextmenu = e => { e.preventDefault(); showCtx(e, tr.dataset.fullPath); };
    body.append(tr);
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
      tr.innerHTML = `
        <td style="color:var(--m);">${label}</td>
        <td></td>
        <td>${fmtSize(size)}</td>
        <td>${fmtSize(speed)}/s</td>
        <td>${fmtElapsedSec(Math.round(elapsed))}</td>
        <td></td>`;
      body.append(tr);
    };
    mkRow(`平均（${n} 个任务）`, sum("size") / n, sum("speed") / n, sum("elapsed") / n);
    mkRow("汇总", sum("size"), sum("speed"), sum("elapsed"));
  }
}

async function refresh() {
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
document.getElementById("del-cancel").onclick = () => dlgDel.close();
document.getElementById("del-record").onclick = () => { rpc("aria2.remove", [delTarget.gid]).catch(()=>{}); dlgDel.close(); refresh(); };
document.getElementById("del-both").onclick = () => {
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
document.getElementById("btn-browse").onclick = () => {
  fpPath = document.getElementById("dir").value.trim();
  const fp = document.getElementById("dlg-folder");
  fp.showModal();
  loadFolder();
};
// ---- 文件夹选择器（浏览器模式，经 xdownload.listDir RPC） ----
let fpPath = "";
function fpJoin(base, name) {
  if (!base) return name;
  const sep = base.endsWith("\\") || base.endsWith("/") ? "" : "\\";
  return base + sep + name;
}
// ---- 文件夹选择器（磁盘卷标/容量 + 可排序列头） ----
let fpRaw = { disks: [], dirs: [], quick: [] };
let fpSort = { key: "", asc: true };

function fpJoin(base, name) {
  if (!base) return name;
  const sep = base.endsWith("\\") || base.endsWith("/") ? "" : "\\";
  return base + sep + name;
}

function loadFolder() {
  rpc("xdownload.listDir", [{ path: fpPath }]).then(r => {
    fpPath = r.path || "";
    fpRaw = { disks: r.disks || [], dirs: r.dirs || [], quick: r.quick || [] };
    fpSort = { key: "", asc: true };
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
      qh.textContent = "快速访问";
      qh.style.cssText = "padding:4px 12px;font-size:11px;color:var(--m);font-weight:700;";
      list.append(qh);
      fpRaw.quick.forEach(q => {
        const row = document.createElement("div");
        row.textContent = "📌 " + q.name;
        row.style.cssText = "padding:6px 12px;cursor:pointer;font-size:13px;color:var(--p);";
        row.onclick = () => { fpPath = q.path; fpSort = { key: "", asc: true }; loadFolder(); };
        list.append(row);
      });
      const dh = document.createElement("div");
      dh.textContent = "磁盘";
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
    const t = document.createElement("table");
    t.className = "fp-table";
    t.innerHTML = "<thead><tr>" +
      '<th class="fp-th" data-k="drive">磁盘</th>' +
      '<th class="fp-th" data-k="label">卷标</th>' +
      '<th class="fp-th num" data-k="total">总容量</th>' +
      '<th class="fp-th num" data-k="free">可用空间</th>' +
      "</tr></thead><tbody></tbody>";
    const tb = t.querySelector("tbody");
    rows.forEach(r => {
      const tr = document.createElement("tr");
      tr.innerHTML = "<td>💾 " + r.drive + "</td><td>" + (r.label || "") + "</td>" +
        '<td class="num">' + fmtSize(r.total) + '</td><td class="num">' + fmtSize(r.free) + "</td>";
      tr.style.cursor = "pointer";
      tr.onclick = () => { fpPath = r.drive; fpSort = { key: "", asc: true }; loadFolder(); };
      tb.append(tr);
    });
    t.querySelectorAll("th.fp-th").forEach(th => th.onclick = () => {
      const k = th.dataset.k;
      if (fpSort.key === k) fpSort.asc = !fpSort.asc; else fpSort = { key: k, asc: true };
      fpRender();
    });
    list.append(t);
  } else {
    let rows = (fpRaw.dirs || []).slice();
    if (fpSort.key === "mtime") rows.sort((a, b) => (fpSort.asc ? 1 : -1) * ((a.mtime || 0) - (b.mtime || 0)));
    else rows.sort((a, b) => (fpSort.asc ? 1 : -1) * a.name.localeCompare(b.name, "zh-CN"));
    const t = document.createElement("table");
    t.className = "fp-table";
    t.innerHTML = "<thead><tr>" +
      '<th class="fp-th" data-k="name">名称</th>' +
      '<th class="fp-th" data-k="mtime">修改时间</th>' +
      "</tr></thead><tbody></tbody>";
    const tb = t.querySelector("tbody");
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
      empty.innerHTML = '<td colspan="2" style="padding:12px;color:var(--m);font-size:12px;">（无子文件夹）</td>';
      tb.append(empty);
    }
    t.querySelectorAll("th.fp-th").forEach(th => th.onclick = () => {
      const k = th.dataset.k;
      if (fpSort.key === k) fpSort.asc = !fpSort.asc; else fpSort = { key: k, asc: true };
      fpRender();
    });
    list.append(t);
  }
}

document.getElementById("fp-up").onclick = () => {
  if (!fpPath) return;
  // 去掉最后一级（"C:\Users" → "C:\"，"C:\" → ""）
  const norm = fpPath.replace(/\\+$/,"");
  const idx = norm.lastIndexOf("\\");
  fpPath = idx <= 2 ? (norm.length <= 3 ? "" : norm.slice(0, 3)) : norm.slice(0, idx);
  loadFolder();
};
document.getElementById("fp-cancel").onclick = () => document.getElementById("dlg-folder").close();
document.getElementById("fp-select").onclick = () => {
  if (fpPath) document.getElementById("dir").value = fpPath;
  document.getElementById("dlg-folder").close();
};
document.getElementById("form-new").onsubmit = async e => {
  e.preventDefault();
  const uris = document.getElementById("urls").value.split("\n").map(s => s.trim()).filter(Boolean);
  const dir = document.getElementById("dir").value.trim();
  if (!uris.length) return;
  await rpc("xdownload.addUri", [{ urls: uris, dir }]).then(gid => {
    if (gid) { try { localStorage.setItem("addts_" + gid, String(Date.now())); } catch (e) {} }
  }).catch(e => alert("添加失败：" + e));
  dlg.close(); document.getElementById("urls").value = ""; refresh();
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
  const key = lang === "auto" ? ((navigator.language || "zh-CN").toLowerCase().startsWith("zh") ? (navigator.language.toLowerCase().includes("tw") || navigator.language.toLowerCase().includes("hk") ? "zh-TW" : "zh-CN") : (navigator.language.toLowerCase().startsWith("ko") ? "ko" : "en")) : lang;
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
    "sec-download": ["并发与分段","最大并发任务数","单任务最大连接数","最小分段大小 (MB)","位图落盘间隔 (秒)","断电丢失进度上限"],
    "sec-bt": ["BT/磁力","DHT","分布式节点发现（推荐开启）","UPnP 端口映射","监听端口","做种比例","达到后停止做种（1.0 = 1:1）","做种时间 (分钟)"],
    "sec-network": ["代理","HTTP 代理","如 http://127.0.0.1:7890，留空直连","安全","TLS 证书校验","关闭后下载不再校验服务器证书（不推荐）"],
    "sec-upgrade": ["在线升级","更新通道","自动检查更新","每 24 小时检查一次","自动下载升级包","立即检查","检查更新"],
    "sec-about": ["关于","版本","许可证","官网","反馈"] };
  const EN = { "启动":"Startup","开机自启动":"Launch at startup","随 Windows 登录自动运行 XDownload":"Run XDownload on Windows login","目录":"Folders","默认下载目录":"Default download folder",
    "主题与语言":"Theme & language","界面语言":"Language","界面主题":"Theme","皮肤包":"Skin pack",
    "并发与分段":"Concurrency & splitting","最大并发任务数":"Max concurrent tasks","单任务最大连接数":"Max connections per task","最小分段大小 (MB)":"Min split size (MB)","位图落盘间隔 (秒)":"Bitmap persist interval (s)","断电丢失进度上限":"Max progress lost on power loss",
    "BT/磁力":"BT/Magnet","DHT":"DHT","分布式节点发现（推荐开启）":"Distributed peer discovery (recommended)","UPnP 端口映射":"UPnP port mapping","监听端口":"Listen port","做种比例":"Seed ratio","达到后停止做种（1.0 = 1:1）":"Stop seeding at ratio (1.0 = 1:1)","做种时间 (分钟)":"Seed time (minutes)",
    "代理":"Proxy","HTTP 代理":"HTTP proxy","如 http://127.0.0.1:7890，留空直连":"e.g. http://127.0.0.1:7890, empty = direct","安全":"Security","TLS 证书校验":"TLS certificate verification","关闭后下载不再校验服务器证书（不推荐）":"Disable download certificate checks (not recommended)",
    "在线升级":"Online upgrade","更新通道":"Update channel","自动检查更新":"Auto check updates","每 24 小时检查一次":"Check every 24 hours","自动下载升级包":"Auto download updates","立即检查":"Check now","检查更新":"Check for updates",
    "关于":"About","版本":"Version","许可证":"License","官网":"Website","反馈":"Feedback",
    "桌面快捷方式":"Desktop shortcut","在桌面创建 XDownload.lnk":"Create XDownload.lnk on the desktop",
    "快捷启动栏快捷方式":"Quick Launch shortcut","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"Create XDownload.lnk in the Windows Quick Launch toolbar",
    "添加":"Add",
    "应用基础行为配置，改动即时保存。":"App behavior settings. Changes are saved instantly." };
  const TW = { "启动":"啟動","开机自启动":"開機自啟動","随 Windows 登录自动运行 XDownload":"隨 Windows 登入自動執行 XDownload","目录":"目錄","默认下载目录":"預設下載目錄",
    "主题与语言":"主題與語言","界面语言":"介面語言","界面主题":"介面主題","皮肤包":"皮膚包",
    "并发与分段":"並發與分段","最大并发任务数":"最大並發任務數","单任务最大连接数":"單任務最大連接數","最小分段大小 (MB)":"最小分段大小 (MB)","位图落盘间隔 (秒)":"位圖落盤間隔 (秒)","断电丢失进度上限":"斷電丟失進度上限",
    "BT/磁力":"BT/磁力","分布式节点发现（推荐开启）":"分散式節點發現（建議開啟）","UPnP 端口映射":"UPnP 連接埠映射","监听端口":"監聽連接埠","做种比例":"做種比例","达到后停止做种（1.0 = 1:1）":"達到後停止做種（1.0 = 1:1）","做种时间 (分钟)":"做種時間 (分鐘)",
    "代理":"代理","HTTP 代理":"HTTP 代理","如 http://127.0.0.1:7890，留空直连":"如 http://127.0.0.1:7890，留空直連","安全":"安全","TLS 证书校验":"TLS 憑證校驗","关闭后下载不再校验服务器证书（不推荐）":"關閉後下載不再校驗伺服器憑證（不建議）",
    "在线升级":"線上升級","更新通道":"更新通道","自动检查更新":"自動檢查更新","每 24 小时检查一次":"每 24 小時檢查一次","自动下载升级包":"自動下載升級包","立即检查":"立即檢查","检查更新":"檢查更新",
    "关于":"關於","版本":"版本","许可证":"授權條款","官网":"官網","反馈":"意見回饋",
    "桌面快捷方式":"桌面捷徑","在桌面创建 XDownload.lnk":"在桌面建立 XDownload.lnk",
    "快捷启动栏快捷方式":"快捷啟動列捷徑","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"在 Windows 快捷啟動列（Quick Launch）建立 XDownload.lnk",
    "添加":"新增",
    "应用基础行为配置，改动即时保存。":"應用基礎行為配置，改動即時保存。" };
  const KO = { "启动":"시작","开机自启动":"시작 시 실행","随 Windows 登录自动运行 XDownload":"Windows 로그인 시 XDownload 실행","目录":"폴더","默认下载目录":"기본 다운로드 폴더",
    "主题与语言":"테마 및 언어","界面语言":"언어","界面主题":"테마","皮肤包":"스킨 팩",
    "并发与分段":"동시성 및 분할","最大并发任务数":"최대 동시 작업 수","单任务最大连接数":"작업당 최대 연결 수","最小分段大小 (MB)":"최소 분할 크기 (MB)","位图落盘间隔 (秒)":"비트맵 저장 간격 (초)","断电丢失进度上限":"정전 시 손실 상한",
    "BT/磁力":"BT/마그넷","分布式节点发现（推荐开启）":"분산 노드 발견 (권장)","UPnP 端口映射":"UPnP 포트 매핑","监听端口":"수신 포트","做种比例":"시딩 비율","达到后停止做种（1.0 = 1:1）":"비율 도달 시 시딩 중지 (1.0 = 1:1)","做种时间 (分钟)":"시딩 시간 (분)",
    "代理":"프록시","HTTP 代理":"HTTP 프록시","如 http://127.0.0.1:7890，留空直连":"예: http://127.0.0.1:7890, 빈칸 = 직접 연결","安全":"보안","TLS 证书校验":"TLS 인증서 검증","关闭后下载不再校验服务器证书（不推荐）":"다운로드 시 인증서 검증 비활성화 (비권장)",
    "在线升级":"온라인 업그레이드","更新通道":"업데이트 채널","自动检查更新":"자동 업데이트 확인","每 24 小时检查一次":"24시간마다 확인","自动下载升级包":"업데이트 자동 다운로드","立即检查":"지금 확인","检查更新":"업데이트 확인",
    "关于":"정보","版本":"버전","许可证":"라이선스","官网":"웹사이트","反馈":"피드백",
    "桌面快捷方式":"바탕 화면 바로 가기","在桌面创建 XDownload.lnk":"바탕 화면에 XDownload.lnk 만들기",
    "快捷启动栏快捷方式":"빠른 실행 바로 가기","在 Windows 快捷启动栏（Quick Launch）创建 XDownload.lnk":"Windows 빠른 실행(Quick Launch)에 XDownload.lnk 만들기",
    "添加":"추가",
    "应用基础行为配置，改动即时保存。":"앱 동작 설정. 변경 즉시 저장." };
  const dict = key === "en" ? EN : key === "zh-TW" ? TW : key === "ko" ? KO : null;
  document.querySelectorAll(".ssection h2, .srow .fl, .srow .fh, .settings-body .desc, #sc-desktop, #sc-quicklaunch").forEach(el => {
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
}
// 挂到 applyI18n 之后
const _origApplyI18n = applyI18n;
applyI18n = function() { _origApplyI18n(); applySettingsI18n(); };

function fillSettings(cfg) {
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
  document.getElementById("updateBannerText").textContent = "发现新版本 v" + ver + "，可立即升级（下载后自动校验并重启替换）";
  bar.style.display = "flex";
}
function hideUpdateBanner() {
  const bar = document.getElementById("updateBanner");
  if (bar) bar.style.display = "none";
}
async function pollUpdate(showInPage) {
  try {
    const info = await rpc("xdownload.checkUpdate");
    if (info && info.available) {
      showUpdateBanner(info.version);
      if (showInPage) updResult("发现新版本 v" + info.version + " ✓ 可点击横幅「立即升级」", true);
      return info;
    }
    if (showInPage) updResult("当前已是最新版本 ✓", true);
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
document.getElementById("btnUpdateNow").onclick = async () => {
  if (!confirm("下载并校验升级包，完成后自动重启替换，确定继续？")) return;
  try {
    const res = await rpc("xdownload.updateNow");
    updResult("升级进行中：" + res, true);
  } catch (e) { updResult("升级失败：" + e, false); }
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
  function hideSplash() {
    if (gone) return;
    gone = true;
    const sp = document.getElementById("bootSplash");
    if (!sp) return;
    sp.classList.add("hide");
    setTimeout(() => sp.remove(), 500);
  }
  // 15 秒兜底：前端初始化异常也强制移除
  setTimeout(hideSplash, 15000);
  // 引擎就绪探测：getInfo 成功即认为引擎可用
  (function probe() {
    if (gone) return;
    rpc("xdownload.getInfo").then(hideSplash).catch(() => setTimeout(probe, 300));
  })();
})();

// ---- 自定义标题栏窗口控制 ----
(function initTitlebar() {
  const T = window.__TAURI__ && window.__TAURI__.window;
  if (!T) return; // 浏览器模式无 Tauri IPC，隐藏控制按钮
  const cur = T.getCurrentWindow();
  const min = document.getElementById("tb-min");
  const max = document.getElementById("tb-max");
  const close = document.getElementById("tb-close");
  if (min) min.onclick = () => cur.minimize();
  if (max) max.onclick = () => cur.toggleMaximize();
  if (close) close.onclick = () => cur.close();
})();

// ---- 初始化 ----
async function init() {
  const th = localStorage.getItem("xd-theme") || "dark";
  document.documentElement.dataset.theme = th;
  document.getElementById("theme").value = th;
  document.getElementById("lang").value = lang;
  await loadLocale(); applyI18n();
  initSort();
  rpc("xdownload.setUiTheme", [th]).catch(() => {});
  loadSkins();
  refresh();
  setInterval(refresh, 800);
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
