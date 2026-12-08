import { AbilityConstant, UIAbility, Want } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { window } from '@kit.ArkUI';
import { migrateFromPrefs, auditPrefsKeys } from '../common/securestore';

const DOMAIN: number = 0x0000;
const TAG: string = 'xdownload';

export default class EntryAbility extends UIAbility {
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