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
 * P3-R1-20261220（LEAD 最小例外）：新增 m.gateway.* 词条（模式提示/离线提示/网关状态/
 * 迁移说明标题与五条正文/关闭），仅服务鸿蒙旧网关壳 R1 退路提示与迁移说明，未改既有键。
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
  'gw2.pairOk': '配对成功 · v2 契约 · 数据面已启动',
  'gw2.pairFail': '配对失败 · {0}',
  'gw2.pairBadVer': '网关契约版本 {0} ≠ 2，请升级 PC 端引擎',
  'gw2.netTimeout': '连接超时 · 请确认 PC 网关已启动且网络可达',
  'gw2.netRefused': '连接被拒绝 · 端口未监听，请检查 PC 网关',
  'gw2.netReset': '连接被重置 · 网关或网络中断，请重试',
  'gw2.netDns': '域名解析失败 · 请检查网关地址',
  'gw2.netOther': '网络连接失败 · 请检查 PC 网关',
  'gw2.degraded': '数据面连接多次失败 · 请检查 PC 网关是否在线',
  'gw2.reconnectFail': '已存网关配置不完整 · 请重新配对',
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
  // P3-R1-20261220：鸿蒙网关模式（R1 退路）模式提示 / 迁移说明四语言词条
  'm.gateway.mode_notice': '本机为鸿蒙网关模式：任务在网关服务器执行，需已配置网关并联网',
  'm.gateway.mode_offline': '网关未连接：请检查网络与网关配置；离线时不可新建或继续下载',
  'm.gateway.mode_server': '当前网关：{0}（连接状态：{1}）',
  'm.gateway.status_online': '已连接',
  'm.gateway.status_offline': '未连接',
  'm.gateway.entry_config': '网关配置',
  'm.gateway.migrate_title': '网关模式迁移说明',
  'm.gateway.migrate_hint': '本机为网关代下模式，任务与文件保存在网关服务器；点此查看使用与迁移说明',
  'm.gateway.migrate_body_1': '本机为鸿蒙网关模式（R1 退路）：手机端没有本地下载引擎，任务是控制面板与回传桥，下载在网关服务器执行。',
  'm.gateway.migrate_body_2': '使用：在网关配置页填写网关 WebUI 地址与 RPC Token（网关启用鉴权时必填），保存并进入；任务完成后在任务详情点「回传到手机」。',
  'm.gateway.migrate_body_3': '离线与网络：网关离线或断网时不可新建或继续下载；恢复网络与网关可达后重试或重新加载即可。',
  'm.gateway.migrate_body_4': '换机或重装：重新填写网关地址与 RPC Token；任务、队列与文件保存在网关侧，手机本地只有网关配置、偏好设置与已回传文件。',
  'm.gateway.migrate_body_5': '版本与分发：当前没有新的鸿蒙原生版可升级；旧版安装包继续由官网侧载分发，应用商店上架延后；将来若提供新方案将另行说明。',
  'm.gateway.close': '关闭',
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
  'gw2.pairOk': '配對成功 · v2 契約 · 資料面已啟動',
  'gw2.pairFail': '配對失敗 · {0}',
  'gw2.pairBadVer': '閘道契約版本 {0} ≠ 2，請升級 PC 端引擎',
  'gw2.netTimeout': '連線逾時 · 請確認 PC 閘道已啟動且網路可達',
  'gw2.netRefused': '連線被拒絕 · 連接埠未監聽，請檢查 PC 閘道',
  'gw2.netReset': '連線被重置 · 閘道或網路中斷，請重試',
  'gw2.netDns': '域名解析失敗 · 請檢查閘道位址',
  'gw2.netOther': '網路連線失敗 · 請檢查 PC 閘道',
  'gw2.degraded': '資料面連線多次失敗 · 請檢查 PC 閘道是否在線',
  'gw2.reconnectFail': '已存閘道設定不完整 · 請重新配對',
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
  // P3-R1-20261220：鴻蒙網關模式（R1 退路）模式提示 / 遷移說明四語言詞條
  'm.gateway.mode_notice': '本機為鴻蒙網關模式：任務在網關伺服器執行，需已設定網關並連網',
  'm.gateway.mode_offline': '網關未連線：請檢查網路與網關設定；離線時不可新建或繼續下載',
  'm.gateway.mode_server': '目前網關：{0}（連線狀態：{1}）',
  'm.gateway.status_online': '已連線',
  'm.gateway.status_offline': '未連線',
  'm.gateway.entry_config': '網關設定',
  'm.gateway.migrate_title': '網關模式遷移說明',
  'm.gateway.migrate_hint': '本機為網關代下模式，任務與檔案儲存在網關伺服器；點此查看使用與遷移說明',
  'm.gateway.migrate_body_1': '本機為鴻蒙網關模式（R1 退路）：手機端沒有本地下載引擎，任務是控制面板與回傳橋，下載在網關伺服器執行。',
  'm.gateway.migrate_body_2': '使用：在網關設定頁填寫網關 WebUI 位址與 RPC Token（網關啟用驗證時必填），儲存並進入；任務完成後在任務詳情點「回傳到手機」。',
  'm.gateway.migrate_body_3': '離線與網路：網關離線或斷網時不可新建或繼續下載；恢復網路與網關可達後重試或重新載入即可。',
  'm.gateway.migrate_body_4': '換機或重裝：重新填寫網關位址與 RPC Token；任務、佇列與檔案儲存在網關側，手機本地只有網關設定、偏好設定與已回傳檔案。',
  'm.gateway.migrate_body_5': '版本與分發：目前沒有新的鴻蒙原生版可升級；舊版安裝包繼續由官網側載分發，應用商店上架延後；將來若提供新方案將另行說明。',
  'm.gateway.close': '關閉',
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
  'gw2.pairOk': 'Paired · v2 contract · data plane started',
  'gw2.pairFail': 'Pairing failed · {0}',
  'gw2.pairBadVer': 'Gateway contract version {0} ≠ 2, please upgrade the PC engine',
  'gw2.netTimeout': 'Connection timed out · make sure the PC gateway is running and reachable',
  'gw2.netRefused': 'Connection refused · port not listening, check the PC gateway',
  'gw2.netReset': 'Connection reset · gateway or network interrupted, please retry',
  'gw2.netDns': 'DNS resolution failed · check the gateway address',
  'gw2.netOther': 'Network connection failed · check the PC gateway',
  'gw2.degraded': 'Data plane connection failed repeatedly · check if the PC gateway is online',
  'gw2.reconnectFail': 'Saved gateway config incomplete · please pair again',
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
  // P3-R1-20261220: HarmonyOS gateway mode (R1 fallback) mode notice / migration guide strings
  'm.gateway.mode_notice': 'This device is in HarmonyOS gateway mode: tasks run on the gateway server; a configured gateway and network connection are required',
  'm.gateway.mode_offline': 'Gateway offline: check the network and gateway settings; new or resumed downloads are unavailable while offline',
  'm.gateway.mode_server': 'Current gateway: {0} (connection: {1})',
  'm.gateway.status_online': 'Connected',
  'm.gateway.status_offline': 'Offline',
  'm.gateway.entry_config': 'Gateway settings',
  'm.gateway.migrate_title': 'Gateway mode migration guide',
  'm.gateway.migrate_hint': 'This device uses gateway download hand-off: tasks and files stay on the gateway server. Tap to view usage and migration notes',
  'm.gateway.migrate_body_1': 'This device uses HarmonyOS gateway mode (R1 fallback): there is no local download engine. The phone is a control panel and hand-off bridge; downloads run on the gateway server.',
  'm.gateway.migrate_body_2': 'Usage: enter the gateway WebUI URL and RPC Token (required when the gateway enables auth) on the gateway settings page, then save and open. When a task finishes, tap "Hand off to phone" on its details page.',
  'm.gateway.migrate_body_3': 'Offline and network: new or resumed downloads are unavailable when the gateway is offline or the network is down. Retry or reload once the network and gateway are reachable.',
  'm.gateway.migrate_body_4': 'Switching or reinstalling: enter the gateway URL and RPC Token again. Tasks, queue and files stay on the gateway; the phone only stores gateway settings, preferences and handed-off files.',
  'm.gateway.migrate_body_5': 'Versions and distribution: there is no new native HarmonyOS version to upgrade to. The legacy package continues to be sideloaded from the official site; store listing is postponed. Any future option will be announced separately.',
  'm.gateway.close': 'Close',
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
  'gw2.pairOk': '페어링 성공 · v2 계약 · 데이터 플레인 시작됨',
  'gw2.pairFail': '페어링 실패 · {0}',
  'gw2.pairBadVer': '게이트웨이 계약 버전 {0} ≠ 2, PC 엔진을 업그레이드하세요',
  'gw2.netTimeout': '연결 시간 초과 · PC 게이트웨이가 실행 중이고 네트워크가 연결 가능한지 확인하세요',
  'gw2.netRefused': '연결 거부됨 · 포트가 리스닝하지 않음, PC 게이트웨이를 확인하세요',
  'gw2.netReset': '연결 재설정 · 게이트웨이 또는 네트워크 중단, 재시도하세요',
  'gw2.netDns': 'DNS 확인 실패 · 게이트웨이 주소를 확인하세요',
  'gw2.netOther': '네트워크 연결 실패 · PC 게이트웨이를 확인하세요',
  'gw2.degraded': '데이터 플레인 연결 반복 실패 · PC 게이트웨이 온라인 여부를 확인하세요',
  'gw2.reconnectFail': '저장된 게이트웨이 설정 불완전 · 다시 페어링하세요',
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
  // P3-R1-20261220: HarmonyOS 게이트웨이 모드(R1 대체 경로) 모드 안내 / 마이그레이션 안내 문자열
  'm.gateway.mode_notice': '이 기기는 HarmonyOS 게이트웨이 모드입니다: 작업은 게이트웨이 서버에서 실행되며 게이트웨이 설정과 네트워크 연결이 필요합니다',
  'm.gateway.mode_offline': '게이트웨이 연결 끊김: 네트워크와 게이트웨이 설정을 확인하세요. 오프라인에서는 새 작업이나 이어받기가 불가합니다',
  'm.gateway.mode_server': '현재 게이트웨이: {0} (연결 상태: {1})',
  'm.gateway.status_online': '연결됨',
  'm.gateway.status_offline': '연결 안 됨',
  'm.gateway.entry_config': '게이트웨이 설정',
  'm.gateway.migrate_title': '게이트웨이 모드 마이그레이션 안내',
  'm.gateway.migrate_hint': '이 기기는 게이트웨이 대리 다운로드 모드이며 작업과 파일은 게이트웨이 서버에 저장됩니다. 사용 및 마이그레이션 안내를 보려면 탭하세요',
  'm.gateway.migrate_body_1': '이 기기는 HarmonyOS 게이트웨이 모드(R1 대체 경로)입니다: 로컬 다운로드 엔진이 없으며, 휴대폰은 제어판과 전송 브리지 역할만 하고 다운로드는 게이트웨이 서버에서 실행됩니다.',
  'm.gateway.migrate_body_2': '사용법: 게이트웨이 설정 페이지에서 게이트웨이 WebUI 주소와 RPC 토큰(게이트웨이 인증 사용 시 필수)을 입력하고 저장 후 들어갑니다. 작업이 끝나면 작업 상세에서 "휴대폰으로 전송"을 누릅니다.',
  'm.gateway.migrate_body_3': '오프라인 및 네트워크: 게이트웨이가 오프라인이거나 네트워크가 끊기면 새 작업이나 이어받기를 할 수 없습니다. 네트워크와 게이트웨이가 다시 연결되면 재시도하거나 새로고침하세요.',
  'm.gateway.migrate_body_4': '기기 변경 또는 재설치: 게이트웨이 주소와 RPC 토큰을 다시 입력하세요. 작업, 대기열, 파일은 게이트웨이에 남아 있으며 휴대폰에는 게이트웨이 설정, 환경설정, 전송된 파일만 저장됩니다.',
  'm.gateway.migrate_body_5': '버전 및 배포: 업그레이드할 새 네이티브 HarmonyOS 버전은 없습니다. 구버전 패키지는 계속 공식 사이트에서 사이드로드로 배포되며 스토어 등록은 연기됩니다. 향후 새 방안이 마련되면 별도로 안내합니다.',
  'm.gateway.close': '닫기',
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
