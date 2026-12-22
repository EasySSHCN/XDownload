# S5 CH-A 真机确认判据脚本（先写死后执行；只确认不试错）
# APK: mobile/android/build/p4-w13v2-s4/XDownload-Mobile-P4-w13v2-s4-debug.apk
# SHA256 E017CAE784CE36581E2C9124E363EB0DA86E53260D00FBB2F147B1B796703C9E
$ErrorActionPreference = 'Stop'
$ADB = "C:\Users\ZhenAn\AppData\Local\Android\Sdk\platform-tools\adb.exe"
$SER = "192.168.200.161:5555"
$PKG = "cn.xdownload.mobile.dev"
$DIR = "B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\mobile\docs\p4\s5-ch-a-20261221"
$LOG = Join-Path $DIR "run.log"
$APK = "B:\Users\ZhenAn\Documents\deepseek-harness\default-workspace\XDownload\mobile\android\build\p4-w13v2-s4\XDownload-Mobile-P4-w13v2-s4-debug.apk"

function Log($m) { $line = "[$(Get-Date -Format 'HH:mm:ss')] $m"; Add-Content -Path $LOG -Value $line; Write-Output $line }
function Shot($name) {
  $p = Join-Path $DIR "$name.png"
  & $ADB -s $SER exec-out screencap -p > $p
  $len = (Get-Item $p).Length
  if ($len -lt 20000) { Log "SHOT-ABNORMAL $name size=$len"; throw "screenshot abnormal" }
  Log "SHOT $name size=$len"
}
function Assert-FG {
  # 每次点击前断言前台包名（red line）
  $f = (& $ADB -s $SER shell dumpsys window | Select-String 'mCurrentFocus').Line
  Log "FOCUS $f"
  if ($f -notmatch [regex]::Escape($PKG)) { throw "FOCUS-MISMATCH: $f" }
}
function Tap($x, $y) { Assert-FG; & $ADB -s $SER shell input tap $x $y | Out-Null; Start-Sleep -Milliseconds 900 }

Log "WINDOW-START $(Get-Date -Format 'yyyy-MM-dd HH:mm')"

# ---- J1 安装 + 启动 ----
Log "J1-INSTALL-BEGIN"
& $ADB -s $SER install -r $APK 2>&1 | ForEach-Object { Log "INSTALL $_" }
& $ADB -s $SER shell pm list packages | Select-String xdownload | ForEach-Object { Log "PKG $_" }
& $ADB -s $SER shell am start -n "$PKG/cn.xdownload.mobile.MainActivity" 2>&1 | ForEach-Object { Log "AMSTART $_" }
Start-Sleep -Seconds 5
Assert-FG
Shot "j1-main"

# ---- J2 新建页：探查开关默认 ON + 探查动作 ----
Log "J2-BEGIN"
Shot "j2-before-open"
# 探查新建入口：先 dump ui 层级辅助定位（只读）
& $ADB -s $SER shell uiautomator dump /sdcard/j2.xml | Out-Null
& $ADB -s $SER pull /sdcard/j2.xml (Join-Path $DIR "j2-ui.xml") | Out-Null
Log "J2 ui dump saved"

# ---- J3 详情页 / connectionList / effectiveLimitBps（备用占位）----
# ---- J4 错误文案（构造不可达任务后截图）----
# ---- J5 收尾 ----
Log "SCRIPT-SECTION-END"
