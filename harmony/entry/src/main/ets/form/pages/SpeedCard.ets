/* MOBUI-F8-20261212：桌面服务卡片（2x2）UI —— 整体速度 + 当前任务进度，点按打开应用。
 *
 * 数据来源：form/SpeedCardAbility.ets 的 formBindingData（键名 = 下列 @LocalStorageProp 键名）：
 *   speed:string("3.2 MB/s"|""), task:string("ubuntu.iso 62%"|""), progress:number(0-100),
 *   status:string("ok"|"idle"|"done"|"off"), active:number
 *
 * R-20261212-005（完成态）：status 增加 "done" —— 状态角标显示「已完成」（词条键 statusDone，
 * 四语言齐备），进度条固定 100% 且走成功色 token（card_ok），任务行由提供方给 "名称 100%"，
 * 速度为空串时本页兜底渲染「—」（见下方速度 Text 的 `'—'` 分支）。
 *
 * 交互（ArkTS 卡片只能通过 postCardAction 与提供方/应用通信）：
 *   ① 整卡点按 → action:"router" → bundleName cn.xdownload.mobile / EntryAbility（直达任务页）；
 *      携带 params.from="speed_card" 作为来源标记，由 EntryAbility.handleOpenTaskWant 消费
 *      （onCreate/onNewWant → AppStorage xd_open_task(+脉冲) → Index.GatewayWebView 调 WebUI
 *      返回栈回任务页），见 common/sharebridge.ets 与 pages/Index.ets；
 *   ② 右上状态角标点按 → action:"message" params{method:"refresh"} → SpeedCardAbility.onFormEvent
 *      立即刷新（系统周期刷新最短 30min，这是手动兜底）。
 *
 * 深浅色自适应：全部颜色走资源限定词（resources/base + resources/dark 的 element/color.json），
 * form_config.json 的 colorMode:"auto" 让卡片随系统深浅色切换。
 * 仅使用 ArkTS 卡片支持的组件（Text/Row/Column/Progress/Stack）与通用属性。
 */

let storage: LocalStorage = new LocalStorage();

/** 卡片路由参数（点按卡片 → EntryAbility，携带来源标记；由 EntryAbility.handleOpenTaskWant 消费） */
interface CardRouterParams {
  from: string;
}

/** card 角标刷新参数（message 事件在 onFormEvent 中按 method 分发） */
interface CardMessageParams {
  method: string;
}

interface CardRouterAction {
  action: string;
  bundleName: string;
  abilityName: string;
  params: CardRouterParams;
}

interface CardMessageAction {
  action: string;
  params: CardMessageParams;
}

/**
 * R-20261212-005：状态 → 词条**键名**。
 * done 态新增键 `statusDone`（zh-CN/zh-TW/en/ko 四语齐备）；其余三态沿用既有 `form_status_*` 结构。
 * 该键名同时用于状态角标的组件 id（`card-status-<key>`），给真机 UITest 一个稳定定位点；
 * 也把键名以字符串形式留在本页（`$r` 的资源 id 是编译期求值，abc 里看不到键名本身）。
 */
function statusKeyOf(status: string): string {
  if (status === 'ok') {
    return 'form_status_ok';
  }
  if (status === 'idle') {
    return 'form_status_idle';
  }
  if (status === 'done') {
    return 'statusDone';
  }
  return 'form_status_off';
}

/** 状态词条文本：下载中 / 空闲 / 已完成（新增） / 引擎未连接 */
function statusTextOf(status: string): Resource {
  if (status === 'ok') {
    return $r('app.string.form_status_ok');
  }
  if (status === 'idle') {
    return $r('app.string.form_status_idle');
  }
  if (status === 'done') {
    return $r('app.string.statusDone');
  }
  return $r('app.string.form_status_off');
}

/** 状态色：ok/done 都走成功色（沿用现有 token card_ok），idle 弱化，off 用错误色 */
function statusColorOf(status: string): Resource {
  if (status === 'ok' || status === 'done') {
    return $r('app.color.card_ok');
  }
  if (status === 'idle') {
    return $r('app.color.card_fg_dim');
  }
  return $r('app.color.card_off');
}

@Entry(storage)
@Component
struct SpeedCard {
  @LocalStorageProp('speed') speed: string = '0 B/s';
  @LocalStorageProp('task') task: string = '';
  @LocalStorageProp('progress') progress: number = 0;
  @LocalStorageProp('status') status: string = 'idle';
  @LocalStorageProp('active') active: number = 0;

  /** 打开应用（直达任务页） */
  private openApp(): void {
    const act: CardRouterAction = {
      action: 'router',
      bundleName: 'cn.xdownload.mobile',
      abilityName: 'EntryAbility',
      params: { from: 'speed_card' }
    };
    postCardAction(this, act);
  }

  /** 请求提供方立即刷新一次（onFormEvent → formProvider.updateForm） */
  private requestRefresh(): void {
    const act: CardMessageAction = {
      action: 'message',
      params: { method: 'refresh' }
    };
    postCardAction(this, act);
  }

  build() {
    Stack({ alignContent: Alignment.TopStart }) {
      Column() {
        // 标题行：应用名 + 状态角标（角标可点，触发手动刷新）
        Row() {
          Text($r('app.string.form_title'))
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.card_fg_dim'))
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          Text(statusTextOf(this.status))
            .fontSize(10)
            .fontColor(statusColorOf(this.status))
            .maxLines(1)
            .id('card-status-' + statusKeyOf(this.status))
            .padding({ left: 8, right: 2, top: 4, bottom: 4 })
            .onClick(() => {
              this.requestRefresh();
            })
        }
        .width('100%')

        // 整体速度（活动任务 downloadSpeed 之和，单位随词条，由提供方本地化）
        Text(this.speed.length > 0 ? this.speed : '—')
          .fontSize(24)
          .fontWeight(FontWeight.Bold)
          .fontColor($r('app.color.card_fg'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .margin({ top: 2 })

        // 当前任务（名称 + 进度；无任务/离线显示占位文案）
        Text(this.task.length > 0 ? this.task
          : (this.status === 'off' ? $r('app.string.form_off_hint') : $r('app.string.form_idle_hint')))
          .fontSize(11)
          .fontColor($r('app.color.card_fg_dim'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .margin({ top: 2 })

        // 进度条（status=off/idle 时归零，提供方已置 0；R-005：done 固定 100% 且走成功色）
        Progress({ value: this.status === 'done' ? 100 : this.progress, total: 100 })
          .width('100%')
          .height(4)
          .color(this.status === 'done' ? $r('app.color.card_ok') : $r('app.color.card_bar'))
          .backgroundColor($r('app.color.card_bar_bg'))
          .borderRadius(2)
          .margin({ top: 8 })
      }
      .width('100%')
      .height('100%')
      .padding({ left: 12, right: 12, top: 10, bottom: 10 })
      .borderRadius(16)
      .backgroundColor($r('app.color.card_bg'))
      .alignItems(HorizontalAlign.Start)
      .justifyContent(FlexAlign.Center)
      .onClick(() => {
        this.openApp();
      })
    }
    .width('100%')
    .height('100%')
  }
}
