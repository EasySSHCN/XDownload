// stash rel-1421 merge verification via headless Edge CDP.
// usage: node verify-stash-merge.mjs <download-url> <en-download-url> <changelog-url>
// exit 0 = all pass; 1 = failures; 2 = usage.
import { writeFileSync, mkdirSync } from 'fs';
const HTTP = 'http://127.0.0.1:9333';
const [dlUrl, dlEnUrl, clUrl] = process.argv.slice(2);
if (!dlUrl || !dlEnUrl || !clUrl) { console.error('usage: node verify-stash-merge.mjs <dl> <dl-en> <changelog>'); process.exit(2); }

const targets = await (await fetch(HTTP + '/json')).json();
const page = targets.find(t => t.type === 'page');
const ws = new WebSocket(page.webSocketDebuggerUrl);
let id = 0; const pend = new Map();
const toText = async d => { let x = d.data; if (typeof x === 'string') return x; if (x instanceof ArrayBuffer) return new TextDecoder().decode(x); if (x && x.arrayBuffer) return new TextDecoder().decode(await x.arrayBuffer()); return String(x); };
ws.addEventListener('message', async d => { const m = JSON.parse(await toText(d));
  if (m.method === 'Runtime.exceptionThrown') console.log('PAGE-EXC ' + JSON.stringify(m.params.exceptionDetails.exception?.description || m.params.exceptionDetails));
  if (m.id && pend.has(m.id)) { pend.get(m.id)(m); pend.delete(m.id); } });
const send = (method, params = {}) => new Promise(res => { const i = ++id; pend.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
const evaljs = async expr => {
  const r = await send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true });
  if (r.result.exceptionDetails) throw new Error('page error: ' + JSON.stringify(r.result.exceptionDetails.exception?.description || r.result.exceptionDetails));
  return r.result.result.value;
};
await new Promise(r => ws.addEventListener('open', r));
await send('Runtime.enable');
await send('Page.enable');
const results = [];
function check(name, ok, detail = '') { results.push({ name, ok, detail }); console.log((ok ? 'PASS' : 'FAIL') + ' ' + name + (detail ? ' | ' + detail : '')); }
const shot = async name => {
  const s = await send('Page.captureScreenshot', { format: 'png' });
  writeFileSync(name + '.png', Buffer.from(s.result.data, 'base64'));
  console.log('SHOT saved ' + name + '.png');
};
const nav = async url => { await send('Page.navigate', { url }); await new Promise(r => setTimeout(r, 800)); };

// A) download.html 2.0 section
await nav(dlUrl);
let s = JSON.parse(await evaljs(`(function(){
  const sec = document.getElementById('dl-cards-mobile20');
  if (!sec) return JSON.stringify({exists:false});
  const a = document.querySelector('#dl-card-android-2 a');
  const h = document.querySelector('#dl-card-harmony-2 a');
  return JSON.stringify({exists:true, androidHref:a&&a.getAttribute('href'), harmonyHref:h&&h.getAttribute('href'),
    harmonyDisabled:h&&h.getAttribute('aria-disabled'), rel:h&&h.getAttribute('rel'),
    legacyKept:!!document.querySelector('#dl-card-portable')});
})()`));
check('A2.0 section exists', s.exists === true);
check('A android href = /ota/mobile/files/android/...', s.androidHref === 'https://xdownload.cn/ota/mobile/files/android/XDownload-2.0.0-android-arm64.apk', s.androidHref);
check('A harmony href = /ota/mobile/files/harmony/... + pending', s.harmonyHref === 'https://xdownload.cn/ota/mobile/files/harmony/XDownload-2.0.0-harmony.hap' && s.harmonyDisabled === 'true' && s.rel === 'nofollow', JSON.stringify(s));
check('A legacy 1.x card kept', s.legacyKept === true);
await shot('shot-download-2.0');
await evaljs(`document.getElementById('dl-cards-mobile20').scrollIntoView(); 'ok'`);
await new Promise(r => setTimeout(r, 300));
await shot('shot-download-2.0-section');

// B) en/download.html 2.0 section
await nav(dlEnUrl);
s = JSON.parse(await evaljs(`(function(){
  const sec = document.getElementById('dl-cards-mobile20');
  const a = sec && sec.querySelector('#dl-card-android-2 a');
  return JSON.stringify({exists:!!sec, androidHref:a&&a.getAttribute('href')});
})()`));
check('B en 2.0 section + href', s.exists === true && s.androidHref === 'https://xdownload.cn/ota/mobile/files/android/XDownload-2.0.0-android-arm64.apk', JSON.stringify(s));

// C) changelog UX (CL-COLLAPSE-KEEP / nested fix / page-size / toast / first-last)
await nav(clUrl);
const TOPRELS = "[...document.querySelector('.release').parentNode.children].filter(el=>el.classList&&el.classList.contains('release')&&el.style.display!=='none')";
s = JSON.parse(await evaljs(`(function(){
  const vis=${TOPRELS};
  const exp=vis.filter(r=>!r.classList.contains('cl-collapsed'));
  const nav=document.querySelector('.cl-pagination');
  return JSON.stringify({total:${TOPRELS.replace("&&el.style.display!=='none'", '')}.length, visible:vis.length, expanded:exp.length,
    navOK:!!nav, cur:nav?nav.querySelector('.cl-page-btn.cl-current').textContent:''});
})()`));
check('C first screen: 10 shown, only latest expanded', s.visible === Math.min(10, s.total) && s.expanded === 1, JSON.stringify(s));
check('C pagination present, page1 highlighted', s.navOK && s.cur === '1');
s = JSON.parse(await evaljs(`(function(){
  const rels=${TOPRELS};
  rels[1].querySelector('.release-head').click();
  const open=!rels[1].classList.contains('cl-collapsed');
  const b=[...document.querySelectorAll('.cl-pagination button')].find(b=>b.textContent.trim()==='2');
  b.click();
  // 折叠记忆按设计保留：刚被手动展开的第 2 张卡翻页后仍记为展开，其余（页1剩余）保持收起
  const kept = !rels[0].classList.contains('cl-collapsed') && !rels[1].classList.contains('cl-collapsed')
    && rels.slice(2).every(r=>r.classList.contains('cl-collapsed'));
  const cur=document.querySelector('.cl-page-btn.cl-current').textContent;
  const b1=[...document.querySelectorAll('.cl-pagination button')].find(b=>b.textContent.trim()==='1');
  b1.click();
  const st1=!rels[1].classList.contains('cl-collapsed'), st0=!rels[0].classList.contains('cl-collapsed');
  return JSON.stringify({open,kept,cur,st1,st0});
})()`));
check('C head toggle + page round-trip keeps collapse', s.open && s.kept && s.st1 && s.st0 && s.cur==='2', JSON.stringify(s));
s = JSON.parse(await evaljs(`(function(){
  const inp=document.querySelector('.cl-page-size-input'); inp.value='5'; inp.dispatchEvent(new Event('change'));
  const vis=${TOPRELS}.length;
  inp.value='0'; inp.dispatchEvent(new Event('change'));
  const t=document.querySelector('.cl-toast');
  return JSON.stringify({vis5:vis, toast:t.classList.contains('cl-show'), text:t.textContent, vis10:${TOPRELS}.length});
})()`));
check('C page-size 5 applies; invalid 0 -> 10 + toast', s.vis5===5 && s.vis10===10 && s.toast && /已恢复为 10/.test(s.text), JSON.stringify(s));
s = JSON.parse(await evaljs(`(function(){
  const inp=document.querySelector('.cl-page-size-input'); inp.value='3'; inp.dispatchEvent(new Event('change'));
  const btns=[...document.querySelectorAll('.cl-pagination button')];
  const first=btns.find(b=>b.textContent.includes('首页')), last=btns.find(b=>b.textContent.includes('末页'));
  return JSON.stringify({firstDis:first.disabled,lastDis:last.disabled});
})()`));
check('C first disabled / last enabled at page1', s.firstDis && !s.lastDis, JSON.stringify(s));
await new Promise(r => setTimeout(r, 300));
await shot('shot-changelog-page1');

const fails = results.filter(r => !r.ok).length;
console.log('SUMMARY ' + (results.length - fails) + '/' + results.length + ' passed');
mkdirSync('.', { recursive: true });
process.exit(fails ? 1 : 0);
