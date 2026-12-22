// gw-selftest.mjs — Harmony 壳侧（模拟手机客户端）经 PC 网关端点的全链自测。
// 链路：pairing（无 token 401 → 有 token paired）→ task.add → task.update
// （patch 语义，运行态）→ /gw/events SSE 进度事件（task.upsert completed）→
// 错误面抽查 → exit 0。仅 127.0.0.1，零外呼。
const addr = process.env.GW_ADDR;            // e.g. 127.0.0.1:53421
const token = process.env.GW_TOKEN;          // 32-hex
const fixtureUrl = process.env.FIXTURE_URL;  // local httptest fixture
if (!addr || !token || !fixtureUrl) {
  console.error("GW_ADDR/GW_TOKEN/FIXTURE_URL required");
  process.exit(2);
}
const base = `http://${addr}`;
const H = { "Authorization": `Bearer ${token}`, "Content-Type": "application/json" };
let fail = 0;
function step(name, ok, detail = "") {
  console.log(`${ok ? "PASS" : "FAIL"} ${name}${detail ? " " + detail : ""}`);
  if (!ok) fail++;
}
async function rpc(id, method, params) {
  const res = await fetch(`${base}/gw/rpc`, {
    method: "POST", headers: H,
    body: JSON.stringify({ v: 2, id, method, params }),
  });
  return { status: res.status, body: await res.json() };
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// --- 1/2. pairing 安全面：无 token / 错 token 均 401（无匿名面） ---
{
  const res = await fetch(`${base}/gw/pair`, { method: "POST" });
  step("pair-anon-401", res.status === 401, `status=${res.status}`);
}
{
  const res = await fetch(`${base}/gw/pair`, {
    method: "POST", headers: { "Authorization": "Bearer " + "0".repeat(32) },
  });
  step("pair-badtoken-401", res.status === 401, `status=${res.status}`);
}
// --- 3. pairing：正确 token → paired + engine.info v2 ---
{
  const res = await fetch(`${base}/gw/pair`, { method: "POST", headers: H });
  const body = await res.json();
  const cv = body?.engine?.contractVersion ?? 0;
  step("pair-ok", res.status === 200 && body.paired === true && cv === 2,
    `contractVersion=${cv} caps=${(body?.engine?.caps || []).length}`);
}
// --- 4. task.add（v2 语义） ---
let addId = "";
{
  const { status, body } = await rpc("s-add", "task.add", {
    urls: [{ url: fixtureUrl }],
    options: { fileName: "gw-selftest.bin" },
  });
  const tasks = body?.result?.tasks || [];
  if (tasks.length === 1) addId = tasks[0].id;
  step("task-add", status === 200 && body.error === undefined && tasks.length === 1,
    `gid=${tasks[0]?.id ?? "?"} err=${JSON.stringify(body.error ?? null)}`);
}
// --- 5. task.update：运行态 patch {limitBps}（全 v2 patch 语义） ---
{
  let ok = false, lastErr = null, completed = false;
  for (let i = 0; i < 100 && !ok && !completed; i++) {
    const { body } = await rpc("s-upd", "task.update", { id: addId, patch: { limitBps: 123456 } });
    if (body.error === undefined) { ok = true; break; }
    lastErr = body.error?.code;
    if (lastErr === "E_NOT_FOUND") break;
    const g = await rpc("s-get", "task.get", { id: addId });
    if (g.body?.result?.state === "completed" || g.body?.result?.state === "failed") { completed = true; break; }
    await sleep(20);
  }
  step("task-update", ok, `err=${JSON.stringify(lastErr)}`);
  const g = await rpc("s-get", "task.get", { id: addId });
  const lim = g.body?.result?.limitBps;
  step("task-update-readback", lim === 123456, `limitBps=${lim}`);
}
// --- 6. /gw/events SSE：resync 快照 + task.upsert 进度/完成事件 ---
{
  const res = await fetch(`${base}/gw/events?token=${encodeURIComponent(token)}`);
  step("events-open", res.status === 200 && (res.headers.get("content-type") || "").includes("text/event-stream"),
    `status=${res.status}`);
  if (res.status !== 200) process.exit(1);
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = "";
  let gotResync = false, gotUpsertCompleted = false, sawProgress = false;
  const deadline = Date.now() + 60000;
  while (Date.now() < deadline) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += dec.decode(value, { stream: true });
    let idx;
    while ((idx = buf.indexOf("\n\n")) >= 0) {
      const frame = buf.slice(0, idx); buf = buf.slice(idx + 2);
      if (frame.startsWith("event: resync")) { gotResync = true; continue; }
      if (!frame.startsWith("data:")) continue;
      let ev; try { ev = JSON.parse(frame.slice(5).trim()); } catch { continue; }
      if (ev.type === "task.upsert" && ev.data?.task?.id === addId) {
        const st = ev.data.task.state;
        if (st === "downloading" || st === "connecting" || st === "verifying") sawProgress = true;
        if (st === "completed") gotUpsertCompleted = true;
      }
      if (gotUpsertCompleted) break;
    }
    if (gotUpsertCompleted) break;
  }
  step("events-resync", gotResync);
  step("events-progress", sawProgress, sawProgress ? "saw mid-state upsert" : "no mid-progress frame (fast fixture)");
  step("events-completed", gotUpsertCompleted, `id=${addId}`);
  try { await reader.cancel(); } catch {}
}
// --- 7. 错误面抽查：unknown method → E_INVALID；v1 信封 → E_VERSION ---
{
  const u = await rpc("s-unk", "no.such.method", {});
  step("err-unknown-method", u.body?.error?.code === "E_INVALID", `code=${u.body?.error?.code}`);
  const res = await fetch(`${base}/gw/rpc`, {
    method: "POST", headers: H, body: JSON.stringify({ v: 1, id: "x", method: "task.list" }),
  });
  const b = await res.json();
  step("err-v1-rejected", b?.error?.code === "E_VERSION", `code=${b?.error?.code}`);
}
console.log(fail === 0 ? "SELFTEST-OK" : `SELFTEST-FAIL count=${fail}`);
process.exit(fail === 0 ? 0 : 1);
