// PAIR-PREFILL-20261222（E2E 窗二前置）：配对页 debug prefill 纯函数面。
// 背景：mobile/docs/p4/e2e-ch-b-20261222/confirm.md P1=FAIL——UI 自动化被键盘漂移/
// BACK 退出/通知栏抢占三重干扰，配对页 TextInput 无法稳定操作。
// 绕开方案 = want 参数预填（对齐 Android 壳 xdUiPrefillUrl 先例）：
//   aa start --ps xdPairHost <host> --ps xdPairPort <port> --ps xdPairToken <token>
//            --ps xdPairAutoSubmit 1
// → EntryAbility onCreate/onNewWant 解析（本文件 parsePairPrefill）→ AppStorage 中转
//   → Index.ets 配对页 TextInput 预填，xdPairAutoSubmit=1 时自动触发「保存并进入」提交。
// 口径：调试壳 = 无条件启用（不区分 debug/release 构建，如实标注）；错误 token 场景
// 同样可用（xdPairToken=错值 → /gw/pair 401 → 配对页错误横幅），供 401 路径取证。

/** want 参数名表（aa start --ps <name> <value>） */
export const XD_PAIR_HOST: string = 'xdPairHost';
export const XD_PAIR_PORT: string = 'xdPairPort';
export const XD_PAIR_TOKEN: string = 'xdPairToken';
export const XD_PAIR_AUTO_SUBMIT: string = 'xdPairAutoSubmit';

/** 解析结果（present=false 表示参数缺失/全空，壳侧零副作用） */
export interface PairPrefill {
  present: boolean;
  host: string;
  port: string;
  token: string;
  autoSubmit: boolean;
}

/**
 * want.parameters → PairPrefill（纯函数，单测锁定）。
 * want.parameters 值类型为 string|number|boolean|Object，统一 String() 归一；
 * xdPairHost 缺失/为空 → present=false（无 host 无法构成网关基址）。
 * xdPairAutoSubmit 为真：'1' / 'true' / 数字 1（其余含缺失/'0' 均视为 false）。
 */
export function parsePairPrefill(params?: Record<string, Object>): PairPrefill {
  const out: PairPrefill = { present: false, host: '', port: '', token: '', autoSubmit: false };
  if (!params) {
    return out;
  }
  const host: string = String(params[XD_PAIR_HOST] ?? '').trim();
  if (host.length === 0) {
    return out;
  }
  out.present = true;
  out.host = host;
  out.port = String(params[XD_PAIR_PORT] ?? '').trim();
  out.token = String(params[XD_PAIR_TOKEN] ?? '');
  const as: string = String(params[XD_PAIR_AUTO_SUBMIT] ?? '').trim().toLowerCase();
  out.autoSubmit = (as === '1' || as === 'true');
  return out;
}

/**
 * host(+port) → 网关基址 URL（纯函数，单测锁定）。
 * · host 已带 http(s):// 前缀 → 原样透传（port 忽略，调用方自拼完整 URL 的场景）；
 * · 裸 host：LAN debug 网关走 http（非 https，与 E2E runner GATEWAY_LISTEN=<LAN_HOST>:22445 一致）；
 *   port 非空拼 `http://host:port`，为空拼 `http://host`；
 * · host 空 → ''（无有效输入）。
 */
export function buildPairPrefillUrl(host: string, port: string): string {
  const h: string = (host ?? '').trim();
  if (h.length === 0) {
    return '';
  }
  if (/^https?:\/\//i.test(h)) {
    return h;
  }
  const p: string = (port ?? '').trim();
  return p.length > 0 ? `http://${h}:${p}` : `http://${h}`;
}
