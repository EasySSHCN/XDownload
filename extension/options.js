"use strict";
const DEFAULTS = {
  rpcBase: "http://127.0.0.1:16800",
  token: "",
  autoTakeover: false,
  extensions: "",
};

async function load() {
  const stored = await chrome.storage.local.get(DEFAULTS);
  document.getElementById("rpcBase").value = stored.rpcBase;
  document.getElementById("token").value = stored.token;
  document.getElementById("autoTakeover").checked = stored.autoTakeover;
  document.getElementById("extensions").value = stored.extensions.join ? stored.extensions.join(",") : stored.extensions;
}
document.addEventListener("DOMContentLoaded", load);

document.getElementById("save").onclick = async () => {
  await chrome.storage.local.set({
    rpcBase: document.getElementById("rpcBase").value.trim() || DEFAULTS.rpcBase,
    token: document.getElementById("token").value.trim(),
    autoTakeover: document.getElementById("autoTakeover").checked,
    extensions: document.getElementById("extensions").value.split(",").map(s => s.trim()).filter(Boolean),
  });
  document.getElementById("saved").textContent = "已保存 ✓";
  setTimeout(() => document.getElementById("saved").textContent = "", 1500);
};
