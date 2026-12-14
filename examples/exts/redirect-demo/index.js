// redirect-demo: rewrites origin.example.com URLs onto a configurable
// mirror prefix during the resolve phase. Demonstrates the ctx shape
// (req/res/settings) and console.log routing to the host logger.
function onResolve(ctx) {
    var url = ctx.req.url;
    var mirror = "https://mirror.example.net";
    if (ctx.settings && ctx.settings.mirrorPrefix) {
        mirror = ctx.settings.mirrorPrefix;
    }
    var suffix = url.replace(/^https:\/\/origin\.example\.com\//, "");
    var rewritten = mirror.replace(/\/+$/, "") + "/" + suffix;
    console.log("redirect:", url, "->", rewritten);
    ctx.res.files = [
        {
            url: rewritten,
            name: suffix.split("/").pop() || "download.bin",
            size: 0
        }
    ];
}
