#requires -Version 5.1
<#
.SYNOPSIS
  check-android-locale-sync.ps1 —— 校验 Android 壳「双繁中」资源的键集合与文本是否一致（P2-20261211）。

.DESCRIPTION
  用途：android-shell 的繁体中文文案存在两份资源目录——
    · android-shell/app/src/main/res/values-zh-rTW/strings.xml      （BCP-47 旧式 region 限定符）
    · android-shell/app/src/main/res/values-b+zh+Hant/strings.xml   （BCP-47 script 限定符，Android 7+ 首选）
  两者对 zh-Hant 设备同时生效（系统按资源匹配规则择一），任一侧漏改或改错就会出现
  「同一台设备换 ROM/换版本后文案不一致」的隐性缺陷，人工 review 很难发现，
  故用本脚本做机器校验：

    1) 键集合：<string name> 与 <plurals name>/<item quantity>（后者按 quantity 展开为
       `plurals:<name>[<quantity>]`）必须两侧完全一致，多一个/少一个都算差异。
    2) 文本：逐键比对 InnerText 原文（占位符 %1$s/%1$d、标点、繁简用字差异全部算差异；
       不做 trim/等价折叠，避免"看起来一样"放过真实改动）。

  结果：不一致 → 逐条列出差异（键、两边的值）并 exit 1；一致 → 打印 LOCALE-SYNC=PASS 并 exit 0。
  文件缺失同样 exit 1（资源目录被误删也属于不一致）。

.PARAMETER RepoRoot
  仓库根目录。默认取本脚本所在目录（scripts/）的上一级，即 XDownload 仓库根。

.EXAMPLE
  powershell -NoProfile -File scripts\check-android-locale-sync.ps1

.EXAMPLE
  powershell -NoProfile -File scripts\check-android-locale-sync.ps1 -RepoRoot B:\path\to\XDownload
#>
[CmdletBinding()]
param(
    [string]$RepoRoot
)

$ErrorActionPreference = 'Stop'

# 默认仓库根 = scripts/ 的上一级。放在函数体里算：Windows PowerShell 5.1 在 param 默认值阶段
# 尚未定义 $PSScriptRoot（`-File` 启动时会拿到空串，直接 Split-Path 就抛错）。
if ([string]::IsNullOrEmpty($RepoRoot)) {
    $RepoRoot = Split-Path -Parent $PSScriptRoot
}

$RelA = 'android-shell/app/src/main/res/values-zh-rTW/strings.xml'
$RelB = 'android-shell/app/src/main/res/values-b+zh+Hant/strings.xml'

function Resolve-RepoPath([string]$root, [string]$rel) {
    return (Join-Path $root ($rel -replace '/', [System.IO.Path]::DirectorySeparatorChar))
}

# 解析 strings.xml → 有序字典：键 = "string:<name>" / "plurals:<name>[<quantity>]"，值 = InnerText。
# 用 StreamReader(UTF8) 显式读取，避免默认编码把中文读成乱码（会伪造出一堆"文本不一致"）。
function Read-StringMap([string]$path) {
    $doc = New-Object System.Xml.XmlDocument
    $reader = New-Object System.IO.StreamReader($path, [System.Text.Encoding]::UTF8, $true)
    try {
        $doc.Load($reader)
    }
    finally {
        $reader.Dispose()
    }
    if ($null -eq $doc.resources) {
        throw "缺少 <resources> 根节点：$path"
    }
    $map = [ordered]@{}
    foreach ($node in $doc.resources.ChildNodes) {
        if ($node.NodeType -ne [System.Xml.XmlNodeType]::Element) { continue }
        # 用 LocalName 而不是 Name：XmlElement 上的 `name` 属性会被 XML 适配器用同名 attribute 遮住
        # （$node.Name 会返回 name="..." 的值），进而让 switch 判错分支。
        $tag = $node.LocalName
        $name = $node.GetAttribute('name')
        if ([string]::IsNullOrEmpty($name)) { continue }
        switch ($tag) {
            'string' { $map["string:$name"] = $node.InnerText }
            'plurals' {
                foreach ($item in $node.SelectNodes('item')) {
                    $qty = $item.GetAttribute('quantity')
                    $map["plurals:$name[$qty]"] = $item.InnerText
                }
            }
            default { $map["${tag}:$name"] = $node.InnerText }
        }
    }
    return $map
}

$pathA = Resolve-RepoPath $RepoRoot $RelA
$pathB = Resolve-RepoPath $RepoRoot $RelB

Write-Host "== check-android-locale-sync ==" -ForegroundColor Cyan
Write-Host "  A: $pathA"
Write-Host "  B: $pathB"

$missing = @()
foreach ($p in @($pathA, $pathB)) {
    if (-not (Test-Path -LiteralPath $p -PathType Leaf)) { $missing += $p }
}
if ($missing.Count -gt 0) {
    foreach ($p in $missing) { Write-Host "  [MISSING] $p" -ForegroundColor Red }
    Write-Host 'LOCALE-SYNC=FAIL (资源文件缺失)' -ForegroundColor Red
    exit 1
}

try {
    $mapA = Read-StringMap $pathA
    $mapB = Read-StringMap $pathB
}
catch {
    Write-Host "  [PARSE] $($_.Exception.Message)" -ForegroundColor Red
    Write-Host 'LOCALE-SYNC=FAIL (XML 解析失败)' -ForegroundColor Red
    exit 1
}

$keysA = @($mapA.Keys)
$keysB = @($mapB.Keys)
$onlyA = @($keysA | Where-Object { -not $mapB.Contains($_) })
$onlyB = @($keysB | Where-Object { -not $mapA.Contains($_) })
$common = @($keysA | Where-Object { $mapB.Contains($_) })
$textDiff = @($common | Where-Object { $mapA[$_] -cne $mapB[$_] })

$problems = $onlyA.Count + $onlyB.Count + $textDiff.Count

Write-Host ("  keys: A={0} B={1} common={2}" -f $keysA.Count, $keysB.Count, $common.Count)
Write-Host ("  only-in-A={0} only-in-B={1} text-mismatch={2}" -f $onlyA.Count, $onlyB.Count, $textDiff.Count)

if ($problems -eq 0) {
    Write-Host 'LOCALE-SYNC=PASS' -ForegroundColor Green
    exit 0
}

Write-Host ''
Write-Host '差异明细：' -ForegroundColor Yellow
foreach ($k in $onlyA) {
    Write-Host ("  [仅 A 有] {0} = {1}" -f $k, $mapA[$k]) -ForegroundColor Yellow
}
foreach ($k in $onlyB) {
    Write-Host ("  [仅 B 有] {0} = {1}" -f $k, $mapB[$k]) -ForegroundColor Yellow
}
foreach ($k in $textDiff) {
    Write-Host ("  [文本不同] {0}" -f $k) -ForegroundColor Yellow
    Write-Host ("      A: {0}" -f $mapA[$k])
    Write-Host ("      B: {0}" -f $mapB[$k])
}
Write-Host ''
Write-Host ("LOCALE-SYNC=FAIL ({0} 处差异)" -f $problems) -ForegroundColor Red
exit 1
