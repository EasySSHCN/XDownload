// pan-resolve-demo: 网盘解析扩展的最小骨架示例（不依赖真实网盘）。
// 演示三件事：
//   1) ctx.fetch 同步拉取「分享页」（同源测试页），正则提取直链 + 文件名；
//   2) 响应 Set-Cookie 自动回写扩展私有 jar，ctx.cookies.get 读登录态；
//   3) ctx.cookies.set 手动种 cookie（需 domain 才会随 fetch 自动携带），
//      再 fetch 同源端点验证服务端收到 Cookie 头。
// 真实网盘扩展（蓝奏云类）在此骨架上替换「分享页解析规则」即可，
// 生态路线见 docs/dev/R-20261207-010-实施报告.md。
function onResolve(ctx) {
    var base = (ctx.settings && ctx.settings.baseURL) || "https://pan-demo.local";
    var ua = (ctx.settings && ctx.settings.userAgent) || "XDownload-Ext/1.0";

    // ---- 1) GET 分享页 ----
    var share = ctx.req.url;
    console.log("pan-resolve: fetch share page", share);
    var page = ctx.fetch(share, { method: "GET", headers: { "User-Agent": ua } });
    if (page.status !== 200) {
        throw new Error("pan-resolve: share page HTTP " + page.status);
    }
    var html = page.text();

    // ---- 2) 正则提取直链 + 文件名，展开文件列表 ----
    // 测试页约定：<a class="dl" href="直链" data-name="文件名">…</a>
    var re = /<a class="dl" href="([^"]+)" data-name="([^"]+)">/g;
    var files = [];
    var m;
    while ((m = re.exec(html)) !== null) {
        var link = m[1];
        if (link.indexOf("http://") !== 0 && link.indexOf("https://") !== 0) {
            link = base.replace(/\/+$/, "") + link; // 相对路径补全
        }
        files.push({ url: link, name: m[2], size: 0 });
    }
    if (files.length === 0) {
        throw new Error("pan-resolve: no direct links found on share page");
    }

    // ---- 3) cookie 用法演示（同源，不依赖真实网盘）----
    // 3a) 登录端点 Set-Cookie -> 自动入 jar -> cookies.get 读取
    ctx.fetch(base + "/login");
    var token = ctx.cookies.get("pan_token");
    console.log("pan-resolve: pan_token =", token);

    // 3b) 手动种同源 cookie（domain 必填才会自动携带；省略 domain 仅 get 可见）
    var host = share.split("://")[1].split("/")[0];
    ctx.cookies.set("vip", "1", { domain: host, path: "/" });
    var vip = ctx.fetch(base + "/vip");
    console.log("pan-resolve: vip echo:", vip.text());

    // ---- 展开文件列表（onResolve 约定输出）----
    ctx.res.files = files;
}
