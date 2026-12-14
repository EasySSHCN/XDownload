/* XDownload 鸿蒙壳 UI 文案 · 四语言词条表（zh-CN/zh-TW/en/ko；MOBUI-20261210 §4.4 第4条）。
 *
 * 模式参照 EasySSH harmony 壳 common/i18n.ets：默认跟随系统语言
 * （@ohos.i18n getSystemLanguage，MOBUI-20261210 起精确区分 zh-Hans*→zh-CN /
 * zh-Hant*→zh-TW / ko*→ko，其余回退 en）；未知键回退 zh-CN 词条
 * （开发期可见，避免 UI 空白）。
 * 覆盖范围（I18N-20261203）：Index.ets 配置页 + GatewayWebView 错误页 +
 * 下载回传系统通知，全部 UI 硬编码文案并入本表；tf() 承载动态拼接文案
 * （位置占位 {0}..{n}，ArkTS 严格模式用 string[] 位置参数）。
 * MOBUI-20261210（回传桥通知化）：新增 notice.dlStart / dlProg / dlFail 系列词条
 * （下载开始、进度、失败、完成通知四语言模板）。
 * securestore/EntryAbility 的 hilog 日志文案非 UI 文案，不纳入。
 */

import { i18n } from '@kit.LocalizationKit';
import { hilog } from '@kit.PerformanceAnalysisKit';

const TAG = 'xdownload-i18n';

/** MOBUI-20261210：由 zh|en|ko 三套扩为 zh-CN/zh-TW/en/ko 四套（方案 §4.4） */
type Lang = 'zh-CN' | 'zh-TW' | 'en' | 'ko';

type Dict = Record<string, string>;

const ZH_CN: Dict = {
  'app.subtitle': '网关代下模式 · 连接远程下载引擎',
  'cfg.urlLabel': '网关 WebUI 地址',
  'cfg.tokenLabel': 'RPC Token（可选）',
  'cfg.tokenPh': '网关启用 rpc-token 鉴权时填写',
  'cfg.testBtn': '连接测试',
  'cfg.testingBtn': '测试中…',
  'cfg.saveBtn': '保存并进入',
  'cfg.needUrl': '请先输入网关 WebUI 地址',
  'cfg.testing': '正在连接 {0} …',
  'cfg.reachable': '可达 · HTTP {0} · {1}ms',
  'cfg.connFail': '连接失败 · {0} · {1}ms',
  'cfg.emptyUrl': '地址为空，无法保存',
  'cfg.footNote': '服务器需部署 xdownload-api --headless（见 deploy-gateway-linux.md）\n数据经网关转发，本机仅作远程操控面板',
  'web.errLoad': '页面加载失败 · 网络或服务器不可达',
  'web.cannotConnect': '无法连接网关',
  'web.retryBtn': '重试',
  'web.reconfigBtn': '重新配置',
  'notice.dlDoneTitle': '下载回传完成',
  'notice.dlDoneText': '{0} 已保存到应用目录 downloads',
  // MOBUI-20261210：回传桥通知化（开始/进度/失败/完成）
  'notice.dlStartTitle': '开始回传下载',
  'notice.dlStartText': '{0} 正在回传到本机…',
  'notice.dlProgText': '回传中 {0} · {1}%',
  'notice.dlFailTitle': '回传下载失败',
  'notice.dlFailText': '{0} 回传中断，请在页面重试',
  // MOBUI-F3-20261211：引擎常驻进度通知（整体速度 + 当前任务）与完成/失败通知
  'unit.speed.b': '{0} B/s',
  'unit.speed.kb': '{0} KB/s',
  'unit.speed.mb': '{0} MB/s',
  'notice.engUnnamed': '未命名任务',
  'notice.engTitle': '下载中 · {0}',
  'notice.engText': '{0} · {1}%',
  'notice.engTextUnknown': '{0} · 进度未知',
  'notice.engMore': '另有 {0} 个任务进行中',
  'notice.engDoneTitle': '下载完成',
  'notice.engDoneText': '{0} 已完成',
  'notice.engFailTitle': '下载失败',
  'notice.engFailText': '{0} 下载失败，请在页面重试',
};

const ZH_TW: Dict = {
  'app.subtitle': '網關代下模式 · 連接遠端下載引擎',
  'cfg.urlLabel': '網關 WebUI 位址',
  'cfg.tokenLabel': 'RPC Token（選填）',
  'cfg.tokenPh': '網關啟用 rpc-token 驗證時填寫',
  'cfg.testBtn': '連線測試',
  'cfg.testingBtn': '測試中…',
  'cfg.saveBtn': '儲存並進入',
  'cfg.needUrl': '請先輸入網關 WebUI 位址',
  'cfg.testing': '正在連線 {0} …',
  'cfg.reachable': '可連線 · HTTP {0} · {1}ms',
  'cfg.connFail': '連線失敗 · {0} · {1}ms',
  'cfg.emptyUrl': '位址為空，無法儲存',
  'cfg.footNote': '伺服器需部署 xdownload-api --headless（見 deploy-gateway-linux.md）\n資料經網關轉發，本機僅作遠端操控面板',
  'web.errLoad': '頁面載入失敗 · 網路或伺服器不可達',
  'web.cannotConnect': '無法連接網關',
  'web.retryBtn': '重試',
  'web.reconfigBtn': '重新設定',
  'notice.dlDoneTitle': '下載回傳完成',
  'notice.dlDoneText': '{0} 已儲存到應用目錄 downloads',
  // MOBUI-20261210：回傳橋通知化（開始/進度/失敗/完成）
  'notice.dlStartTitle': '開始回傳下載',
  'notice.dlStartText': '{0} 正在回傳到本機…',
  'notice.dlProgText': '回傳中 {0} · {1}%',
  'notice.dlFailTitle': '回傳下載失敗',
  'notice.dlFailText': '{0} 回傳中斷，請在頁面重試',
  // MOBUI-F3-20261211：引擎常駐進度通知（整體速度 + 目前任務）與完成/失敗通知
  'unit.speed.b': '{0} B/s',
  'unit.speed.kb': '{0} KB/s',
  'unit.speed.mb': '{0} MB/s',
  'notice.engUnnamed': '未命名任務',
  'notice.engTitle': '下載中 · {0}',
  'notice.engText': '{0} · {1}%',
  'notice.engTextUnknown': '{0} · 進度未知',
  'notice.engMore': '另有 {0} 個任務進行中',
  'notice.engDoneTitle': '下載完成',
  'notice.engDoneText': '{0} 已完成',
  'notice.engFailTitle': '下載失敗',
  'notice.engFailText': '{0} 下載失敗，請在頁面重試',
};

const EN: Dict = {
  'app.subtitle': 'Gateway download mode · remote download engine',
  'cfg.urlLabel': 'Gateway WebUI URL',
  'cfg.tokenLabel': 'RPC Token (optional)',
  'cfg.tokenPh': 'Required when the gateway enables rpc-token auth',
  'cfg.testBtn': 'Test connection',
  'cfg.testingBtn': 'Testing…',
  'cfg.saveBtn': 'Save and open',
  'cfg.needUrl': 'Enter the gateway WebUI URL first',
  'cfg.testing': 'Connecting {0} …',
  'cfg.reachable': 'Reachable · HTTP {0} · {1}ms',
  'cfg.connFail': 'Connect failed · {0} · {1}ms',
  'cfg.emptyUrl': 'URL is empty, nothing to save',
  'cfg.footNote': 'Server needs xdownload-api --headless (see deploy-gateway-linux.md)\nTraffic goes through the gateway; this device is only a remote control panel',
  'web.errLoad': 'Page load failed · network or server unreachable',
  'web.cannotConnect': 'Cannot reach the gateway',
  'web.retryBtn': 'Retry',
  'web.reconfigBtn': 'Reconfigure',
  'notice.dlDoneTitle': 'Download hand-off complete',
  'notice.dlDoneText': '{0} saved to the app downloads folder',
  // MOBUI-20261210: download hand-off notification (start/progress/fail/done)
  'notice.dlStartTitle': 'Download hand-off started',
  'notice.dlStartText': 'Handing off {0} …',
  'notice.dlProgText': 'Hand-off {0} · {1}%',
  'notice.dlFailTitle': 'Download hand-off failed',
  'notice.dlFailText': '{0} hand-off interrupted, retry on the page',
  // MOBUI-F3-20261211: engine progress notification (overall speed + current task) and done/fail
  'unit.speed.b': '{0} B/s',
  'unit.speed.kb': '{0} KB/s',
  'unit.speed.mb': '{0} MB/s',
  'notice.engUnnamed': 'Unnamed task',
  'notice.engTitle': 'Downloading · {0}',
  'notice.engText': '{0} · {1}%',
  'notice.engTextUnknown': '{0} · progress unknown',
  'notice.engMore': '{0} more task(s) running',
  'notice.engDoneTitle': 'Download complete',
  'notice.engDoneText': '{0} finished',
  'notice.engFailTitle': 'Download failed',
  'notice.engFailText': '{0} failed, retry on the page',
};

const KO: Dict = {
  'app.subtitle': '게이트웨이 대리 다운로드 모드 · 원격 다운로드 엔진 연결',
  'cfg.urlLabel': '게이트웨이 WebUI 주소',
  'cfg.tokenLabel': 'RPC 토큰 (선택)',
  'cfg.tokenPh': '게이트웨이에서 rpc-token 인증 활성화 시 입력',
  'cfg.testBtn': '연결 테스트',
  'cfg.testingBtn': '테스트 중…',
  'cfg.saveBtn': '저장 후 열기',
  'cfg.needUrl': '먼저 게이트웨이 WebUI 주소를 입력하세요',
  'cfg.testing': '{0} 연결 중 …',
  'cfg.reachable': '접근 가능 · HTTP {0} · {1}ms',
  'cfg.connFail': '연결 실패 · {0} · {1}ms',
  'cfg.emptyUrl': '주소가 비어 있어 저장할 수 없음',
  'cfg.footNote': '서버에 xdownload-api --headless 배포 필요 (deploy-gateway-linux.md 참조)\n데이터는 게이트웨이를 통해 전달되며, 이 기기는 원격 제어 패널 역할만 함',
  'web.errLoad': '페이지 로드 실패 · 네트워크 또는 서버 접근 불가',
  'web.cannotConnect': '게이트웨이에 연결할 수 없음',
  'web.retryBtn': '재시도',
  'web.reconfigBtn': '다시 설정',
  'notice.dlDoneTitle': '다운로드 전송 완료',
  'notice.dlDoneText': '앱 downloads 폴더에 저장됨: {0}',
  // MOBUI-20261210: 다운로드 전송 알림 (시작/진행/실패/완료)
  'notice.dlStartTitle': '다운로드 전송 시작',
  'notice.dlStartText': '{0} 전송 중…',
  'notice.dlProgText': '전송 중 {0} · {1}%',
  'notice.dlFailTitle': '다운로드 전송 실패',
  'notice.dlFailText': '{0} 전송 중단됨, 페이지에서 재시도하세요',
  // MOBUI-F3-20261211: 엔진 진행 알림(전체 속도 + 현재 작업) 및 완료/실패 알림
  'unit.speed.b': '{0} B/s',
  'unit.speed.kb': '{0} KB/s',
  'unit.speed.mb': '{0} MB/s',
  'notice.engUnnamed': '이름 없는 작업',
  'notice.engTitle': '다운로드 중 · {0}',
  'notice.engText': '{0} · {1}%',
  'notice.engTextUnknown': '{0} · 진행률 알 수 없음',
  'notice.engMore': '다른 작업 {0}개 진행 중',
  'notice.engDoneTitle': '다운로드 완료',
  'notice.engDoneText': '{0} 완료',
  'notice.engFailTitle': '다운로드 실패',
  'notice.engFailText': '{0} 실패, 페이지에서 재시도하세요',
};

const DICTS: Record<string, Dict> = {};
DICTS['zh-CN'] = ZH_CN;
DICTS['zh-TW'] = ZH_TW;
DICTS['en'] = EN;
DICTS['ko'] = KO;

let cachedLang: Lang | null = null;

/** 系统语言 → 词条语言（MOBUI-20261210 精确前缀匹配：
 *  zh-Hans*→zh-CN、zh-Hant*→zh-TW（script 忽略大小写）、裸 zh 前缀→zh-CN、
 *  ko*→ko，其余回退 en） */
function detectLang(): Lang {
  if (cachedLang !== null) {
    return cachedLang;
  }
  let lang: Lang = 'en';
  try {
    const sys = i18n.System.getSystemLanguage().toLowerCase();
    if (sys.startsWith('zh-hans')) {
      lang = 'zh-CN';
    } else if (sys.startsWith('zh-hant')) {
      lang = 'zh-TW';
    } else if (sys.startsWith('zh')) {
      lang = 'zh-CN'; // 老系统仅上报 "zh" / "zh-CN" 无 script 段 → 简体默认
    } else if (sys.startsWith('ko')) {
      lang = 'ko';
    }
  } catch (e) {
    hilog.warn(0, TAG, 'getSystemLanguage failed: %{public}s', (e as Error).message);
  }
  cachedLang = lang;
  return lang;
}

/** 取词条；未知键回退 zh-CN 词条（开发期可见，避免 UI 空白） */
export function t(key: string): string {
  const lang = detectLang();
  const d = DICTS[lang];
  if (d !== undefined && d[key] !== undefined) {
    return d[key];
  }
  const z = DICTS['zh-CN'];
  return z[key] !== undefined ? z[key] : key;
}

/** 当前语言（zh-CN/zh-TW/en/ko，进程缓存） */
export function getLang(): string {
  return detectLang();
}

/** 模板词条：位置占位替换（如 tf('cfg.reachable', [String(200), String(48)])），
 *  模板中 {0}..{n} 按调用方数组顺序替换，未提供的占位符原样保留；未知键同 t() 回退。
 *  （ArkTS 严格模式拒绝内联对象字面量实参，故用 string[] 而非 Record 命名参数。） */
export function tf(key: string, params: string[]): string {
  let s = t(key);
  for (let i = 0; i < params.length; i++) {
    const ph = `{${i}}`;
    if (s.indexOf(ph) >= 0) {
      s = s.split(ph).join(params[i]);
    }
  }
  return s;
}
