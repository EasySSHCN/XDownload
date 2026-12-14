# 核实表回写：D-03/D-04/D-06 由 spike 留档证实（编译层），状态改「已落实」；同步 §1 统计
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$p = Join-Path $repo 'docs\方案逐条核实-20261213.md'
$enc = New-Object System.Text.UTF8Encoding($false)
$lines = [System.IO.File]::ReadAllLines($p, $enc)

$evidence = '`docs/r007-spike-evidence/`（13 文件）：`libhello.so` 3,378,424B sha256=F82A0D3B…、`llvm-readelf -d` NEEDED=[libc.so]、`llvm-nm -D` 导出 `XdHello`/`XdAdd`；命令与 exit 原文见 `build-libhello.log`/`build-libxdnapi.log`'
$evidence2 = '同上 evidence 目录：`verify-libhello.txt` 含 readelf/nm 全文；两次重编 size+sha256 一致'
$evidence3 = '`docs/r007-spike-evidence/libxdnapi.so` 13,320B sha256=C48B5F05…、NEEDED=[libc++_shared.so, libc.so]、`napi_*` 保持 UND；`probe-notes.txt` 记录 `-lace_napi` 与 `-l:libace_napi.z.so` 的差异'

$map = @{ 'D-03' = $evidence; 'D-04' = $evidence2; 'D-06' = $evidence3 }
$changed = 0
for ($i = 0; $i -lt $lines.Count; $i++) {
    foreach ($k in $map.Keys) {
        if ($lines[$i].StartsWith("| $k |")) {
            $parts = $lines[$i].Split('|')
            if ($parts.Count -ge 7 -and $parts[3].Trim() -eq '未落实') {
                $parts[3] = ' 已落实 '
                $parts[5] = ' ' + $map[$k] + ' '
                $lines[$i] = ($parts -join '|')
                $changed++
                Write-Output "UPDATED $k"
            }
        }
    }
}

# §1 统计：已落实 121→124，未落实 38→35
$text = ($lines -join "`r`n")
$text = $text.Replace('| **合计** | **212** | **121** | **53** | **38** |', '| **合计** | **212** | **124** | **53** | **35** |')
$note = '> **2026-12-13 21:35 更新：D-03/D-04/D-06 由 `docs/r007-spike-evidence/` 证实（编译层留档齐全，运行期仍 `UNVERIFIED(无设备)`），已落实 121→124、未落实 38→35（分母仍 212）。**'
if (-not $text.Contains('2026-12-13 21:35 更新')) {
    $anchor = '> **口径：所有比例均带分母（总条目 212）**'
    $text = $text.Replace($anchor, $note + "`r`n" + $anchor)
}
[System.IO.File]::WriteAllText($p, $text, $enc)
Write-Output "rows_changed=$changed"
$check = Get-Content $p -Encoding UTF8
($check | Select-String -Pattern '^\| \*\*合计\*\*').Line
($check | Select-String -Pattern '21:35 更新').Line
($check | Select-String -Pattern '^\| D-0(3|4|6) ').Line | ForEach-Object { $_.Substring(0, [Math]::Min(90, $_.Length)) }
