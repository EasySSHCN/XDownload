/* MOBUI-F3-20261211：引擎下载进度数据源（鸿蒙壳侧，通知栏"整体速度 + 当前任务"）。
 *
 * 职责（方案 §7 F3"下载中：前台通知显示整体速度 + 当前任务；完成：系统通知"）：
 * WebUI 侧不回推引擎整体速度（只有 window.nxdOnProgress 回传进度，见 sharebridge 注释），
 * 故壳侧直接走网关同一 RPC 通道取数——与 app.js `rpc()` **完全同构**：
 *   POST <gwBase>jsonrpc   body {jsonrpc:"2.0", id, method, params:[]}
 *   header Content-Type: application/json + Authorization: Bearer <rpc-token>
 * 方法：`aria2.tellActive` 取活动任务（downloadSpeed / completedLength / totalLength /
 * files[0].path / bittorrent.info.name），`aria2.tellStopped` 在任务离开活动列表后判定
 * completed/error 终态。
 *
 * 节流与生命周期：5s 一轮（与 WebUI pollStat 同频），上一轮未回则跳过（running 闸），
 * stop() 后不再复发；**stop() 之后在途的 jsonrpc 迟到返回也不会再投递**（stopped 闸，
 * 回调首行判断，见 class 字段注释）；回调交 GatewayWebView 决定发/撤通知（本模块不碰通知 API）。
 * 零三方依赖；解析全部 try/catch，畸形响应静默跳过（不打扰下载）。
 */

import { http } from '@kit.NetworkKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { t, tf } from './i18n';

const TAG: string = 'xdownload-eng';
const POLL_MS: number = 5000;

interface RpcError {
  code?: number;
  message?: string;
}

interface RpcEnvelope {
  result?: Object;
  error?: RpcError;
}

interface AriaFile {
  path?: string;
}

interface AriaBtInfo {
  name?: string;
}

interface AriaBt {
  info?: AriaBtInfo;
}

interface AriaTask {
  gid?: string;
  status?: string;
  totalLength?: string;
  completedLength?: string;
  downloadSpeed?: string;
  files?: Array<AriaFile>;
  bittorrent?: AriaBt;
}

interface RpcCall {
  jsonrpc: string;
  id: number;
  method: string;
  params: Array<string>;
}

/** 本轮内判定结束的任务（完成/失败） */
export interface EngineFinished {
  name: string;
  ok: boolean;
}

/** 一次轮询快照（通知回调的入参） */
export interface EngineSnapshot {
  /** 活动任务数 */
  active: number;
  /** 整体速度（活动任务 downloadSpeed 之和，bytes/s） */
  speed: number;
  /** 当前任务显示名（首个活动任务） */
  name: string;
  /** 当前任务进度（0-100；-1=总长未知） */
  pct: number;
  /** 本轮消失于活动列表的任务终态 */
  finished: Array<EngineFinished>;
}

/** 速度格式化：单位随词条（§4.5 第 5 条，禁止硬编码 "MB/s"） */
export function fmtSpeed(bytesPerSec: number): string {
  if (bytesPerSec >= 1048576) {
    return tf('unit.speed.mb', [(bytesPerSec / 1048576).toFixed(1)]);
  }
  if (bytesPerSec >= 1024) {
    return tf('unit.speed.kb', [(bytesPerSec / 1024).toFixed(0)]);
  }
  return tf('unit.speed.b', [String(Math.round(bytesPerSec))]);
}

/** 数值字段容错解析（"123" → 123；缺失/NaN → 0） */
function numOf(raw: string | undefined): number {
  const n: number = Number(raw ?? '');
  return Number.isFinite(n) && n > 0 ? n : 0;
}

/** 路径/名称取基本名（files[0].path 可能是远端完整路径） */
function baseName(path: string): string {
  const s: string = (path ?? '').replace(/[\\/]+$/, '');
  const at: number = s.lastIndexOf('/');
  const name: string = at >= 0 ? s.substring(at + 1) : s;
  return name.length > 0 ? name : t('notice.engUnnamed');
}

/** 任务显示名：BT 优先 info.name，否则首个文件基本名 */
function taskName(task: AriaTask): string {
  try {
    const bt: AriaBt | undefined = task.bittorrent;
    const btName: string | undefined = bt?.info?.name;
    if (btName !== undefined && btName.length > 0) {
      return btName;
    }
    const files: Array<AriaFile> = task.files ?? [];
    if (files.length > 0) {
      return baseName(files[0].path ?? '');
    }
  } catch (e) {
    // 畸形任务对象 → 走兜底名
  }
  return t('notice.engUnnamed');
}

/** 引擎进度轮询器（每个 GatewayWebView 实例一个） */
export class EngineWatch {
  private base: string = '';
  private token: string = '';
  private timer: number = -1;
  private running: boolean = false;
  private busy: boolean = false;
  /**
   * P2-20261211：`stop()` 后置 true、`start()` 复位。
   *
   * 为什么需要它：`stop()` 只能 `clearTimeout` 干掉**下一轮**，杀不掉**已在途**的 jsonrpc——
   * 请求返回后 `.then`/`.catch` 照样排队执行并把快照交给 onTick，于是「页面已销毁/已退出 Web 态」
   * 之后仍然发通知、刷状态（GO 回调里撤通知的 GatewayWebView 可能已不在前台）。
   * 故 tellActive / tellStopped / 两个 catch / emit 的回调**首行**统一判 `stopped`，命中即丢结果，
   * 既不再触发 onTick，也不再排下一轮。
   */
  private stopped: boolean = false;
  /** 上轮活动任务 gid → 显示名（用于离开活动列表时判定终态） */
  private seen: Map<string, string> = new Map<string, string>();
  private onTick: (snap: EngineSnapshot) => void = (snap: EngineSnapshot): void => {
  };

  /** 启动（幂等：先停旧的）。base 需已归一化（尾斜杠），token 可为空串 */
  start(base: string, token: string, onTick: (snap: EngineSnapshot) => void): void {
    this.stop();
    if (base.length === 0) {
      return;
    }
    // 复位停止标志（stop() 已置 true）：本轮起新回调恢复投递
    this.stopped = false;
    this.base = base;
    this.token = token;
    this.onTick = onTick;
    this.running = true;
    this.seen.clear();
    this.tick();
  }

  /** 停止轮询（页面销毁/退出 Web 态）：清定时器 + 置 stopped 丢弃在途响应（见 stopped 注释） */
  stop(): void {
    this.stopped = true;
    this.running = false;
    this.busy = false;
    if (this.timer >= 0) {
      clearTimeout(this.timer);
      this.timer = -1;
    }
  }

  private schedule(): void {
    if (!this.running) {
      return;
    }
    if (this.timer >= 0) {
      clearTimeout(this.timer);
    }
    this.timer = setTimeout(() => {
      this.timer = -1;
      this.tick();
    }, POLL_MS);
  }

  /** 单轮：取活动任务 → 组装快照 → 判定终态 → 交回调 → 排下一轮 */
  private tick(): void {
    if (!this.running) {
      return;
    }
    if (this.busy) {
      this.schedule();
      return;
    }
    this.busy = true;
    this.rpcList('aria2.tellActive').then((tasks: Array<AriaTask>) => {
      // 首行判 stopped：stop() 后在途响应到达 → 直接丢弃（不组快照、不排下一轮）
      if (this.stopped) {
        return;
      }
      const live: Set<string> = new Set<string>();
      const gone: Array<string> = [];
      const goneNames: Map<string, string> = new Map<string, string>();
      let speed: number = 0;
      let name: string = '';
      let pct: number = -1;
      for (let i = 0; i < tasks.length; i++) {
        const task: AriaTask = tasks[i];
        const gid: string = task.gid ?? '';
        if (gid.length > 0) {
          live.add(gid);
          if (!this.seen.has(gid)) {
            this.seen.set(gid, taskName(task));
          }
        }
        speed += numOf(task.downloadSpeed);
        if (i === 0) {
          name = taskName(task);
          const total: number = numOf(task.totalLength);
          pct = total > 0 ? Math.floor(numOf(task.completedLength) * 100 / total) : -1;
        }
      }
      // 上轮在活动列表、本轮消失 → 判定终态（tellStopped 查 status）
      this.seen.forEach((value: string, key: string) => {
        if (!live.has(key)) {
          gone.push(key);
          goneNames.set(key, value);
        }
      });
      for (let i = 0; i < gone.length; i++) {
        this.seen.delete(gone[i]);
      }
      if (gone.length === 0) {
        this.emit({ active: tasks.length, speed: speed, name: name, pct: pct, finished: [] });
        return;
      }
      this.rpcList('aria2.tellStopped').then((stoppedTasks: Array<AriaTask>) => {
        // 首行判 stopped：停止后迟到的终态响应不得再触发完成通知
        if (this.stopped) {
          return;
        }
        const status: Map<string, string> = new Map<string, string>();
        for (let i = 0; i < stoppedTasks.length; i++) {
          const gid: string = stoppedTasks[i].gid ?? '';
          if (gid.length > 0) {
            status.set(gid, stoppedTasks[i].status ?? '');
          }
        }
        const finished: Array<EngineFinished> = [];
        for (let i = 0; i < gone.length; i++) {
          const gid: string = gone[i];
          const st: string = status.get(gid) ?? '';
          // 状态未知（服务端未返回）保守按完成处理，避免漏发完成通知
          const ok: boolean = st === 'done';
          finished.push({ name: goneNames.get(gid) ?? name, ok: ok });
        }
        this.emit({ active: tasks.length, speed: speed, name: name, pct: pct, finished: finished });
      }).catch(() => {
        // 首行判 stopped：tellStopped 失败后也不得用兜底快照发通知
        if (this.stopped) {
          return;
        }
        const finished: Array<EngineFinished> = [];
        for (let i = 0; i < gone.length; i++) {
          finished.push({ name: goneNames.get(gone[i]) ?? name, ok: true });
        }
        this.emit({ active: tasks.length, speed: speed, name: name, pct: pct, finished: finished });
      });
    }).catch((e: Error) => {
      // 首行判 stopped：停止后 tellActive 失败（含超时/网关已销毁）不再打日志、不排下一轮
      if (this.stopped) {
        return;
      }
      hilog.warn(0, TAG, 'tellActive failed: %{public}s', e.message);
      this.busy = false;
      this.schedule();
    });
  }

  /** 交快照给回调；stopped 后一律丢弃（onTick 不再触发通知/状态更新），也不排下一轮 */
  private emit(snap: EngineSnapshot): void {
    if (this.stopped) {
      this.busy = false;
      return;
    }
    this.busy = false;
    try {
      this.onTick(snap);
    } catch (e) {
      hilog.warn(0, TAG, 'onTick throw: %{public}s', (e as Error).message);
    }
    this.schedule();
  }

  /** 调 engine RPC（与 app.js rpc() 同构：无位置参数、token 走 Authorization 头） */
  private rpcList(method: string): Promise<Array<AriaTask>> {
    return new Promise<Array<AriaTask>>((resolve, reject) => {
      const req = http.createHttp();
      const call: RpcCall = {
        jsonrpc: '2.0',
        id: Date.now(),
        method: method,
        params: []
      };
      req.request(`${this.base}jsonrpc`, {
        method: http.RequestMethod.POST,
        header: {
          'Content-Type': 'application/json',
          'Authorization': 'Bearer ' + this.token
        },
        extraData: JSON.stringify(call),
        connectTimeout: 6000,
        readTimeout: 6000,
        usingCache: false
      }).then((resp: http.HttpResponse) => {
        try {
          req.destroy();
        } catch (e) {
        }
        try {
          const txt: string = String(resp.result ?? '');
          const env: RpcEnvelope = JSON.parse(txt) as RpcEnvelope;
          if (env.error !== undefined) {
            reject(new Error(env.error.message ?? 'rpc error'));
            return;
          }
          const raw: Object | undefined = env.result;
          if (!Array.isArray(raw)) {
            resolve([]);
            return;
          }
          resolve(raw as Array<AriaTask>);
        } catch (e) {
          reject(new Error('rpc parse failed'));
        }
      }).catch((err: Error) => {
        try {
          req.destroy();
        } catch (e) {
        }
        reject(err);
      });
    });
  }
}
