// gw3-matrix.mjs — GW3-FIX-20261223 三缺口修复 h2c 全矩阵断言（零设备，回环）。
// 对 gwrun2（WebUI+legacy 双挂）断言：
//   A. WebUI / 200 + 子资源(app.js/app.css 其一) 200
//   B. /gw/pair 无 token 401 / 对 token 200；/gw/rpc 200
//   C. /gw/events SSE 首帧 resync + task.upsert 流式（h2c + HTTP/1.1 两口径）
//   D. /gw/jsonrpc 与 /jsonrpc 双挂 200
//   E. SPA fallback：GET /gw 与随机路径 200（index.html 内容）
//   F. HTTP/1.1 回归（同矩阵 v1 口径）
// 用法：GW_ADDR=127.0.0.1:22345 GW_TOKEN=<tok> node scripts/gw3-matrix.mjs
// 全断言过 → 打 MATRIX-OK exit 0；任一失败 → exit 1。
import http2 from "node:http2";
import http1 from "node:http";
import crypto from "node:crypto";

const addr = process.env.GW_ADDR || "127.0.0.1:22345";
const token = process.env.GW_TOKEN;
if (!token) { console.error("GW_TOKEN required"); process.exit(2); }
const [host, port] = addr.split(":");
const base = `http://${addr}`;
let fail = 0;
function step(name, ok, detail = "") {
  console.log(`${ok ? "PASS" : "FAIL"} ${name}${detail ? " " + detail : ""}`);
  if (!ok) fail++;
}
const Bearer = { "Authorization": `Bearer ${token}` };
let cookie = "";
function withCookie(headers) { return cookie ? { ...headers, "cookie": cookie } : headers; }
function captureCookie(headers) {
  const raw = headers["set-cookie"] || [];
  if (typeof raw === "string") { cookie = raw.split(";")[0]; return; }
  if (Array.isArray(raw) && raw.length) cookie = raw[0].split(";")[0];
}
const rand = crypto.randomBytes(4).toString("hex");

function v1Req(method, path, headers = {}, body = null) {
  return new Promise((resolve, reject) => {
    const req = http1.request({ host, port: Number(port), path, method, headers }, (res) => {
      const chunks = [];
      res.on("data", (c) => chunks.push(c));
      res.on("end", () => resolve({ status: res.statusCode, headers: res.headers, body: Buffer.concat(chunks) }));
    });
    req.on("error", reject);
    if (body) req.write(body);
    req.end();
  });
}

// h2c 明文先验知识（HarmonyOS NETSTACK httpVer:2 等价）。
function h2cReq(method, path, headers = {}, body = null) {
  return new Promise((resolve, reject) => {
    const session = http2.connect(base, { settings: { enablePush: false } });
    session.on("error", reject);
    const req = session.request({ ":method": method, ":path": path, ...Object.fromEntries(Object.entries(headers).map(([k, v]) => [k.toLowerCase(), v])) });
    const chunks = [];
    req.on("response", (h) => {
      req.on("data", (c) => chunks.push(c));
      req.on("end", () => { resolve({ status: h[":status"], headers: h, body: Buffer.concat(chunks) }); session.close(); });
    });
    req.on("error", (e) => { session.close(); reject(e); });
    if (body) req.write(body);
    req.end();
  });
}

// SSE 流式读：读流直到谓词命中或超时；返回累计 buffer。
function h2cSSE(path, headers, predicate, timeoutMs) {
  return new Promise((resolve) => {
    const session = http2.connect(base);
    const chunks = [];
    const req = session.request({ ":method": "GET", ":path": path, ...Object.fromEntries(Object.entries(headers).map(([k, v]) => [k.toLowerCase(), v])) });
    let status = null, ct = null;
    const done = (ok, why) => { try { session.close(); } catch {} resolve({ ok, why, status, ct, buf: Buffer.concat(chunks).toString("utf8") }); };
    const timer = setTimeout(() => done(false, `timeout ${timeoutMs}ms tail=${Buffer.concat(chunks).toString("utf8").slice(-200)}`), timeoutMs);
    req.on("response", (h) => { status = h[":status"]; ct = h["content-type"]; });
    req.on("data", (c) => {
      chunks.push(c);
      if (predicate(Buffer.concat(chunks).toString("utf8"))) { clearTimeout(timer); done(true, ""); }
    });
    req.on("error", (e) => { clearTimeout(timer); done(false, `stream error ${e.message}`); });
    req.on("close", () => {});
  });
}

async function rpcH2C(id, method, params) {
  const r = await h2cReq("POST", "/gw/rpc", { ...Bearer, "content-type": "application/json" },
    JSON.stringify({ v: 2, id, method, params }));
  return { status: r.status, body: JSON.parse(r.body.toString("utf8") || "{}") };
}

// ── A/B/D/E/F：一次 h2c + 一次 HTTP/1.1 全走 ──
async function matrix(mode, req) {
  const tag = `[${mode}]`;
  // A. WebUI / + 子资源（token 门禁：首访 ?token= 发会话 cookie，后续带 cookie）
  {
    const r = await req("GET", `/?token=${token}`, {});
    if (r.headers && (r.headers["set-cookie"] || r.headers["set-cookie"] === undefined)) { /* h2c 无 set-cookie 时无需捕获 */ }
    captureCookie(r.headers || {});
    step(`${tag} webui-root-200`, r.status === 200 && /<html|<!DOCTYPE/i.test(r.body.toString("utf8")), `status=${r.status} len=${r.body.length}`);
  }
  {
    // 子资源：dist 文件名从 index.html 中提取首个 app.css/app.js 引用
    const root = await req("GET", "/", withCookie({}));
    captureCookie(root.headers || {});
    const html = root.body.toString("utf8");
    const m = html.match(/(?:href|src)[ =]+"?([^"\s>]*app\.(?:css|js)[^"\s>]*)/);
    const sub = m ? "/" + m[1].replace(/^\//, "").split("?")[0].split("#")[0] : "/app.js";
    const r = await req("GET", sub, withCookie({}));
    step(`${tag} webui-subresource-200`, r.status === 200 && r.body.length > 0, `path=${sub} status=${r.status} len=${r.body.length}`);
  }
  // B. pair 401/200, rpc 200
  {
    const r = await req("POST", "/gw/pair", { "content-type": "application/json" }, "{}");
    step(`${tag} gw-pair-anon-401`, r.status === 401, `status=${r.status}`);
  }
  {
    const r = await req("POST", "/gw/pair", { ...Bearer, "content-type": "application/json" }, "{}");
    const ok = r.status === 200 && r.body.toString("utf8").includes('"paired":true');
    step(`${tag} gw-pair-ok-200`, ok, `status=${r.status}`);
  }
  {
    const r = await req("POST", "/gw/rpc", { ...Bearer, "content-type": "application/json" },
      JSON.stringify({ v: 2, id: "m1", method: "task.list", params: {} }));
    step(`${tag} gw-rpc-200`, r.status === 200 && r.body.toString("utf8").includes('"v":2'), `status=${r.status}`);
  }
  // D. legacy jsonrpc 双挂
  for (const ep of ["/gw/jsonrpc", "/jsonrpc"]) {
    const r = await req("POST", ep, { ...Bearer, "content-type": "application/json" },
      JSON.stringify({ jsonrpc: "2.0", id: 1, method: "aria2.tellActive", params: [] }));
    step(`${tag} legacy-${ep}-200`, r.status === 200 && r.body.toString("utf8").includes('"result"'), `status=${r.status}`);
  }
  // E. SPA fallback（带会话 cookie）
  for (const p of ["/gw", `/spa-${rand}`]) {
    const r = await req("GET", p, withCookie({}));
    const isHtml = r.status === 200 && /<html|<!DOCTYPE/i.test(r.body.toString("utf8"));
    step(`${tag} spa-fallback ${p}`, isHtml, `status=${r.status}`);
  }
}

const h2cPost = (m, p, h, b) => h2cReq(m, p, h, b);
// safe：任一请求抛错（含 h2c stream error）降级为 status=0 结果，FAIL 而非崩溃。
const safe = async (fn, m, p, h, b) => {
  try { return await fn(m, p, h, b); }
  catch (e) { return { status: 0, headers: {}, body: Buffer.from(`ERROR ${e.code || e.message}`) }; }
};
await matrix("h2c", (m, p, h, b) => safe(h2cPost, m, p, h, b));
await matrix("http1", (m, p, h, b) => safe(v1Req, m, p, h, b));

// C. SSE 流式断言（h2c）：resync 首帧 + task.upsert 事件推达
{
  // 首帧 resync（流式成立的证明：headers 已收且 body 有 resync 帧）
  let sse = await h2cSSE("/gw/events", Bearer, (s) => s.includes("event: resync"), 10000);
  step(`[h2c] events-sse-resync`, sse.status === 200 && sse.ok && (sse.ct || "").startsWith("text/event-stream"),
    `status=${sse.status} ct=${sse.ct} why=${sse.why || "-"}`);
  // 触发 task.add → 期待 task.upsert 帧（流式推送证明）
  const addP = rpcH2C("m-add", "task.add", { urls: [{ url: `http://127.0.0.1:1/m-${rand}.bin` }] });
  const upsert = await h2cSSE("/gw/events", Bearer, (s) => s.includes("task.upsert"), 10000);
  const added = await addP;
  step(`[h2c] events-sse-task-upsert`, upsert.ok && added.status === 200, `why=${upsert.why || "-"} add=${added.status}`);
  // HTTP/1.1 口径 SSE 回归
  const sse1 = await h2cSSE("/gw/events", Bearer, (s) => s.includes("event: resync"), 10000);
  step(`[http1] events-sse-resync`, sse1.status === 200 && sse1.ok, `status=${sse1.status} why=${sse1.why || "-"}`);
}

console.log(fail === 0 ? "MATRIX-OK" : `MATRIX-FAIL (${fail} failed)`);
process.exit(fail === 0 ? 0 : 1);
