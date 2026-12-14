/* MOBUI-20261210 F2：系统分享接收桥（HarmonyOS 壳侧）。
 *
 * 职责（方案 §7 F2 / §8 分享接收行）：
 * - extractShareUrls：解析分享 want（onCreate/onNewWant）中 http(s)/magnet 链接
 *   ① want.uri：viewData 路径（浏览器/文件管理器"打开"直达 URI）；
 *   ② want.parameters['ability.picker.params.text']：分享面板文本路径
 *      （systemShare 文本分享），多行逐行过滤 http(s)/magnet。
 *   命中去重后换行拼接（WebUI nxdOpenNewTask(url) 契约：url 可含多行，每行一个）。
 * - KEY_PENDING_SHARE / KEY_SHARE_PULSE：pending 分享经 AppStorage 中转——
 *   EntryAbility 写入 → GatewayWebView @StorageProp @Watch 感知，页面加载完成后
 *   controller.runJavaScript 调 window.nxdOpenNewTask（函数未就绪时短轮询
 *   10 次 × 200ms 再调，契约与 Android 壳一致）。
 * - JS_PLATFORM_INJECT：window.nxdPlatform="harmony-gw" 注入语句（页面 onPageEnd
 *   runJavaScript 注入，WebUI 据此显示"回传到手机"等平台分支 UI）。
 * - 纯函数模块：不改网关连接/鉴权/回传核心逻辑，零三方依赖。
 */

import { Want } from '@kit.AbilityKit';

/** AppStorage 键：待转发 WebUI 的分享 URL（多行换行分隔；消费后置空） */
export const KEY_PENDING_SHARE: string = 'xd_pending_share';
/** AppStorage 键：分享到达脉冲（onNewWant 时取当前时间戳，页面 watch 后重新 drain） */
export const KEY_SHARE_PULSE: string = 'xd_share_pulse';
/** F8-CARD-20261212：桌面卡片点按来源标记（want.parameters.from，如 'speed_card'；消费后置空）。
 *  为什么要有：SpeedCard.ets 的 postCardAction 带了 params.from，若壳侧不消费即为死参数
 *  （v1.4.17 第三方审核 FAIL 项）；此处承接后由 GatewayWebView 把界面定位回任务页。 */
export const KEY_OPEN_TASK: string = 'xd_open_task';
/** F8-CARD-20261212：卡片点按脉冲（onNewWant/onCreate 取时间戳，页面 @Watch 后重新 drain） */
export const KEY_OPEN_TASK_PULSE: string = 'xd_open_task_pulse';

/** 平台注入语句（javaScriptProxy 之外的平台标识，WebUI 分支判断用） */
export const JS_PLATFORM_INJECT: string = "window.nxdPlatform='harmony-gw';";

/** 可接收的下载链接 scheme 前缀（http/https/magnet，方案 §7 F2 过滤口径） */
const LINK_RE: RegExp = /^(https?:\/\/|magnet:)/i;

/** 从多行文本中挑出链接（MOBUI-REVIEW：按空白切词后定位词内 scheme 首现位置——
 *  原实现仅认「整行以链接开头」，聊天消息「看这个 https://… 下载」会整条漏接） */
function pickLines(raw: string): string[] {
  const out: string[] = [];
  const lines: string[] = raw.split(/\r?\n/);
  for (const line of lines) {
    const words: string[] = line.split(/\s+/);
    for (const w of words) {
      const s: string = w.trim();
      if (s.length === 0) {
        continue;
      }
      const low: string = s.toLowerCase();
      let at: number = low.indexOf('http');
      const mq: number = low.indexOf('magnet:');
      if (mq >= 0 && (at < 0 || mq < at)) {
        at = mq;
      }
      if (at < 0) {
        continue;
      }
      const link: string = trimTail(s.substring(at));
      if (LINK_RE.test(link)) {
        out.push(link);
      }
    }
  }
  return out;
}

/** 链接尾部粘连的句读/引号（中英文）——剔除，避免把「xxx.zip。」整体当作 URL */
const TAIL_PUNCT: string = '.,;:!?，。；：！？、»"\'“”‘’「」『』《》';
/** 成对闭括号：仅当闭括号多于对应开括号时剔除（保留维基式含括号 URL，如 /wiki/Foo_(bar)） */
function trimTail(url: string): string {
  let s: string = url;
  while (s.length > 0) {
    const c: string = s.charAt(s.length - 1);
    if (TAIL_PUNCT.indexOf(c) >= 0) {
      s = s.substring(0, s.length - 1);
      continue;
    }
    if (c === ')' || c === ']' || c === '}') {
      const open: string = c === ')' ? '(' : (c === ']' ? '[' : '{');
      if (s.split(c).length > s.split(open).length) {
        s = s.substring(0, s.length - 1);
        continue;
      }
    }
    break;
  }
  return s;
}

/** 解析分享 want → 换行分隔的多行链接串（无命中返回空串）。
 *  解析全程 try 包裹：畸形 want（无 uri/parameters）静默返回空，不打断壳启动。 */
export function extractShareUrls(want: Want): string {
  const hits: string[] = [];
  // ① viewData 直达 URI（http(s)/magnet scheme，module.json5 skills 已声明）
  try {
    const uri: string = want.uri ?? '';
    if (uri.length > 0 && LINK_RE.test(uri)) {
      hits.push(uri);
    }
  } catch (e) {
    // want.uri 缺失 → 走文本路径
  }
  // ② 分享面板文本参数（多行文本逐行过滤；参数键为系统分享面板标准键）
  try {
    const p = want.parameters ?? {};
    const text = p['ability.picker.params.text'];
    if (text !== undefined) {
      for (const u of pickLines(String(text))) {
        hits.push(u);
      }
    }
  } catch (e) {
    // parameters 缺失 → 放弃
  }
  // 去重（uri 与文本重复出现时保留一次），保持首见顺序
  const seen: Set<string> = new Set<string>();
  const uniq: string[] = [];
  for (const u of hits) {
    if (!seen.has(u)) {
      seen.add(u);
      uniq.push(u);
    }
  }
  return uniq.join('\n');
}

/** 检测 WebUI 是否已注册 nxdOpenNewTask（页面 JS 返回 'fn' | 'no'） */
export function jsCheckNxdOpen(): string {
  return "(typeof window.nxdOpenNewTask === 'function') ? 'fn' : 'no'";
}

/** 调用 WebUI 全局 nxdOpenNewTask(urls)（urls 多行换行分隔，JSON.stringify 防注入） */
export function jsCallNxdOpen(urls: string): string {
  return `window.nxdOpenNewTask(${JSON.stringify(urls)})`;
}

/** F8-CARD-20261212：解析卡片路由 want 的来源标记（params.from）。
 *  speed_card 卡片 postCardAction router → EntryAbility(want.parameters.from='speed_card')；
 *  返回去空白后的标记串，非卡片路由（普通启动/分享/开机）返回空串 → 壳侧不做任何跳转。
 *  解析全程 try 包裹：畸形 want（parameters 缺失/非字符串）静默返回空，不打断壳启动。 */
export function extractOpenTaskFrom(want: Want): string {
  try {
    const p = want.parameters ?? {};
    const v = p['from'];
    if (v === undefined || v === null) {
      return '';
    }
    return String(v).trim();
  } catch (e) {
    return '';
  }
}

/** F8-CARD-20261212：让 WebUI 回到任务页（关掉 sheet/详情页/设置二级页/批量态）。
 *  复用 Index.ets 返回栈同一个 WebUI 入口 window.nxdAndroidBack（三端契约，签名不得偏离）：
 *  返回 'true' = 关掉了一层、'false' = 已在任务页。
 *  **与系统返回键的区别**：系统返回在 'false' 时退出 Ability（Index.onBackPress→exitAbility），
 *  卡片点按只要求"定位到任务页"，因此壳侧对返回值**只记日志、不退出**。 */
export function jsReturnToTasks(): string {
  return "(function(){try{return (window.nxdAndroidBack&&window.nxdAndroidBack())?'true':'false'}catch(e){return 'false'}})()";
}
