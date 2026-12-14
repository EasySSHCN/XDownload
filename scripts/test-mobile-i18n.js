// scripts/test-mobile-i18n.js —— 手机版 WebUI 移动层回归测试（D5 目录名映射 + D11 升级说明占位）
// 用法：node scripts/test-mobile-i18n.js
// 说明：以源码字符串抽取被测函数，用各语言 locale 词典驱动——不需要浏览器或真机。
const fs = require('fs');
const path = require('path');

const root = path.resolve(__dirname, '..');
const appJsPath = path.join(root, 'internal/webui/dist/app.js');
const appJs = fs.readFileSync(appJsPath, 'utf8');

let fail = 0;
let pass = 0;
const check = (cond, label, extra) => {
  if (cond) { pass++; return; }
  fail++;
  console.log('FAIL ' + label + (extra === undefined ? '' : ' → ' + extra));
};

// ---------- D5: fpDirName 目录快捷名映射 ----------
const start = appJs.indexOf('function fpDirName(');
check(start >= 0, 'fpDirName 定义存在');
let fn = null;
if (start >= 0) {
  const end = appJs.indexOf('\n}', start);
  fn = new Function('t', appJs.slice(start, end + 2) + '\nreturn fpDirName;');
}
const locale = (l) => JSON.parse(fs.readFileSync(path.join(root, `internal/webui/dist/locales/${l}.json`), 'utf8'));
const expect = {
  'zh-CN': { '桌面': '桌面', '下载': '下载', '此电脑': '此电脑' },
  'zh-TW': { '文档': '文件', '下载': '下載', '视频': '影片' },
  en: { '桌面': 'Desktop', '文档': 'Documents', '下载': 'Downloads', '图片': 'Pictures', '音乐': 'Music', '视频': 'Videos', '此电脑': 'This PC' },
  ko: { '桌面': '바탕 화면', '下载': '다운로드', '视频': '동영상' },
};
for (const [lang, cases] of Object.entries(expect)) {
  const L = locale(lang);
  const t = (k) => L[k] || k;
  const f = fn(t);
  for (const [input, want] of Object.entries(cases)) {
    check(f(input) === want, `fpDirName[${lang}] ${input}`, f(input) + ' want ' + want);
  }
  check(f('我的项目A') === '我的项目A', `fpDirName[${lang}] 未知目录原样透传`, f('我的项目A'));
}
if (fn) check(fn((k) => k)('Desktop') === 'Desktop', 'fpDirName 英文输入不误改');

// ---------- D11: 升级说明占位翻译（applySettingsI18n 词典键） ----------
const zhKey = '检查更新后显示新版本更新说明。';
check(appJs.includes('"检查更新后显示新版本更新说明。":"Update notes appear after checking for updates."'),
  'D11 EN 词典键存在');
check(appJs.includes('"检查更新后显示新版本更新说明。":"檢查更新後顯示新版本更新說明。"'),
  'D11 TW 词典键存在');
check(appJs.includes('"检查更新后显示新版本更新说明。":"업데이트 확인 후 새 버전 릴리스 노트가 표시됩니다."'),
  'D11 KO 词典键存在');
check(appJs.includes('#sec-upd-notes"').toString() === 'true' || /#sec-upd-notes"/.test(appJs),
  'D11 #sec-upd-notes 已纳入翻译选择器');
const indexHtml = fs.readFileSync(path.join(root, 'internal/webui/dist/index.html'), 'utf8');
check(indexHtml.includes('id="sec-upd-notes"'), 'D11 占位节点存在于 index.html');
check(indexHtml.includes(zhKey), 'D11 中文占位原文存在');

// ---------- 三副本一致（快速） ----------
for (const f of ['app.js', 'app.css', 'index.html']) {
  const a = fs.readFileSync(path.join(root, 'internal/webui/dist', f));
  const b = fs.readFileSync(path.join(root, 'web/dist', f));
  check(a.equals(b), `三副本一致 ${f}`);
}

console.log(`mobile-i18n: PASS ${pass} / FAIL ${fail}`);
process.exit(fail === 0 ? 0 : 1);
