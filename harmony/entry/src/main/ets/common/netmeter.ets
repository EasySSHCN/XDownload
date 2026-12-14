/* MOBUI-F1-20261211：仅 WiFi 下载 / 计费网络确认（鸿蒙壳侧网络类型监听）。
 *
 * 职责（方案 §7 F1 / §8 HarmonyOS 行"网络监听"）：
 * - 用 @ohos.net.connection 注册默认网络能力变化（connection.register + netCapabilitiesChange 双通道），
 *   每次按默认网络的 NetCapabilities 判定计费与否：
 *   **NET_CAPABILITY_NOT_METERED 不存在 → 计费网络**（方案 §7 F1 判定口径，无枚举直读）。
 * - 变化才回调（去重 lastMetered），回调由 GatewayWebView 转成
 *   runJavaScript('window.nxdOnNetworkMetered(<bool>)')，WebUI app.js 已实现
 *   计费提示条 + toast（m.wifi.billing_warn，三端契约一致，WebUI 侧零改动）。
 * - 断网 / 取不到默认网络（netId=0）→ 'unknown'，**不提示**（避免离线误报计费警示）。
 * - startNetWatch / stopNetWatch 成对：页面 aboutToAppear 注册、aboutToDisappear 反注册，
 *   避免组件销毁后监听泄漏（重复 start 幂等，仅刷新回调）。
 * - 纯壳侧逻辑：不改网关连接/鉴权/回传核心逻辑，零三方依赖。
 */

import { connection } from '@kit.NetworkKit';
import { BusinessError } from '@kit.BasicServicesKit';
import { hilog } from '@kit.PerformanceAnalysisKit';

const TAG: string = 'xdownload-net';

/** 计费判定结果：metered=计费（蜂窝等）/free=非计费（WiFi/以太）/unknown=无网或读取失败 */
export type MeteredKind = 'metered' | 'free' | 'unknown';

/** 监听是否已注册（幂等保护） */
let watching: boolean = false;
/** 注册后的网络连接对象（NetConnection，API 19 以 createNetConnection 建立监听会话） */
let netConn: connection.NetConnection | null = null;
/** 上次已通知的判定（仅变化时触发 WebUI 回调；stop 后清空以便重新推送） */
let lastMetered: boolean | null = null;
/** 页面侧回调（GatewayWebView 注册） */
let onMetered: ((metered: boolean) => void) | null = null;

/** WebUI 回调节点语句（三端契约：window.nxdOnNetworkMetered(metered: boolean)） */
export function jsMeteredCall(metered: boolean): string {
  return `window.nxdOnNetworkMetered(${metered ? 'true' : 'false'})`;
}

/** NetCapabilities → 是否计费：NET_CAPABILITY_NOT_METERED 缺失即计费（§7 F1） */
function capsMetered(caps: connection.NetCapabilities): boolean {
  const list: Array<connection.NetCap> = caps.networkCap ?? [];
  return list.indexOf(connection.NetCap.NET_CAPABILITY_NOT_METERED) < 0;
}

/** 指定网络句柄的计费判定（netId=0 视为无网络 → unknown） */
function kindOf(handle: connection.NetHandle): MeteredKind {
  try {
    if (handle === undefined || handle === null || handle.netId === 0) {
      return 'unknown';
    }
    const caps: connection.NetCapabilities = connection.getNetCapabilitiesSync(handle);
    return capsMetered(caps) ? 'metered' : 'free';
  } catch (e) {
    hilog.warn(0, TAG, 'read net caps failed: %{public}s', (e as Error).message);
    return 'unknown';
  }
}

/** 当前默认网络的计费判定（页面加载完成时补一次初始值，WebUI 才有初始态） */
export function currentMeteredKind(): MeteredKind {
  try {
    return kindOf(connection.getDefaultNetSync());
  } catch (e) {
    hilog.warn(0, TAG, 'getDefaultNetSync failed: %{public}s', (e as Error).message);
    return 'unknown';
  }
}

/** 判定 → 回调（变化才触发；unknown 不提示） */
function emit(kind: MeteredKind): void {
  if (kind === 'unknown') {
    return;
  }
  const metered: boolean = kind === 'metered';
  if (lastMetered === metered) {
    return;
  }
  lastMetered = metered;
  hilog.info(0, TAG, 'network metered → %{public}s', metered ? 'true' : 'false');
  const cb = onMetered;
  if (cb !== null) {
    try {
      cb(metered);
    } catch (e) {
      hilog.warn(0, TAG, 'metered callback failed: %{public}s', (e as Error).message);
    }
  }
}

/** 按需推送当前判定（页面加载完成时调用，等价"首次通知"） */
export function pushCurrentMetered(): void {
  emit(currentMeteredKind());
}

/** 注册默认网络能力变化监听（幂等；页面 aboutToAppear 调用）
 *  API 19 口径：connection.createNetConnection() 建立监听会话 → on('netAvailable') 取新默认网络、
 *  on('netCapabilitiesChange') 取同一网络的承载能力变化 → register() 才开始派发。 */
export function startNetWatch(cb: (metered: boolean) => void): void {
  onMetered = cb;
  if (!watching) {
    try {
      const conn: connection.NetConnection = connection.createNetConnection();
      // ① 默认网络可用/切换（切网、进出飞行模式、WiFi↔蜂窝）
      conn.on('netAvailable', (handle: connection.NetHandle) => {
        emit(kindOf(handle));
      });
      // ② 承载能力变化（同一网络被系统改为计量/非计量）
      conn.on('netCapabilitiesChange', (info: connection.NetCapabilityInfo) => {
        emit(kindOf(info.netHandle));
      });
      // ③ 订阅生效（不 register 不会派发事件）
      conn.register((err: BusinessError) => {
        if (err) {
          hilog.warn(0, TAG, 'net watch register error: %{public}d', err.code);
          return;
        }
        hilog.info(0, TAG, '%{public}s', 'net watch registered');
      });
      netConn = conn;
      watching = true;
    } catch (e) {
      hilog.warn(0, TAG, 'createNetConnection failed: %{public}s', (e as Error).message);
    }
  }
  pushCurrentMetered();
}

/** 反注册（页面 aboutToDisappear 调用；可重复调用） */
export function stopNetWatch(): void {
  onMetered = null;
  lastMetered = null;
  if (!watching) {
    return;
  }
  const conn: connection.NetConnection | null = netConn;
  watching = false;
  netConn = null;
  if (conn !== null) {
    try {
      conn.unregister((err: BusinessError) => {
        if (err) {
          hilog.warn(0, TAG, 'net watch unregister error: %{public}d', err.code);
        }
      });
    } catch (e) {
      hilog.warn(0, TAG, 'net watch unregister throw: %{public}s', (e as Error).message);
    }
  }
}
