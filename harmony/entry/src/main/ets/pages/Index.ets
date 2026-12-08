// XDownload 鸿蒙壳 · 网关代下模式
// ① 未配置网关 → 网关配置页（地址 + 可选 rpc-token，@ohos.data.preferences 持久化，含连接测试）
// ② 已配置 → 全屏 ArkWeb 加载网关 WebUI（非网关域名外跳系统浏览器；加载失败显示错误页可回配置态）
import { webview } from '@kit.ArkWeb';
import { preferences } from '@kit.ArkData';
import { http } from '@kit.NetworkKit';
import { common, Want } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { mediaquery, display } from '@kit.ArkUI';
// API 19 兼容：该 SDK @kit.CoreFileKit 导出名为 fileIo（fs 别名自更高 SDK 版本引入）
import { fileIo as fs } from '@kit.CoreFileKit';
import { notificationManager } from '@kit.NotificationKit';
// API 19 兼容：NotificationRequest.content.contentType 期待 @ohos.notification 的 ContentType
// （与 notificationManager.ContentType 成员集不同，双模块 nominal 不兼容）
import notification from '@ohos.notification';
import { getSecure, setSecure, auditPrefsKeys } from '../common/securestore';
// I18N-20261203：UI 文案四语言化（zh/en/de/fr，跟随系统语言）
import { t, tf } from '../common/i18n';
const PREFS_NAME: string = 'xdownload_gateway';
const KEY_URL: string = 'gateway_url';
const KEY_TOKEN: string = 'rpc_token';
const TAG: string = 'xdownload-hap';

const THEME_BG: string = '#0f1115';
const THEME_CARD: string = '#171a21';
const THEME_TEXT: string = '#e8eaf0';
const THEME_SUB: string = '#9aa3b2';
const THEME_DIM: string = '#6b7484';
const THEME_ACCENT: string = '#F0961E';
const THEME_BORDER: string = '#2a2f3a';
const THEME_ERR: string = '#e05a5a';
const THEME_OK: string = '#58c07a';

/** FILEDL-20261203：window.nxd 桥接口（API 19 javaScriptProxy 对象注册用） */
interface NxdBridge {
  downloadTask: (taskId: string, fileName: string) => string;
}

// ─── 全屏网关 Web 容器 ────────────────────────────────────────────
@Component
struct GatewayWebView {
  @Prop webUrl: string = '';
  @Prop gatewayHost: string = '';
  // FILEDL-20261203：回传链 B/C 段——nxd.downloadTask 下载 URL 基址与鉴权 token
  @Prop gwBase: string = '';
  @Prop rpcToken: string = '';
  @Link webError: boolean;
  @Link webErrMsg: string;
  onReconfigure: () => void = () => { };
  private controller: webview.WebviewController = new webview.WebviewController();

  /**
   * FILEDL-20261203（C 段）：回传到手机——WebUI「回传到手机」按钮经
   * javaScriptProxy nxd.downloadTask(taskId, fileName) 进入。
   * ① gateway_url/rpc_token 拼下载 URL：<gwBase>file?taskId=<gid>&token=<tok>
   *    （gwBase 形如 https://api.xdownload.cn/gw/，nginx 反代到引擎 /file）
   * ② @ohos.net.http requestInStream 流式下载：dataReceive 分块 fs.write 落盘
   * ③ 保存到 filesDir/downloads/<fileName>
   * ④ 完成发系统通知；进度经 controller.runJavaScript 回推 window.nxdOnProgress
   */
  private async startDownload(taskId: string, fileName: string): Promise<void> {
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    let base: string = this.gwBase;
    let token: string = this.rpcToken;
    if (base.length === 0 || token.length === 0) {
      // 兜底：preferences/Asset 再读一次（组件重建/prop 未随配置刷新场景）
      try {
        if (base.length === 0) {
          const p = preferences.getPreferencesSync(ctx, { name: PREFS_NAME });
          base = p.getSync(KEY_URL, '') as string;
        }
        if (token.length === 0) {
          // 凭据加密迁移：rpc_token 改由 Asset 加密存储读取（securestore）
          token = getSecure(ctx, KEY_TOKEN);
        }
      } catch (e) {
        hilog.warn(0, TAG, 'dl prefs fallback failed: %{public}s', (e as Error).message);
      }
    }
    base = this.normalizeGwBase(base);
    if (base.length === 0) {
      hilog.error(0, TAG, 'dl refused: no gateway base');
      this.pushProgress(taskId, -1);
      return;
    }
    // 文件名防目录穿越：仅保留基本名
    const safeName: string = fileName.replace(/[\/\\]/g, '_');
    const url: string = `${base}file?taskId=${encodeURIComponent(taskId)}&token=${encodeURIComponent(token)}`;
    const dir: string = `${ctx.filesDir}/downloads`;
    try {
      fs.mkdirSync(dir);
    } catch (e) {
      // 目录已存在/已创建 → 忽略
    }
    const filePath: string = `${dir}/${safeName}`;
    hilog.info(0, TAG, 'dl start %{public}s → %{public}s', taskId, filePath);
    let file: fs.File | null = null;
    let received: number = 0;
    let total: number = 0;
    let lastPush: number = -10;
    const req = http.createHttp();
    const closeFile = (): void => {
      if (file !== null) {
        try {
          fs.closeSync(file);
        } catch (e) {
        }
        file = null;
      }
    };
    try {
      file = fs.openSync(filePath, fs.OpenMode.READ_WRITE | fs.OpenMode.CREATE | fs.OpenMode.TRUNC);
      req.on('headersReceive', (headers: Object) => {
        try {
          const h = headers as Record<string, string>;
          const low: Record<string, string> = {};
          const keys = Object.keys(h);
          for (const k of keys) {
            low[k.toLowerCase()] = h[k];
          }
          total = Number(low['content-length'] || '') || 0;
        } catch (e) {
        }
      });
      req.on('dataReceive', (chunk: ArrayBuffer) => {
        if (chunk && chunk.byteLength > 0 && file !== null) {
          fs.writeSync(file.fd, chunk, { offset: received });
          received += chunk.byteLength;
          const pct: number = total > 0 ? Math.floor(received * 100 / total) : -1;
          if (pct >= 0 && (pct - lastPush >= 5 || pct >= 100)) {
            lastPush = pct;
            this.pushProgress(taskId, pct);
          }
        }
      });
      req.on('dataEnd', () => {
        closeFile();
        this.pushProgress(taskId, 100);
        this.notifyDone(safeName, filePath);
        hilog.info(0, TAG, 'dl done %{public}s bytes=%{public}d', taskId, received);
        req.destroy();
      });
      await req.requestInStream(url, {
        method: http.RequestMethod.GET,
        usingCache: false,
        connectTimeout: 10000,
        readTimeout: 60000,
        header: { 'Accept': '*/*' }
      });
    } catch (err) {
      const em = (err as Error).message;
      hilog.error(0, TAG, 'dl fail %{public}s: %{public}s', taskId, em);
      closeFile();
      try {
        fs.unlinkSync(filePath);
      } catch (e) {
      }
      this.pushProgress(taskId, -1);
      req.destroy();
    }
  }

  /** 进度回推 WebUI：window.nxdOnProgress(gid, pct)；pct=-1 未知/失败 */
  private pushProgress(taskId: string, pct: number): void {
    try {
      const js: string =
        `window.nxdOnProgress && window.nxdOnProgress(${JSON.stringify(taskId)}, ${pct})`;
      this.controller.runJavaScript(js);
    } catch (e) {
      // 页面未就绪/控制器未附着 → 静默
    }
  }

  /** 完成系统通知（@ohos.notification）；权限未授予时静默降级。
   *  API 19 兼容：contentType（非 notificationContentType）；extraInfo 不在
   *  NotificationBasicContent —— 路径降级写入 additionalText，语义保持。 */
  private notifyDone(name: string, path: string): void {
    try {
      const request: notificationManager.NotificationRequest = {
        id: 2001,
        content: {
          contentType: notification.ContentType.NOTIFICATION_CONTENT_BASIC_TEXT,
          normal: {
            title: t('notice.dlDoneTitle'),
            text: tf('notice.dlDoneText', [name]),
            additionalText: path
          }
        }
      };
      notificationManager.publish(request).catch(() => {
      });
    } catch (e) {
      hilog.warn(0, TAG, 'notify failed: %{public}s', (e as Error).message);
    }
  }

  /** window.nxd 桥对象（javaScriptProxy 对象注册，API 19 兼容写法） */
  private nxdProxy(): NxdBridge {
    const bridge: NxdBridge = {
      downloadTask: (taskId: string, fileName: string): string => {
        this.startDownload(taskId, fileName);
        return 'accepted';
      }
    };
    return bridge;
  }

  /** 归一化网关基址：剥尾部 ui/，补尾斜杠（https://x.cn/gw/ui/ → https://x.cn/gw/） */
  private normalizeGwBase(raw: string): string {    let u: string = raw.trim();
    if (u.length === 0) {
      return '';
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    u = u.replace(/ui\/?$/i, '');
    if (!u.endsWith('/')) {
      u += '/';
    }
    return u;
  }

  private hostOf(raw: string): string {
    // 手动解析 authority（该 SDK 的 url.URL 无 scheme 属性，正则解析更稳）
    const s: string = raw.trim();
    if (s.length === 0) {
      return '';
    }
    const m = s.match(/^[a-zA-Z][a-zA-Z0-9+.\-]*:\/\/([^\/?#]+)/);
    if (!m) {
      return '';
    }
    let authority: string = m[1];
    const at: number = authority.indexOf('@');
    if (at >= 0) {
      authority = authority.slice(at + 1); // 去掉 userinfo
    }
    let host: string = authority;
    let port: string = '';
    if (authority.startsWith('[')) {
      const close: number = authority.indexOf(']');
      if (close < 0) {
        return '';
      }
      host = authority.slice(0, close + 1);
      const rest: string = authority.slice(close + 1);
      if (rest.startsWith(':')) {
        port = rest.slice(1);
      }
    } else {
      const colon: number = authority.indexOf(':');
      if (colon >= 0) {
        host = authority.slice(0, colon);
        port = authority.slice(colon + 1);
      }
    }
    if (port.length === 0) {
      const low: string = s.toLowerCase();
      port = (low.startsWith('http://') || low.startsWith('ws://')) ? '80' : '443';
    }
    return `${host.toLowerCase()}:${port}`;
  }

  private isGatewayLink(link: string): boolean {
    const low: string = link.toLowerCase();
    if (low.startsWith('about:') || low.startsWith('data:') || low.startsWith('blob:')
      || low.startsWith('javascript:')) {
      return true;
    }
    const isHttp: boolean = low.startsWith('http://') || low.startsWith('https://');
    const isWs: boolean = low.startsWith('ws://') || low.startsWith('wss://');
    if (!isHttp && !isWs) {
      return false;
    }
    const linkHost: string = this.hostOf(link);
    return linkHost.length > 0 && linkHost === this.gatewayHost;
  }

  private openExternal(link: string): void {
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    const want: Want = {
      action: 'ohos.want.action.viewData',
      entities: ['entity.system.browsable'],
      uri: link
    };
    try {
      ctx.startAbility(want).catch(() => { });
    } catch (e) {
      // 外跳失败静默，避免打断 WebUI
    }
  }

  private retry(): void {
    this.webError = false;
    this.webErrMsg = '';
    try {
      this.controller.refresh();
    } catch (e) {
      // controller 未附着时忽略，Web 会按 src 重新加载
    }
  }

  build() {
    Stack() {
      Web({ src: this.webUrl, controller: this.controller })
        .width('100%')
        .height('100%')
        .javaScriptAccess(true)
        .domStorageAccess(true)
        .backgroundColor(THEME_BG)
        // FILEDL-20261203（B 段）：注入 window.nxd——WebUI「回传到手机」按钮
        // 调 nxd.downloadTask(taskId, fileName)，由壳侧流式下载到 filesDir/downloads
        // API 19 兼容：javaScriptProxy 用对象注册 + methodList（object:'nxd' 字符串新签名本 SDK 无）
        .javaScriptProxy({
          object: this.nxdProxy(),
          name: 'nxd',
          methodList: ['downloadTask'],
          controller: this.controller,
        })
        .onControllerAttached(() => {
          // controller 附着：此后拦截/错误回调均生效
        })
        .onLoadIntercept((event) => {
          const link: string = event.data.getRequestUrl();
          if (this.isGatewayLink(link)) {
            return false; // 网关域内（页面 / 接口 / WS）放行
          }
          this.openExternal(link); // 非网关链接 → 系统浏览器
          return true;
        })
        .onErrorReceive((event) => {
          if (event && event.request.isMainFrame()) {
            this.webErrMsg = t('web.errLoad');
            this.webError = true;
          }
        })

      if (this.webError) {
        // 错误页内容限宽居中：竖屏全宽、横屏 ≤480vp 居中（constraintSize 自动断点，无需条件渲染）
        Column({ space: 14 }) {
          Text('!')
            .fontSize(30)
            .fontColor(THEME_ACCENT)
            .width(64)
            .height(64)
            .textAlign(TextAlign.Center)
            .backgroundColor(THEME_CARD)
            .borderRadius(18)
          Text(t('web.cannotConnect'))
            .fontSize(20)
            .fontWeight(FontWeight.Bold)
            .fontColor(THEME_TEXT)
          Text(this.webErrMsg)
            .fontSize(13)
            .fontColor(THEME_ERR)
          Text(this.webUrl)
            .fontSize(12)
            .fontColor(THEME_DIM)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .padding({ left: 24, right: 24 })
          Row({ space: 12 }) {
            Button(t('web.retryBtn'))
              .fontSize(15)
              .fontColor(THEME_TEXT)
              .backgroundColor(THEME_CARD)
              .borderRadius(10)
              .height(42)
              .onClick(() => this.retry())
            Button(t('web.reconfigBtn'))
              .fontSize(15)
              .fontColor('#ffffff')
              .backgroundColor(THEME_ACCENT)
              .borderRadius(10)
              .height(42)
              .onClick(() => this.onReconfigure())
          }
        }
          .constraintSize({ maxWidth: 480 })
          .width('100%')
          .height('100%')
          .justifyContent(FlexAlign.Center)
          .backgroundColor(THEME_BG)
      }
    }
      .width('100%')
      .height('100%')
      .backgroundColor(THEME_BG)
  }
}

// ─── 入口页：配置态 / Web 态双态切换 ───────────────────────────────
@Entry
@Component
struct Index {
  @State mode: string = 'config';   // 'config' | 'web'
  @State cfgUrl: string = '';
  @State cfgToken: string = '';
  @State testMsg: string = '';
  @State testOk: boolean = false;
  @State testing: boolean = false;
  @State webUrl: string = '';
  @State gatewayHost: string = '';
  @State webError: boolean = false;
  @State webErrMsg: string = '';
  // 横竖屏断点：min-width 600vp → isWide；配置卡片/错误页用 constraintSize 限宽自动居中
  @State isWide: boolean = false;
  private mqListener: mediaquery.MediaQueryListener | null = null;
  private prefs?: preferences.Preferences;

  aboutToAppear(): void {
    this.initBreakpoint();
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    try {
      this.prefs = preferences.getPreferencesSync(ctx, { name: PREFS_NAME });
      const saved: string = this.prefs.getSync(KEY_URL, '') as string;
      if (saved && saved.length > 0) {
        // 凭据加密迁移：rpc_token 改由 Asset 加密存储读取（securestore，
        // Asset 失败自动回退 secure_fallback），preferences 中已无明文字段
        const token: string = getSecure(ctx, KEY_TOKEN);
        this.cfgUrl = saved;
        this.cfgToken = token;
        this.applyGateway(saved, token);
        return;
      }
    } catch (e) {
      // preferences 读取失败 → 落到配置态
    }
    // want 参数预填（配合 aa start --ps gateway_url ...，无需软键盘）
    const launchUrl: string = AppStorage.get<string>('xd_launch_url') ?? '';
    if (launchUrl.length > 0) {
      this.cfgUrl = launchUrl;
      this.cfgToken = AppStorage.get<string>('xd_launch_token') ?? '';
    }
    this.mode = 'config';
  }

  /** 断点监听：min-width 600vp → isWide；旋转/窗口 resize 由系统重算回调 */
  private initBreakpoint(): void {
    try {
      this.mqListener = mediaquery.matchMediaSync('(min-width: 600vp)');
      this.mqListener.on('change', (res: mediaquery.MediaQueryResult) => {
        this.isWide = res.matches;
        this.logBreakpoint('change');
      });
      this.isWide = this.mqListener.matches;
      this.logBreakpoint('init');
    } catch (e) {
      hilog.warn(0, TAG, 'mediaquery init failed: %{public}s', (e as Error).message);
    }
  }

  /** hilog 断点证据：isWide + 显示器宽高 + 密度 */
  private logBreakpoint(when: string): void {
    try {
      const d = display.getDefaultDisplaySync();
      hilog.info(0, TAG, 'bp[%{public}s] wide=%{public}s display=%{public}dx%{public}d density=%{public}f',
        when, String(this.isWide), d.width, d.height, d.densityPixels);
    } catch (e) {
      hilog.warn(0, TAG, 'bp log failed: %{public}s', (e as Error).message);
    }
  }

  aboutToDisappear(): void {
    if (this.mqListener !== null) {
      this.mqListener.off('change');
      this.mqListener = null;
    }
  }

  private hostOf(raw: string): string {
    const s: string = raw.trim();
    if (s.length === 0) {
      return '';
    }
    const m = s.match(/^[a-zA-Z][a-zA-Z0-9+.\-]*:\/\/([^\/?#]+)/);
    if (!m) {
      return '';
    }
    let authority: string = m[1];
    const at: number = authority.indexOf('@');
    if (at >= 0) {
      authority = authority.slice(at + 1);
    }
    let host: string = authority;
    let port: string = '';
    if (authority.startsWith('[')) {
      const close: number = authority.indexOf(']');
      if (close < 0) {
        return '';
      }
      host = authority.slice(0, close + 1);
      const rest: string = authority.slice(close + 1);
      if (rest.startsWith(':')) {
        port = rest.slice(1);
      }
    } else {
      const colon: number = authority.indexOf(':');
      if (colon >= 0) {
        host = authority.slice(0, colon);
        port = authority.slice(colon + 1);
      }
    }
    if (port.length === 0) {
      const low: string = s.toLowerCase();
      port = (low.startsWith('http://') || low.startsWith('ws://')) ? '80' : '443';
    }
    return `${host.toLowerCase()}:${port}`;
  }

  private buildLoadUrl(raw: string, token: string): string {
    let u: string = raw.trim();
    if (u.length === 0) {
      return 'about:blank';
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    const t: string = token.trim();
    if (t.length > 0 && !/[?&]token=/.test(u)) {
      u += (u.indexOf('?') >= 0 ? '&' : '?') + 'token=' + encodeURIComponent(t);
    }
    return u;
  }

  private applyGateway(u: string, token: string): void {
    this.gatewayHost = this.hostOf(u);
    this.webUrl = this.buildLoadUrl(u, token);
    this.webError = false;
    this.webErrMsg = '';
    this.mode = 'web';
  }

  /** FILEDL-20261203：网关基址推导（file 下载 URL 用）：<gw>/ui/ → <gw>/ */
  private deriveGwBase(raw: string): string {
    let u: string = raw.trim();
    if (u.length === 0) {
      return '';
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    u = u.replace(/ui\/?$/i, '');
    if (!u.endsWith('/')) {
      u += '/';
    }
    return u;
  }

  private goConfig(): void {
    this.mode = 'config';
  }

  private runTest(): void {
    if (this.testing) {
      return;
    }
    let u: string = this.cfgUrl.trim();
    if (u.length === 0) {
      this.testMsg = t('cfg.needUrl');
      this.testOk = false;
      return;
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    this.testing = true;
    this.testOk = false;
    this.testMsg = tf('cfg.testing', [u]);
    const start: number = Date.now();
    const req = http.createHttp();
    req.request(u, {
      method: http.RequestMethod.GET,
      connectTimeout: 8000,
      readTimeout: 8000,
      usingCache: false,
      header: { 'Accept': '*/*' }
    }).then((resp: http.HttpResponse) => {
      const ms: number = Date.now() - start;
      this.testMsg = tf('cfg.reachable', [String(resp.responseCode), String(ms)]);
      this.testOk = resp.responseCode < 500;
      this.testing = false;
      req.destroy();
    }).catch((err: object) => {
      const ms: number = Date.now() - start;
      const em = err as Error;
      this.testMsg = tf('cfg.connFail', [em.message, String(ms)]);
      this.testOk = false;
      this.testing = false;
      req.destroy();
    });
  }

  private saveAndEnter(): void {
    let u: string = this.cfgUrl.trim();
    if (u.length === 0) {
      this.testMsg = t('cfg.emptyUrl');
      this.testOk = false;
      return;
    }
    if (!/^https?:\/\//i.test(u)) {
      u = 'https://' + u;
    }
    const token: string = this.cfgToken.trim();
    const p = this.prefs;
    if (p) {
      try {
        p.putSync(KEY_URL, u);
        // 凭据加密迁移：rpc_token 改走 Asset Store Kit 加密存储（securestore），
        // 不再写入 preferences 明文；老版本残留明文字段一并清除
        const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
        setSecure(ctx, KEY_TOKEN, token);
        p.deleteSync(KEY_TOKEN);
        p.flush().catch(() => { });
      } catch (e) {
        // 持久化失败仍允许本次进入
      }
    }
    this.applyGateway(u, token);
  }

  build() {
    Stack() {
      if (this.mode === 'web') {
        GatewayWebView({
          webUrl: this.webUrl,
          gatewayHost: this.gatewayHost,
          gwBase: this.deriveGwBase(this.cfgUrl),
          rpcToken: this.cfgToken,
          webError: this.webError,
          webErrMsg: this.webErrMsg,
          onReconfigure: (): void => this.goConfig()
        })
      } else {
        // BP-20261203：配置页包 Scroll——横屏/矮窗口下卡片按钮（保存并进入）不再被裁剪
        Scroll() {
          Column({ space: 0 }) {
            Blank().height(56)

          // 品牌
          Text('X')
            .fontSize(30)
            .fontWeight(FontWeight.Bold)
            .fontColor('#ffffff')
            .width(72)
            .height(72)
            .textAlign(TextAlign.Center)
            .backgroundColor(THEME_ACCENT)
            .borderRadius(18)
          Text('XDownload')
            .fontSize(24)
            .fontWeight(FontWeight.Bold)
            .fontColor(THEME_TEXT)
            .margin({ top: 16 })
          Text(t('app.subtitle'))
            .fontSize(13)
            .fontColor(THEME_SUB)
            .margin({ top: 6, bottom: 24 })

          // 配置卡片
          Column({ space: 12 }) {
            Text(t('cfg.urlLabel'))
              .fontSize(13)
              .fontColor(THEME_SUB)
              .width('100%')
            TextInput({ text: this.cfgUrl, placeholder: 'https://api.xdownload.cn/ui/' })
              .fontSize(15)
              .fontColor(THEME_TEXT)
              .placeholderColor(THEME_DIM)
              .placeholderFont({ size: 14 })
              .backgroundColor(THEME_CARD)
              .borderRadius(10)
              .height(46)
              .width('100%')
              .onChange((v: string) => {
                this.cfgUrl = v;
              })

            Text(t('cfg.tokenLabel'))
              .fontSize(13)
              .fontColor(THEME_SUB)
              .width('100%')
            TextInput({ text: this.cfgToken, placeholder: t('cfg.tokenPh') })
              .fontSize(15)
              .fontColor(THEME_TEXT)
              .placeholderColor(THEME_DIM)
              .placeholderFont({ size: 14 })
              .backgroundColor(THEME_CARD)
              .borderRadius(10)
              .height(46)
              .width('100%')
              .onChange((v: string) => {
                this.cfgToken = v;
              })

            Row({ space: 12 }) {
              Button(this.testing ? t('cfg.testingBtn') : t('cfg.testBtn'))
                .fontSize(15)
                .fontColor(THEME_TEXT)
                .backgroundColor(THEME_CARD)
                .borderRadius(10)
                .height(44)
                .layoutWeight(1)
                .enabled(!this.testing)
                .onClick(() => this.runTest())
              Button(t('cfg.saveBtn'))
                .fontSize(15)
                .fontColor('#ffffff')
                .backgroundColor(THEME_ACCENT)
                .borderRadius(10)
                .height(44)
                .layoutWeight(1)
                .onClick(() => this.saveAndEnter())
            }
              .width('100%')
              .margin({ top: 4 })

            if (this.testMsg.length > 0) {
              Text(this.testMsg)
                .fontSize(13)
                .fontColor(this.testOk ? THEME_OK : THEME_ERR)
                .width('100%')
            }
          }
            .padding(18)
            .backgroundColor(THEME_CARD)
            .borderRadius(14)
            .constraintSize({ maxWidth: 640 })
            .width('100%')

          Blank().layoutWeight(1)

          Text(t('cfg.footNote'))
            .fontSize(11)
            .fontColor(THEME_DIM)
            .textAlign(TextAlign.Center)
            .lineHeight(18)
            .margin({ bottom: 28 })
          }
            .width('100%')
            .padding({ left: 24, right: 24 })
            .backgroundColor(THEME_BG)
        }
          .width('100%')
          .height('100%')
          .backgroundColor(THEME_BG)
      }
    }
      .width('100%')
      .height('100%')
      .backgroundColor(THEME_BG)
  }
}
