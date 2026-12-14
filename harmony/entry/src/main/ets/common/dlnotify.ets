/* MOBUI-F3-20261211：通知中心（鸿蒙壳）——常驻进度通知 + 完成通知 + 点击拉起 UIAbility。
 *
 * 职责（方案 §7 F3 / §8 回传桥行"进度通知化"）：
 * - requestNotifyPermission：首次进入 Web 态时按需 requestEnableNotification
 *   （API 19 起发布通知需用户授权；2026-12-11 审计 P1 项"未 requestEnableNotification"由此消解）。
 * - publish：统一发布入口——id 2001=回传下载（nxd.downloadTask）、2002=引擎常驻进度、
 *   2003=引擎完成/失败；文案由调用方经 i18n 四语言词条给出。
 * - primeClickAgent：构建 WantAgent（START_ABILITY → EntryAbility），**通知点击拉起 UIAbility**
 *   （方案 §7 F3 / §8 要求）；模块级缓存，首次解析后所有通知复用。
 * - cancel：终态/空闲时撤销常驻通知（避免通知栏悬挂"下载中"）。
 *
 * API 19 兼容：与 Index.ets 原实现同口径——
 * ① content.contentType（非 notificationContentType）；
 * ② ContentType 枚举取自 @ohos.notification（与 notificationManager.ContentType 成员集不同，
 *    双模块 nominal 不兼容）；
 * ③ additionalText 不在 NotificationBasicContent 声明里，但系统按 basic 文本第三行渲染，
 *    原实现已按此路径落地，保持语义（文件名/保存路径）。
 * 零三方依赖；通知权限缺失时全部静默降级（不打断下载/页面）。
 */

import { common, wantAgent, WantAgent } from '@kit.AbilityKit';
import { notificationManager } from '@kit.NotificationKit';
import notification from '@ohos.notification';
import { hilog } from '@kit.PerformanceAnalysisKit';

const TAG: string = 'xdownload-notify';

/** 回传下载（nxd.downloadTask）通知 id：开始/进度/失败/完成共用，覆盖式更新 */
export const NOTIFY_ID_HANDOFF: number = 2001;
/** 引擎下载常驻进度通知 id（整体速度 + 当前任务） */
export const NOTIFY_ID_ENGINE: number = 2002;
/** 引擎任务结束（完成/失败）通知 id */
export const NOTIFY_ID_ENGINE_DONE: number = 2003;

/** 是否已弹过授权（每进程一次） */
let asked: boolean = false;
/** 点击拉起用的 WantAgent 缓存（首次解析成功后复用） */
let clickAgent: WantAgent | null = null;

/** 按需申请通知授权：已开启则不动，否则弹系统授权框（失败仅记日志） */
export function requestNotifyPermission(ctx: common.UIAbilityContext): void {
  if (asked) {
    return;
  }
  asked = true;
  try {
    notificationManager.isNotificationEnabled().then((on: boolean) => {
      if (on) {
        return;
      }
      notificationManager.requestEnableNotification(ctx).catch((e: Error) => {
        hilog.warn(0, TAG, 'requestEnableNotification denied: %{public}s', e.message);
      });
    }).catch((e: Error) => {
      hilog.warn(0, TAG, 'isNotificationEnabled failed: %{public}s', e.message);
    });
  } catch (e) {
    hilog.warn(0, TAG, 'notify permission probe throw: %{public}s', (e as Error).message);
  }
}

/** 预构建"点击通知 → 拉起 EntryAbility"的 WantAgent（幂等，解析后缓存） */
export function primeClickAgent(ctx: common.UIAbilityContext): void {
  if (clickAgent !== null) {
    return;
  }
  try {
    const info: wantAgent.WantAgentInfo = {
      wants: [
        {
          bundleName: ctx.abilityInfo.bundleName,
          abilityName: ctx.abilityInfo.name
        }
      ],
      actionType: wantAgent.OperationType.START_ABILITY,
      requestCode: 1,
      actionFlags: [wantAgent.WantAgentFlags.UPDATE_PRESENT_FLAG]
    };
    wantAgent.getWantAgent(info).then((a: WantAgent) => {
      clickAgent = a;
      hilog.info(0, TAG, '%{public}s', 'notification click agent ready');
    }).catch((e: Error) => {
      hilog.warn(0, TAG, 'getWantAgent failed: %{public}s', e.message);
    });
  } catch (e) {
    hilog.warn(0, TAG, 'primeClickAgent throw: %{public}s', (e as Error).message);
  }
}

/** 发布（或按 id 覆盖更新）一条基础文本通知；ongoing=true 为常驻态（不可滑除） */
export function publish(id: number, title: string, text: string, additional: string,
  ongoing: boolean): void {
  try {
    const request: notificationManager.NotificationRequest = {
      id: id,
      isOngoing: ongoing,
      content: {
        contentType: notification.ContentType.NOTIFICATION_CONTENT_BASIC_TEXT,
        normal: {
          title: title,
          text: text,
          additionalText: additional
        }
      }
    };
    // 点击拉起 UIAbility（agent 未就绪时退化为普通通知，不影响文案与进度）
    if (clickAgent !== null) {
      request.wantAgent = clickAgent;
    }
    notificationManager.publish(request).catch((e: Error) => {
      hilog.warn(0, TAG, 'publish %{public}d failed: %{public}s', id, e.message);
    });
  } catch (e) {
    hilog.warn(0, TAG, 'notify publish throw: %{public}s', (e as Error).message);
  }
}

/** 撤销通知（终态覆盖/空闲收尾用；无效 id 静默） */
export function cancel(id: number): void {
  try {
    notificationManager.cancel(id).catch((e: Error) => {
      hilog.warn(0, TAG, 'cancel %{public}d failed: %{public}s', id, e.message);
    });
  } catch (e) {
    hilog.warn(0, TAG, 'notify cancel throw: %{public}s', (e as Error).message);
  }
}
