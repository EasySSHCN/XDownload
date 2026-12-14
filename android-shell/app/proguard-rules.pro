# XDownload Android shell — R8 rules (release build type only; debug does not shrink).
# WebView JavaScript ↔ engine RPC bridge relies on reflection-free calls; nothing to keep yet.
# Keep Kotlin metadata off shrink reports for WebView client classes.
-keep class cn.xdownload.mobile.MainActivity { *; }
