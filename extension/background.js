// XDownload 接管扩展 — MV3 service worker
// 职责：
//   1. 右键菜单「用 XDownload 下载」→ 发送到本机引擎
//   2. 拦截浏览器下载（可选，默认关）→ 取消原下载并转交引擎
//   3. 状态徽标：引擎在线时显示 ✓

const DEFAULTS = {
  rpcBase: "http://127.0.0.1:16800",
  token: "",
  autoTakeover: false,
  extensions: [], // 空 = 全部接管；否则按扩展名过滤
};

const MENU_ID = "xd-download-link";

async function cfg() {
  const stored = await chrome.storage.local.get(DEFAULTS);
  return { ...DEFAULTS, ...stored };
}

function rpc(base, token, method, params) {
  const body = {
    jsonrpc: "2.0", id: Date.now(), method,
    params: params.length ? ["token:" + token, ...params] : [],
  };
  return fetch(base + "/jsonrpc", {
    method: "POST",
    headers: { "Content-Type": "application/json", "Authorization": "Bearer " + token },
    body: JSON.stringify(body),
  }).then(r => r.json()).then(j => {
    if (j.error) throw new Error(j.error.message);
    return j.result;
  });
}

async function sendToEngine(url) {
  const { rpcBase, token } = await cfg();
  try {
    const gid = await rpc(rpcBase, token, "aria2.addUri", [[url], {}]);
    notify("已交给 XDownload", url, false);
    badge("✓");
    return gid;
  } catch (e) {
    notify("XDownload 引擎未响应", "请确认程序已运行且 token 配置正确", true);
    badge("!");
    throw e;
  }
}

function badge(text) {
  chrome.action.setBadgeText({ text });
  setTimeout(() => chrome.action.setBadgeText({ text: "" }), 3000);
}

function notify(title, message, isError) {
  chrome.notifications.create({
    type: "basic", iconUrl: "icon.png", title, message,
  });
}

// ---- 右键菜单 ----
chrome.runtime.onInstalled.addListener(async () => {
  chrome.contextMenus.create({
    id: MENU_ID, title: "用 XDownload 下载", contexts: ["link"],
  });
});

chrome.contextMenus.onClicked.addListener(async (info) => {
  if (info.menuItemId === MENU_ID && info.linkUrl) {
    await sendToEngine(info.linkUrl);
  }
});

// ---- 拦截浏览器下载（可选） ----
chrome.downloads.onCreated.addListener(async (item) => {
  const { autoTakeover, extensions } = await cfg();
  if (!autoTakeover) return;
  const url = item.finalUrl || item.url;
  if (!/^https?:/i.test(url)) return;
  if (extensions.length) {
    const ext = url.split("?")[0].split(".").pop().toLowerCase();
    if (!extensions.includes(ext)) return;
  }
  try {
    await sendToEngine(url);
    chrome.downloads.cancel(item.id); // 取消浏览器原下载
    chrome.downloads.remove(item.id); // 清理 0B 残留记录
  } catch (e) { /* 引擎不在线：保留浏览器原下载 */ }
});

// ---- 引擎在线探测（徽标） ----
async function probe() {
  const { rpcBase, token } = await cfg();
  try {
    await rpc(rpcBase, token, "aria2.getGlobalStat", []);
    badge("✓");
  } catch (e) {
    badge("!");
  }
}
chrome.runtime.onStartup.addListener(probe);
probe();
setInterval(probe, 30_000);
