// lanzou-pan: 蓝奏云(lanzou 系)分享直链解析扩展 —— 扩展生态首个真实试点。
//
// 解析全链(2026-12-08 对真实站点逐跳抓包校准,证据见
// docs/dev/R-20261207-013~015-终审报告.md):
//   ⓪ JS 反爬挑战(阿里云 WAF,acw_sc__v2):分享页首个响应是
//      <html><script>var arg1='<40 位十六进制>';…混淆脚本…</script></html>。
//      脚本去混淆后是纯字符串运算(固定置换表 m + 40 位十六进制密钥 p 的逐字节
//      异或),不依赖任何浏览器能力——本扩展就地求解,把 acw_sc__v2 写进本扩展
//      私有 cookie jar(domain=挑战页主机);随响应下发的 acw_tc 由 jar 自动
//      携带,WAF 校验两者配对后放行,重试一次即得真实页面。
//   ① GET 分享页 → <title> 文件名、"文件大小：x.y K/M/G"、<iframe src="/fn?…">、var fid
//   ② GET 签名子页(同主机,随 jar 带挑战 cookie) → wp_sign / ajaxdata / ajax 端点
//   ③ POST 端点(以签名页自己的 ajax url 声明为准,实测 /ajaxfiles.php?file=N;
//      旧版 /ajaxm.php?file=N——两端点实测同源等价,服务端只校验 sign):
//      action=downprocess&websignkey=<ajaxdata>&signs=<ajaxdata>&sign=<wp_sign>
//      &websign=&kd=1&ves=1[&p=密码]
//   ④ 响应 {zt,dom,url,inf}:zt!==1 显式报错;直链 = dom + "/file/" + url
//   ⑤ 文件夹分享(/b 开头)从 HTML 逐个提取 /iXXXX 文件页链接,按单文件链路展开
//
// 已知边界:直链所在的下载节点主机(developer*.lanrar.com 等)另有一道同款
// 挑战——下载引擎请求直链时不经本扩展的私有 jar,需要宿主在接线批次支持
// 按文件下发 cookie/请求头;文件夹新版动态列表(filemoreajax)未支持。
// Cookie(会话/验证 cookie)由引擎 per-extension 私有 jar 在每次 fetch 的
// 重定向链上逐跳自动携带/回写(R-20261207-010),扩展侧零手工管理。

var LANZOU_DEFAULT_UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36";

// ---- 小工具 ----

function lzOrigin(u) {
    var m = u.match(/^(https?:\/\/[^\/]+)/i);
    return m ? m[1] : "";
}

// lzHost 取 URL 主机名(不含端口)——cookie 的 domain 作用域。
function lzHost(u) {
    var m = u.match(/^https?:\/\/([^\/:?#]+)/i);
    return m ? m[1].toLowerCase() : "";
}

// <title> 提取 + 常见实体解码 + 去站点后缀(文件页标题即文件名)。
// 顺序:实体解码 → 压空白 → 去后缀 → trim(先 trim 会把后缀前的空格留下)。
function lzTitle(html) {
    var m = html.match(/<title>([\s\S]*?)<\/title>/i);
    if (!m) return "";
    var t = m[1]
        .replace(/&amp;/g, "&").replace(/&lt;/g, "<").replace(/&gt;/g, ">")
        .replace(/&quot;/g, "\"").replace(/&#39;/g, "'").replace(/&nbsp;/g, " ")
        .replace(/\s+/g, " ");
    t = t.replace(/[-–—]\s*蓝奏云.*$/, "");   // "xxx.exe - 蓝奏云"
    t = t.replace(/\s*蓝奏云.*$/, "");        // "xxx.exe 蓝奏云"
    return t.replace(/^\s+|\s+$/g, "");
}

// "85.7 M" / "802.1 K" / "1 G" / "3.5 GB" -> 字节数(解析失败返回 0)。
// 注意 goja/regexp2 怪癖:独立可选捕获组 ([KMGTP]?i?B)? 在贪婪模式下仍取
// 空分支(实测 m[2]=undefined 丢单位),单位必须手查后缀,不能靠可选组捕获。
function lzSizeBytes(s) {
    if (!s) return 0;
    var t = String(s).replace(/,/g, "");
    var m = t.match(/([\d.]+)/);
    if (!m) return 0;
    var n = parseFloat(m[1]);
    if (isNaN(n)) return 0;
    var rest = t.slice(m.index + m[1].length).replace(/^\s+/, "");
    var c = (rest.charAt(0) || "").toUpperCase();
    var k = 1;
    if (c === "K") k = 1024;
    else if (c === "M") k = 1024 * 1024;
    else if (c === "G") k = 1024 * 1024 * 1024;
    else if (c === "T") k = 1024 * 1024 * 1024 * 1024;
    return Math.floor(n * k);
}

// 依次尝试多个正则,返回第一个捕获组。
// 注意:FirstMatch 只回传捕获组——候选表正则必须带捕获组。
function lzFirstMatch(html, regexes) {
    for (var i = 0; i < regexes.length; i++) {
        var m = html.match(regexes[i]);
        if (m && m[1]) return m[1];
    }
    return "";
}

// 统一注入 UA/Referer 的 fetch 封装(opts.headers 可再叠加)
function lzFetch(ctx, ua, referer, url, opts) {
    opts = opts || {};
    var headers = opts.headers || {};
    headers["User-Agent"] = ua;
    if (referer) headers["Referer"] = referer;
    opts.headers = headers;
    return ctx.fetch(url, opts);
}

// ---- ⓪ acw_sc__v2 JS 反爬挑战求解 ----
//
// 挑战页去混淆后的算法(2026-12-08 真实页面,终审复刻为纯字符串运算):
//     m = 固定置换表(40 项十六进制字面量)
//     p = 40 位十六进制密钥(以 javascript-obfuscator 的自定义字母表 base64
//         字面量藏在页面的字符串数组里,与若干无关字面量混排)
//     q[z] = arg1[m[z] - 1]        (新式 1 基:m[z]==x+0x1;旧式 0 基:m[z]==x)
//     v  = hex(q.join("")) 与 hex(p) 逐字节异或 → cookie acw_sc__v2=v
// 逐项都能从页面文本解析出来,不需要执行混淆脚本,更不需要浏览器。

var LZ_ACW_ALPHABET = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/=";
// 公开实现通用的密钥常量:页面解析不出密钥时的兜底(真实站点实测即此值)。
var LZ_ACW_KEY_FALLBACK = "3000176000856006061501533003690027800375";

// JS 反爬挑战页检测:var arg1='<hex>' 字面量;或页面带 acw_sc__v2 脚本却
// 没有任何 <title>(真实挑战页 = <html><script>…</script></html>)。真实内容页
// 两者皆无(2026-12-08 抓包),不会被误判。
function lzIsChallenge(html) {
    if (/var arg1=['"][0-9A-Fa-f]+['"]/.test(html)) return true;
    return html.indexOf("acw_sc__v2") !== -1 && !/<title[\s>]/i.test(html);
}

// 混淆器字符串数组用的 base64 解码(标准算法,仅字母表不同、顺序为小写→大写→数字)。
function lzObfDecode(s) {
    var n = "", r = 0, q = 0;
    for (var t = 0; t < s.length; t++) {
        var ch = s.charAt(t);
        var idx = LZ_ACW_ALPHABET.indexOf(ch);
        if (idx < 0 || ch === "=") continue;
        r = (q % 4) ? r * 64 + idx : idx;
        var emit = (q % 4) !== 0;
        q++;
        if (emit) n += String.fromCharCode(0xff & (r >> ((-2 * q) & 6)));
    }
    return n;
}

// 从挑战页的字符串数组里找出 40 位十六进制密钥;找不到返回 ""。
function lzChallengeKey(html) {
    var re = /'([^']*)'/g, m, dec;
    while ((m = re.exec(html)) !== null) {
        if (m[1].length < 20 || m[1].length > 200) continue;
        dec = lzObfDecode(m[1]);
        if (/^[0-9a-f]{40}$/i.test(dec)) return dec.toLowerCase();
    }
    return "";
}

// 求解挑战页,返回 acw_sc__v2 的值;页面要素不全时返回 ""。
// flip=false 按页面文本判定置换基(检出 "m[z]==x+0x1" 为 1 基,否则 0 基),
// flip=true 强制取另一种——首次求解未放行时换基再试一次。
function lzChallengeCookie(html, flip) {
    var am = html.match(/var arg1=['"]([0-9A-Fa-f]+)['"]/);
    var pm = html.match(/\[((?:0x[0-9a-fA-F]+,){8,}0x[0-9a-fA-F]+)\]/);
    if (!am || !pm || am[1].length !== 40) return "";
    var pos = pm[1].split(",");
    var oneBased = /\]\s*==\s*[\w$]+\s*\+\s*0x1\b/.test(html);
    if (flip) oneBased = !oneBased;
    var q = [];
    for (var z = 0; z < pos.length; z++) {
        var src = parseInt(pos[z], 16) - (oneBased ? 1 : 0);
        q.push((src >= 0 && src < 40) ? am[1].charAt(src) : "0");
    }
    var u = q.join("");
    var key = lzChallengeKey(html) || LZ_ACW_KEY_FALLBACK;
    var v = "";
    for (var i = 0; i + 1 < u.length && i + 1 < key.length; i += 2) {
        var a = (parseInt(u.slice(i, i + 2), 16) ^ parseInt(key.slice(i, i + 2), 16)).toString(16);
        if (a.length === 1) a = "0" + a;
        v += a;
    }
    return v;
}

// lzGet 取页并返回正文:命中挑战页则求解 cookie 写入 jar 后重试。
// 至多两次求解(两种置换基各试一次);仍未放行即显式报错——绝不把挑战页
// 当正文继续解析而静默返回空列表。
function lzGet(ctx, ua, referer, url, what) {
    var r = lzFetch(ctx, ua, referer, url);
    if (r.status !== 200) {
        throw new Error("lanzou-pan: " + what + " HTTP " + r.status + " (" + url + ")");
    }
    var html = r.text();
    var attempt = 0;
    while (lzIsChallenge(html) && attempt < 2) {
        var v = lzChallengeCookie(html, attempt === 1);
        if (!v) break;
        ctx.cookies.set("acw_sc__v2", v, { domain: lzHost(url), path: "/" });
        r = lzFetch(ctx, ua, referer, url);
        if (r.status !== 200) {
            throw new Error("lanzou-pan: " + what + " HTTP " + r.status + " (" + url + ")");
        }
        html = r.text();
        attempt++;
    }
    if (lzIsChallenge(html)) {
        throw new Error("lanzou-pan: " + what + " 的 JS 反爬挑战(arg1/acw_sc__v2)求解未通过(" +
            attempt + " 次重试),站点可能更换了挑战算法: " + url);
    }
    return html;
}

// ---- 单文件分享页 -> 一条 {url,name,size} ----
// fetchUrl = 实际取页地址(origin 可被 apiOrigin 设置覆盖);refererUrl = 分享页
// 原始地址,供签名子页/ajax 的 Referer。
function lzResolveFile(ctx, ua, origin, fetchUrl, refererUrl, pwd) {
    // ① 分享页(含挑战求解)
    var html = lzGet(ctx, ua, origin + "/", fetchUrl, "分享页");

    var name = lzTitle(html);
    // 大小捕获:真实页面为 <meta name="description" content="文件大小：273.8 K">
    // 与 <span class="p7">文件大小：</span>273.8 K<br> 两种形态。桥接标签必须
    // 有界({0,60}),无界 `[^>]*` 会被贪婪回缩啃进数字(实测 "12.3 M" 被捕成 "3")。
    var sizeStr = lzFirstMatch(html, [
        /文件大小[：:]\s*(?:<[^>]{0,60}>)?\s*([\d.,]+\s*[KMGTP]?i?B?)/i,
        /大小[：:]\s*(?:<[^>]{0,60}>)?\s*([\d.,]+\s*[KMGTP]?i?B?)/i,
        /n_filesize[^>]*>\s*([^<]{1,40})</i
    ]);
    var size = lzSizeBytes(sizeStr);

    // ② 签名页:新版在 iframe 子页(实测 <iframe class="ifr2" … src="/fn?…">);
    //    带密码/旧版分享签名直接在本页
    var signHtml = html;
    var im = html.match(/<iframe[^>]*\ssrc="\/([^"]+)"/i)
          || html.match(/<iframe[^>]*\ssrc='\/([^']+)'/i);
    if (im) {
        var signUrl = origin + "/" + im[1];
        signHtml = lzGet(ctx, ua, refererUrl, signUrl, "签名子页");
    }

    // ③ 提取签名 / websignkey(ajaxdata) / ajax 端点
    //    签名候选:wp_sign(新版签名子页) / skdklds(带密码分享) / 表单隐藏域。
    var sign = lzFirstMatch(signHtml, [
        /wp_sign\s*=\s*'([^']+)'/,
        /wp_sign\s*=\s*"([^"]+)"/,
        /skdklds\s*=\s*'([^']+)'/,
        /name="sign"[^>]*value="([^"]+)"/,
        /'sign'\s*:\s*'([^']+)'/
    ]);
    if (!sign) {
        throw new Error("lanzou-pan: 未能从页面提取签名(sign),站点可能改版: " + fetchUrl);
    }
    var websignkey = lzFirstMatch(signHtml, [
        /ajaxdata\s*=\s*'([^']+)'/,
        /ajaxdata\s*=\s*"([^"]+)"/,
        /websignkey\s*[:=]\s*['"]([^'"]+)['"]/
    ]);
    // ajax 端点:以签名页自己的 ajax url 声明为准(实测
    // `url : '/ajaxfiles.php?file=283749109',`;旧版为 ajaxm.php)。
    // 页面未声明时回退 /ajaxm.php?file=<分享页 fid>——绝不盲打无 file 参数的端点。
    var ajaxPath = lzFirstMatch(signHtml, [
        /url\s*:\s*['"]\/?((?:[A-Za-z0-9_]+\.php\?file=\d+))['"]/,
        /['"]\/((?:ajaxm|ajaxfiles)\.php\?file=\d+)['"]/
    ]);
    if (!ajaxPath) {
        var fid = lzFirstMatch(signHtml, [/file=(\d+)/]) || lzFirstMatch(html, [/var fid\s*=\s*(\d+)/]);
        if (fid) ajaxPath = "ajaxm.php?file=" + fid;
    }
    if (!ajaxPath) {
        throw new Error("lanzou-pan: 未能确定签名页的 ajax 端点(站点可能改版): " + fetchUrl);
    }
    var ajaxUrl = origin + "/" + ajaxPath;

    // ④ POST 换直链(请求形态取自真实签名页自己的 $.ajax data 声明)
    var body = "action=downprocess&websignkey=" + encodeURIComponent(websignkey)
          + "&signs=" + encodeURIComponent(websignkey)
          + "&sign=" + encodeURIComponent(sign)
          + "&websign=&kd=1&ves=1";
    if (pwd) body += "&p=" + encodeURIComponent(pwd);
    var resp = lzFetch(ctx, ua, refererUrl, ajaxUrl, {
        method: "POST",
        headers: {
            "Content-Type": "application/x-www-form-urlencoded",
            "Origin": origin,
            "X-Requested-With": "XMLHttpRequest"
        },
        body: body
    });
    if (resp.status !== 200) {
        throw new Error("lanzou-pan: ajax HTTP " + resp.status + " (" + ajaxUrl + ")");
    }
    var respText = resp.text();
    if (lzIsChallenge(respText)) {
        throw new Error("lanzou-pan: ajax 端点返回 JS 反爬挑战(会话 cookie 未被接受): " + ajaxUrl);
    }
    var d = null;
    try {
        d = resp.json();
    } catch (e) {
        d = null;
    }
    if (!d || d.zt !== 1) {
        var inf = (d && d.inf !== undefined) ? d.inf : "(无 inf)";
        throw new Error("lanzou-pan: ajax 返回失败 zt=" + (d ? d.zt : "?") + " inf=" + inf + " (" + fetchUrl + ")");
    }

    // ⑤ 直链拼接:dom + "/file/" + url;兼容 url 已带 /file/ 前缀或已是完整地址
    var dom = String(d.dom || "").replace(/\/+$/, "");
    var u = String(d.url || "");
    if (dom === "" && u.indexOf("http://") !== 0 && u.indexOf("https://") !== 0) {
        throw new Error("lanzou-pan: ajax 响应缺 dom/url 字段,无法拼直链 (" + fetchUrl + ")");
    }
    var direct;
    if (u.indexOf("http://") === 0 || u.indexOf("https://") === 0) {
        direct = u;
    } else if (u.indexOf("/file/") === 0) {
        direct = dom + u;
    } else {
        direct = dom + "/file/" + u;
    }
    if (!name && typeof d.inf === "string" && d.inf && d.inf !== "0") {
        name = d.inf;   // 旧版 inf 字段即文件名
    }

    console.log("lanzou-pan:", name || "(未知文件名)", "->", direct);
    return { url: direct, name: name, size: size };
}

// ---- 文件夹分享(/b 开头):HTML 逐个提取 /iXXXX 文件页链接再展开 ----
// 注:新版文件夹列表可能走 filemoreajax.php 动态加载(t/k 参数变量名逐页随机),
// 本版只支持服务端渲染/HTML 内嵌链接形态;纯动态形态报错说明。
function lzResolveFolder(ctx, ua, origin, fetchUrl, refererUrl, pwd) {
    var html = lzGet(ctx, ua, origin + "/", fetchUrl, "文件夹页");
    var re = /href="\/?(i[A-Za-z0-9]+)(\?[^"]*)?"/g;
    var seen = {}, codes = [], m;
    while ((m = re.exec(html)) !== null) {
        if (!seen[m[1]]) { seen[m[1]] = true; codes.push(m[1]); }
    }
    if (codes.length === 0) {
        throw new Error("lanzou-pan: 文件夹页未提取到文件链接" +
            "(新版可能走 filemoreajax.php 动态加载,本版未支持): " + fetchUrl);
    }
    console.log("lanzou-pan: folder", fetchUrl, "->", codes.length, "files");
    var files = [];
    for (var i = 0; i < codes.length; i++) {
        files.push(lzResolveFile(ctx, ua, origin, origin + "/" + codes[i], refererUrl, pwd));
    }
    return files;
}

// ---- onResolve 入口 ----
function onResolve(ctx) {
    var ua = (ctx.settings && ctx.settings.userAgent) || LANZOU_DEFAULT_UA;
    var pwd = (ctx.settings && ctx.settings.password) || "";
    var apiOrigin = (ctx.settings && ctx.settings.apiOrigin) || "";

    var pageUrl = ctx.req.url;
    var origin = apiOrigin || lzOrigin(pageUrl);
    if (origin === "") {
        throw new Error("lanzou-pan: 无法确定请求基址(origin),req.url=" + pageUrl);
    }
    // 取页地址 = origin + 分享页路径:apiOrigin 留空时 origin 即分享页自身
    // (fetchUrl === pageUrl);设置后页面/接口改走该基址(测试/镜像),Referer
    // 仍用分享页原始 URL。
    var pm = pageUrl.match(/^https?:\/\/[^\/]+(\/[\s\S]*)$/i);
    var fetchUrl = origin + (pm ? pm[1] : "/");

    // 分享码:取 URL 末段,i 开头 = 单文件,b 开头 = 文件夹,其余按单文件尝试
    var parts = pageUrl.split("/");
    var code = "";
    for (var i = parts.length - 1; i >= 2; i--) {
        if (parts[i] !== "") { code = parts[i]; break; }
    }
    if (code === "") {
        throw new Error("lanzou-pan: 分享链接缺少文件码: " + pageUrl);
    }
    code = code.split("?")[0].split("#")[0].replace(/\.html?$/i, "");

    var files;
    if (/^b[a-z0-9]+$/i.test(code)) {
        files = lzResolveFolder(ctx, ua, origin, fetchUrl, pageUrl, pwd);
    } else {
        files = [lzResolveFile(ctx, ua, origin, fetchUrl, pageUrl, pwd)];
    }
    for (var j = 0; j < files.length; j++) {
        ctx.res.files.push(files[j]);
    }
}
