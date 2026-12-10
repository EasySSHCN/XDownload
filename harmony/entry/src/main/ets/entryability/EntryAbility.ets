import { AbilityConstant, UIAbility, Want, Configuration, ConfigurationConstant } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { window } from '@kit.ArkUI';
import { migrateFromPrefs, auditPrefsKeys } from '../common/securestore';
// MOBUI-20261210 F2：系统分享接收（want 解析 + AppStorage 中转键）
import { KEY_PENDING_SHARE, KEY_SHARE_PULSE, extractShareUrls } from '../common/sharebridge';

const DOMAIN: number = 0x0000;
const TAG: string = 'xdownload';

export default class EntryAbility extends UIAbility {
  /** MOBUI-20261210 F2：解析分享/打开 want（onCreate 冷启动 + onNewWant 热启动共用）。
   *  http(s)/magnet 链接写入 pending（AppStorage），并触发 share_pulse 通知页面 drain；
   *  GatewayWebView 页面加载完成后 controller.runJavaScript 调 window.nxdOpenNewTask。 */
  private handleShareWant(want: Want): void {
    try {
      const urls: string = extractShareUrls(want);
      if (urls.length > 0) {
        AppStorage.setOrCreate(KEY_PENDING_SHARE, urls);
        AppStorage.setOrCreate(KEY_SHARE_PULSE, Date.now());
        hilog.info(DOMAIN, TAG, 'share want parsed: %{public}d line(s)', urls.split('\n').length);
      }
    } catch (e) {
      hilog.warn(DOMAIN, TAG, 'parse share want failed: %{public}s', (e as Error).message);
    }
  }

  /** MOBUI-20261210：系统深浅色初始化（EntryAbility 读不到 WebUI 用户主题，
   *  直接同步系统值；GatewayWebView onPageEnd 写 localStorage['xd-theme'] + refresh） */
  private initSysTheme(): void {
    try {
      const dark: boolean =
        this.context.config.colorMode === ConfigurationConstant.ColorMode.COLOR_MODE_DARK;
      AppStorage.setOrCreate('xd_sys_theme', dark ? 'dark' : 'light');
    } catch (e) {
      hilog.warn(DOMAIN, TAG, 'init sys theme failed: %{public}s', (e as Error).message);
    }
  }

  onCreate(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    hilog.info(DOMAIN, TAG, '%{public}s', 'XDownload EntryAbility onCreate');
    // 凭据加密迁移：老版本 xdownload_gateway 中的 rpc_token 明文 → Asset 加密存储（幂等）
    try {
      const moved = migrateFromPrefs(this.context, 'xdownload_gateway', ['rpc_token']);
      if (moved > 0) {
        hilog.info(DOMAIN, TAG, 'credential migration done: %{public}d field(s) → asset', moved);
      }
      auditPrefsKeys(this.context, 'xdownload_gateway', ['rpc_token']);
    } catch (e) {
      hilog.warn(DOMAIN, TAG, 'credential migration failed: %{public}s', (e as Error).message);
    }
    // MOBUI-20261210：系统深浅色初始值（深色跟随 F9 的壳侧数据源）
    this.initSysTheme();
    // want 参数预填网关配置（aa start --ps gateway_url ... --ps rpc_token ...）
    try {
      const p = want.parameters ?? {};
      const u = p['gateway_url'];
      if (u !== undefined && String(u).length > 0) {
        AppStorage.setOrCreate('xd_launch_url', String(u));
        AppStorage.setOrCreate('xd_launch_token', String(p['rpc_token'] ?? ''));
      }
    } catch (e) {
      hilog.warn(DOMAIN, TAG, '%{public}s', 'parse launch want failed');
    }
    // MOBUI-20261210 F2：冷启动分享接收（viewData URI / 分享面板文本）
    this.handleShareWant(want);
  }

  /** MOBUI-20261210 F2：热启动分享接收（应用已在运行时系统分享面板再次投递） */
  onNewWant(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    hilog.info(DOMAIN, TAG, '%{public}s', 'XDownload EntryAbility onNewWant');
    this.handleShareWant(want);
  }

  /** MOBUI-20261210（F9 深色跟随）：系统深浅色变化 → AppStorage，
   *  GatewayWebView @Watch 写 localStorage['xd-theme'] + controller.refresh() 重解析 */
  onConfigurationUpdate(newConfig: Configuration): void {
    try {
      const dark: boolean =
        newConfig.colorMode === ConfigurationConstant.ColorMode.COLOR_MODE_DARK;
      AppStorage.setOrCreate('xd_sys_theme', dark ? 'dark' : 'light');
      hilog.info(DOMAIN, TAG, 'sys theme → %{public}s', dark ? 'dark' : 'light');
    } catch (e) {
      hilog.warn(DOMAIN, TAG, 'onConfigurationUpdate failed: %{public}s', (e as Error).message);
    }
  }

  onDestroy(): void {
    hilog.info(DOMAIN, TAG, '%{public}s', 'XDownload EntryAbility onDestroy');
  }

  onWindowStageCreate(windowStage: window.WindowStage): void {
    hilog.info(DOMAIN, TAG, '%{public}s', 'XDownload EntryAbility onWindowStageCreate');
    // 深色主题联动：状态栏/导航栏与引擎 WebUI 底色一致（#0f1115）
    try {
      const mw = windowStage.getMainWindowSync();
      mw.setWindowSystemBarProperties({
        statusBarColor: '#0f1115',
        statusBarContentColor: '#e8eaf0',
        navigationBarColor: '#0f1115',
        navigationBarContentColor: '#e8eaf0'
      }).catch(() => {
      });
    } catch (e) {
      hilog.warn(DOMAIN, TAG, '%{public}s', 'system bar styling skipped');
    }
    windowStage.loadContent('pages/Index', (err) => {
      if (err.code) {
        hilog.error(DOMAIN, TAG, 'Failed to load the content. Cause: %{public}s', JSON.stringify(err) ?? '');
        return;
      }
      hilog.info(DOMAIN, TAG, '%{public}s', 'Succeeded in loading the content.');
    });
  }

  onWindowStageDestroy(): void {
    hilog.info(DOMAIN, TAG, '%{public}s', 'XDownload EntryAbility onWindowStageDestroy');
  }

  onForeground(): void {
    hilog.info(DOMAIN, TAG, '%{public}s', 'XDownload EntryAbility onForeground');
  }

  onBackground(): void {
    hilog.info(DOMAIN, TAG, '%{public}s', 'XDownload EntryAbility onBackground');
  }
}