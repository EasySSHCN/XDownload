"use strict";
document.addEventListener("DOMContentLoaded", async () => {
  const { rpcBase, token } = await chrome.storage.local.get({
    rpcBase: "http://127.0.0.1:16800", token: "",
  });
  const el = document.getElementById("status");
  try {
    const r = await fetch(rpcBase + "/jsonrpc", {
      method: "POST",
      headers: { "Content-Type": "application/json", "Authorization": "Bearer " + token },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "aria2.getGlobalStat", params: [] }),
    });
    const j = await r.json();
    if (j.error) throw new Error(j.error.message);
    el.innerHTML = `引擎在线 ✓　活跃任务 <b>${j.result.numActive}</b>`;
    el.className = "row ok";
  } catch (e) {
    el.innerHTML = `引擎未响应 ✗（请启动 XDownload）`;
    el.className = "row bad";
  }
});
