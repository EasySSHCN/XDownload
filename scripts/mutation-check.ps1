# mutation-check.ps1 —— 判据判别力抽验（变异测试）脚本化
#
# 目的：把 2026-12-13 复审时人工做的 7 处「改坏判据 → 相关测试必须变红 → 恢复」
# 抽验固化为可重复执行、可被闸门读取的机读脚本。
#
# 铁律（本脚本的全部改动都发生在临时副本仓库里，仓库工作树零改动）：
#   1) 绝不做 git stash / git checkout —— 本仓库同时有其他会话在工作树上改文件；
#   2) 绝不在仓库工作树上跑变异 —— 变异只写 %TEMP% 下的副本；
#   3) 每条变异跑完立刻恢复并校验 sha256，恢复不上就直接 ERROR 中止；
#   4) 不按进程名 kill、不联网。
#
# 退出码：0 = 全部 KILLED；1 = 有 SURVIVED；2 = 有 ERROR（锚点缺失/编译失败/超时/自检失败）

[CmdletBinding()]
param(
    # 待变异的 Go 文件（仓库内相对路径或绝对路径）
    [string]$Target,
    # 被测 go 包（缺省由 Target 所在目录推导）
    [string]$TestPkg,
    # -run 正则（可选，限定用例）
    [string]$TestRun,
    # 只跑某条内置变异（按 name 精确匹配）
    [string]$Only,
    # 保留临时副本与每条变异的证据
    [switch]$KeepArtifacts,
    # 单次 go test 的 -timeout（秒）
    [int]$TimeoutSec = 300,
    # 自检：对一条「锚点故意不存在」的无效变异跑一遍，必须 ERROR 且 exit 2
    [switch]$SelfTest
)

$ErrorActionPreference = 'Stop'
# 与项目构建口径一致：纯 Go 静态二进制，不依赖 CGO
$env:CGO_ENABLED = '0'

# -SelfTest 可单独运行：未给 -Target 时取一个默认目标（仅覆盖自测路径）。
if ($SelfTest -and -not $Target) { $Target = 'internal/core/persist/snapshot.go' }
if (-not $Target) { Write-Output 'MUTATION-RESULT=FAIL reason=missing-target'; exit 2 }

$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (-not (Test-Path -LiteralPath (Join-Path $RepoRoot 'go.mod'))) {
    Write-Output "MUTATION-SETUP=ERROR reason=go.mod-not-found repo=$RepoRoot"
    exit 2
}

# ---------------------------------------------------------------- 目标与包推导
function Resolve-RepoRel([string]$p) {
    $full = if ([System.IO.Path]::IsPathRooted($p)) { [System.IO.Path]::GetFullPath($p) } else { [System.IO.Path]::GetFullPath((Join-Path $RepoRoot $p)) }
    if (-not $full.StartsWith($RepoRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
        throw "Target 不在仓库内：$full"
    }
    return ($full.Substring($RepoRoot.Length).TrimStart('\', '/') -replace '\\', '/')
}

try {
    $TargetRel = Resolve-RepoRel $Target
} catch {
    Write-Output "MUTATION-SETUP=ERROR reason=$($_.Exception.Message)"
    exit 2
}
if (-not (Test-Path -LiteralPath (Join-Path $RepoRoot $TargetRel))) {
    Write-Output "MUTATION-SETUP=ERROR reason=target-not-found target=$TargetRel"
    exit 2
}
if ($TargetRel -notmatch '\.go$') {
    Write-Output "MUTATION-SETUP=ERROR reason=target-not-go target=$TargetRel"
    exit 2
}

$TargetDir = if ($TargetRel.Contains('/')) { $TargetRel.Substring(0, $TargetRel.LastIndexOf('/')) } else { '' }
if (-not $TestPkg) {
    $TestPkg = if ($TargetDir) { './' + $TargetDir + '/' } else { './' }
}

# ---------------------------------------------------------------- 内置变异清单
# 每条 = 一处「语义保持的破坏」：只改小一个判据，不是乱改；expect = 预期抓到它的用例。
$nl = "`n"
function L([string[]]$lines) { return ($lines -join $nl) }

$Mutations = @(
    [pscustomobject]@{
        name   = 'cmp-flip'
        cat    = '比较符翻转 > → >='
        file   = 'internal/core/persist/snapshot.go'
        pkg    = './internal/core/persist/'
        old    = 'if ver > SnapshotSchemaVersion {'
        new    = 'if ver >= SnapshotSchemaVersion {'
        expect = 'persist: TestCorruptPrimaryFallsBackToBackup / TestSnapshotWithBOMStillLoads（当前版本 v2 会被误判成"版本过高"而拒绝加载）'
    }
    [pscustomobject]@{
        name   = 'guard-drop'
        cat    = '删除守卫体（改成空块）'
        file   = 'internal/core/metalink/guard.go'
        pkg    = './internal/core/metalink/'
        old    = L @(
            "`t`tif role != RoleDownload {",
            "`t`t`treturn blocked(ErrURLScheme, ReasonFTPManifest, `"`")",
            "`t`t}"
        )
        new    = L @(
            "`t`tif role != RoleDownload {",
            "`t`t`t// MUTANT: guard body dropped",
            "`t`t}"
        )
        expect = 'metalink: TestCheckURLFTPRoleSplit（ftp 出现在清单获取位不再被拒）'
    }
    [pscustomobject]@{
        name   = 'bool-invert'
        cat    = '条件取反 !x → x'
        file   = 'internal/core/metalink/guard.go'
        pkg    = './internal/core/metalink/'
        old    = "`t`tif !ok {"
        new    = "`t`tif ok {"
        expect = 'metalink: TestCheckURLDeformedPrivateIPv4（变形私网地址 2130706433 / 0x7f000001 不再被识别）'
    }
    [pscustomobject]@{
        name   = 'nil-return'
        cat    = '返回值改零值 return rows → return nil'
        file   = 'internal/core/persist/snapshot.go'
        pkg    = './internal/core/persist/'
        old    = "`t`treturn rows, 1, nil"
        new    = "`t`treturn nil, 1, nil"
        expect = 'persist: TestLegacyArrayMigratesToVersioned（v1 裸数组迁移后任务全丢）'
    }
    [pscustomobject]@{
        name   = 'bound-off-by-one'
        cat    = '阈值常量偏一 N → N+1'
        file   = 'internal/core/persist/snapshot.go'
        pkg    = './internal/core/persist/'
        old    = 'backupKeep = 3'
        new    = 'backupKeep = 4'
        expect = 'persist: TestBackupsBounded（备份份数越界，bak4 出现）'
    }
    [pscustomobject]@{
        name   = 'early-return'
        cat    = '函数首行插入 if true { return }（返回零值）'
        file   = 'internal/core/persist/snapshot.go'
        pkg    = './internal/core/persist/'
        old    = 'func (s *Store) rotateBackups() {'
        new    = L @(
            'func (s *Store) rotateBackups() {',
            "`tif true {",
            "`t`treturn",
            "`t}"
        )
        expect = 'persist: TestCorruptPrimaryFallsBackToBackup（不再轮换出 bak1，主文件损坏后无法回退）'
    }
)

$Selected = $Mutations
if ($SelfTest) {
    $Selected = @([pscustomobject]@{
            name   = 'selftest-missing-anchor'
            cat    = '自检：锚点故意不存在'
            file   = $TargetRel
            pkg    = $TestPkg
            old    = '// MUTATION-SELFTEST-ANCHOR-DOES-NOT-EXIST'
            new    = '// MUTATION-SELFTEST-ANCHOR'
            expect = '锚点找不到 → 必须 ERROR（证明"没改到"不会被当成 KILLED）'
        })
}
if ($Only) {
    $Selected = @($Selected | Where-Object { $_.name -eq $Only })
    if ($Selected.Count -eq 0) {
        Write-Output "MUTATION-SETUP=ERROR reason=only-not-matched only=$Only"
        exit 2
    }
}

# ---------------------------------------------------------------- 临时副本仓库
# 选型：Copy-Item 出「无 .git 的干净副本」，不用 git worktree。
# 理由：① worktree 只包含 HEAD 已提交内容，会漏掉本仓库其他会话尚未提交的改动，
#        测出来的就不是工作树真实代码；② worktree 会写 .git/worktrees 与索引，
#        他人正在提交/切分支时有锁与残留风险；③ 副本彻底隔离，删除即还原。
$stamp = (Get-Date).ToUniversalTime().ToString('yyyyMMdd-HHmmss')
$TempRoot = Join-Path ([System.IO.Path]::GetTempPath()) ("xdl-mutation-$stamp-$PID")
$AllowPrefix = @('internal/', 'cmd/', 'examples/', 'web/', 'assets/')

function Copy-RepoSnapshot {
    param([string]$Dest)
    New-Item -ItemType Directory -Path $Dest -Force | Out-Null
    $rel = @()
    $rel += & git -C $RepoRoot -c core.quotepath=false ls-files
    $rel += & git -C $RepoRoot -c core.quotepath=false ls-files -o --exclude-standard
    $copied = 0
    foreach ($r in ($rel | Sort-Object -Unique)) {
        if (-not $r) { continue }
        $keep = ($r -notmatch '/') -or ($AllowPrefix | Where-Object { $r.StartsWith($_, [System.StringComparison]::OrdinalIgnoreCase) })
        if (-not $keep) { continue }
        $src = Join-Path $RepoRoot ($r -replace '/', '\')
        if (-not (Test-Path -LiteralPath $src -PathType Leaf)) { continue }
        $dst = Join-Path $Dest ($r -replace '/', '\')
        $dstDir = Split-Path $dst -Parent
        if (-not (Test-Path -LiteralPath $dstDir)) { New-Item -ItemType Directory -Path $dstDir -Force | Out-Null }
        Copy-Item -LiteralPath $src -Destination $dst -Force
        $copied++
    }
    return $copied
}

function Get-Sha256([string]$p) { return (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash }

# ---------------------------------------------------------------- 判定
function Invoke-Go([string[]]$goArgs) {
    $lines = & go @goArgs 2>&1 | ForEach-Object { "$_" }
    $code = $LASTEXITCODE
    return [pscustomobject]@{ code = $code; out = ($lines -join $nl) }
}

function Test-BuildError([string]$out) {
    # 编译/校验失败 ≠ 测试变红：不能算 KILLED
    if ($out -match '(?m)^# ' -and $out -match '(?m)^[^\r\n]*\.go:\d+:\d+: ') { return $true }
    if ($out -match '\[build failed\]') { return $true }
    if ($out -match '(?m)^vet: ') { return $true }
    return $false
}

Write-Output "MUTATION-TARGET=$TargetRel pkg=$TestPkg run=$(if ($TestRun) { $TestRun } else { '(all)' }) timeout=${TimeoutSec}s total=$($Selected.Count)"
Write-Output "MUTATION-TEMP=$TempRoot"

$copiedCount = 0
try {
    $copiedCount = Copy-RepoSnapshot -Dest $TempRoot
} catch {
    Write-Output "MUTATION-SETUP=ERROR reason=copy-failed detail=$($_.Exception.Message)"
    exit 2
}
Write-Output "MUTATION-FIXTURE=OK files=$copiedCount mode=copy-no-git"

$backupDir = Join-Path $TempRoot '.mutation-backup'
New-Item -ItemType Directory -Path $backupDir -Force | Out-Null

$results = @()
try {
    foreach ($m in $Selected) {
        $rel = $m.file
        # 每条变异自带被测包（跨包清单需要）；用户显式给 -TestPkg 时以其为准
        $effPkg = if ($PSBoundParameters.ContainsKey('TestPkg')) { $TestPkg } else { $m.pkg }
        if (-not $effPkg) { $effPkg = $TestPkg }
        $copyFile = Join-Path $TempRoot ($rel -replace '/', '\')
        $status = 'ERROR'
        $detail = ''

        if (-not (Test-Path -LiteralPath $copyFile)) {
            $detail = "副本中找不到文件 $rel"
        } else {
            $saver = Join-Path $backupDir (($rel -replace '/', '_'))
            $origSha = Get-Sha256 $copyFile
            Copy-Item -LiteralPath $copyFile -Destination $saver -Force

            # ① 变异：读 → 归一化行尾 → 锚点必须命中且唯一 → 写回
            $text = [System.IO.File]::ReadAllText($copyFile).Replace("`r`n", "`n")
            $anchor = $m.old.Replace("`r`n", "`n")
            $repl = $m.new.Replace("`r`n", "`n")
            $hits = ([regex]::Matches($text, [regex]::Escape($anchor))).Count
            if ($hits -ne 1) {
                $status = 'ERROR'
                $detail = "锚点不唯一/不存在（命中 $hits 次）：$($anchor.Split($nl)[0])"
            } else {
                $mutated = $text.Replace($anchor, $repl)
                $utf8 = New-Object System.Text.UTF8Encoding($false)
                [System.IO.File]::WriteAllText($copyFile, $mutated, $utf8)

                # ② 编译前置检查：编不过 = 变异无效，直接 ERROR，不跑测试
                $build = Invoke-Go @('-C', $TempRoot, 'build', $effPkg)
                if ($build.code -ne 0) {
                    $status = 'ERROR'
                    $detail = "编译失败(exit=$($build.code))：$((($build.out -split $nl) | Where-Object { $_ } | Select-Object -First 2) -join ' / ')"
                } else {
                    # ③ 跑测试
                    $goArgs = @('-C', $TempRoot, 'test', $effPkg, '-count=1', '-timeout', "${TimeoutSec}s")
                    if ($TestRun) { $goArgs += @('-run', $TestRun) }
                    $t = Invoke-Go $goArgs
                    if ($t.code -eq 0) {
                        $status = 'SURVIVED'
                        $detail = '测试仍全绿 → 该判据无人守护'
                    } elseif ($t.out -match 'test timed out|panic: test timed out') {
                        $status = 'ERROR'
                        $detail = "测试超时(>${TimeoutSec}s)"
                    } elseif (Test-BuildError $t.out) {
                        $status = 'ERROR'
                        $detail = '测试侧编译/vet 失败'
                    } else {
                        $status = 'KILLED'
                        $fails = (($t.out -split $nl) | Where-Object { $_ -match '^\s*--- FAIL' } | Select-Object -First 3) -join ' ; '
                        $detail = if ($fails) { "exit=$($t.code) $fails" } else { "exit=$($t.code)" }
                    }
                }

                # ④ 恢复并校验
                Copy-Item -LiteralPath $saver -Destination $copyFile -Force
                if ((Get-Sha256 $copyFile) -ne $origSha) {
                    $status = 'ERROR'
                    $detail = '恢复后 sha256 与原文件不一致（已中止，避免污染后续用例）'
                }
            }
        }

        Write-Output "MUTATION $($m.name)=$status"
        Write-Output "  # 类别=$($m.cat) 文件=$rel 包=$effPkg"
        Write-Output "  # 预期抓到=$($m.expect)"
        $color = if ($status -eq 'KILLED') { 'OK  ' } else { '!!  ' }
        Write-Output "  # $color$detail"
        $results += [pscustomobject]@{ name = $m.name; cat = $m.cat; status = $status; detail = $detail }

        if ($status -eq 'ERROR' -and $detail -like '恢复后 sha256*') { break }
    }
} finally {
    if ($KeepArtifacts) {
        Write-Output "MUTATION-ARTIFACTS=$TempRoot"
    } else {
        try {
            Remove-Item -LiteralPath $TempRoot -Recurse -Force
            if (Test-Path -LiteralPath $TempRoot) { Write-Output "MUTATION-CLEANUP=FAIL path=$TempRoot" }
            else { Write-Output "MUTATION-CLEANUP=OK removed=$TempRoot" }
        } catch {
            Write-Output "MUTATION-CLEANUP=FAIL reason=$($_.Exception.Message)"
        }
    }
}

# ---------------------------------------------------------------- 终局
$total = $results.Count
$killed = @($results | Where-Object { $_.status -eq 'KILLED' }).Count
$survived = @($results | Where-Object { $_.status -eq 'SURVIVED' }).Count
$errors = @($results | Where-Object { $_.status -eq 'ERROR' }).Count

if ($SelfTest) {
    $ok = ($total -eq 1 -and $errors -eq 1)
    Write-Output "SELFTEST=$(if ($ok) { 'OK' } else { 'FAIL' }) expect=ERROR got=$($results[0].status)"
}

if ($errors -gt 0) {
    Write-Output "MUTATION-RESULT=ERROR $killed/$total survived=$survived error=$errors"
    exit 2
}
if ($survived -gt 0) {
    Write-Output "MUTATION-RESULT=SURVIVED $killed/$total survived=$survived error=0"
    exit 1
}
Write-Output "MUTATION-RESULT=KILLED $killed/$total"
exit 0
