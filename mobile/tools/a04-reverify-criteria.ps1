# A-04 复验判据脚本（窗口外写死；窗内只执行）
# 用途：mobile/docs/p2/a04-reverify-window-plan-20261222.md §3。零外发网络；只用 adb -s SERIAL。
# SelfTest：.\a04-reverify-criteria.ps1 -SelfTest 验证判分与 JSON schema（离线桩）。
param(
    [string]$Serial = "",
    [switch]$SelfTest,
    [string]$OutDir = "mobile\docs\p2\evidence\a04-reverify"
)
$ErrorActionPreference = 'Stop'
$ScriptSha = "" # SelfTest 时由代码自记（Get-FileHash 本文件）

function Get-ScriptSha {
    $h = Get-FileHash -Algorithm SHA256 -Path $PSCommandPath
    return $h.Hash
}

# 判分模型（离线可测）：每个子项输入 = 原始证据字段 -> pass/fail/not_run(reason)
function Test-A04Criteria {
    param([hashtable]$Probe)
    $results = [ordered]@{}
    $api = [int]$Probe['api_level']

    # A04-1 MediaStore 差异：需要插入/发布/同名三证
    $r1 = if ($Probe.ContainsKey('mediastore_insert_ok') -and $Probe.ContainsKey('is_pending_zero') -and $Probe.ContainsKey('same_name_seq')) {
        if ($Probe['mediastore_insert_ok'] -and $Probe['is_pending_zero'] -and $Probe['same_name_seq']) { 'PASS' } else { 'FAIL' }
    } else { "not_run(missing_probe)" }
    $results['A04-1-mediastore'] = $r1

    # A04-2 API35 dataSync 6h/24h + onTimeout：仅 API>=35 可判
    $r2 = if ($api -ge 35) {
        if ($Probe.ContainsKey('on_timeout_seen')) { if ($Probe['on_timeout_seen']) { 'PASS' } else { 'FAIL' } }
        else { 'not_run(no_longrun_evidence)' }
    } else { "not_run(api_level=$api<35)" }
    $results['A04-2-datasync-timeout'] = $r2

    # A04-3 开机/FGS 后台限制
    $r3 = if ($Probe.ContainsKey('boot_fgs_ok')) { if ($Probe['boot_fgs_ok']) { 'PASS' } else { 'FAIL' } } else { 'not_run(missing_probe)' }
    $results['A04-3-boot-fgs'] = $r3

    # A04-4 旧 URI 重启续写：resume result=ok 且 Range 起点>0
    $r4 = if ($Probe.ContainsKey('resume_ok') -and $Probe.ContainsKey('resume_range_start')) {
        if ($Probe['resume_ok'] -and ($Probe['resume_range_start'] -gt 0)) { 'PASS' } else { 'FAIL' }
    } else { 'not_run(missing_probe)' }
    $results['A04-4-old-uri-resume'] = $r4

    # A04-5 权限撤销：撤销后 openWrite 返回 -2
    $r5 = if ($Probe.ContainsKey('revoked_openwrite_code')) {
        if ($Probe['revoked_openwrite_code'] -eq -2) { 'PASS' } else { 'FAIL' }
    } else { 'not_run(missing_probe)' }
    $results['A04-5-permission-revoke'] = $r5

    return $results
}

if ($SelfTest) {
    $sha = Get-ScriptSha
    $cases = @(
        @{ name='all-pass'; api=35; p=@{api_level=35; mediastore_insert_ok=$true; is_pending_zero=$true; same_name_seq=$true; on_timeout_seen=$true; boot_fgs_ok=$true; resume_ok=$true; resume_range_start=652734; revoked_openwrite_code=-2}; want='exit0' },
        @{ name='api31-timeout-notrun'; api=31; p=@{api_level=31; mediastore_insert_ok=$true; is_pending_zero=$true; same_name_seq=$true; boot_fgs_ok=$true; resume_ok=$true; resume_range_start=1; revoked_openwrite_code=-2}; want='exit0' },
        @{ name='fail-perm-code'; api=31; p=@{api_level=31; mediastore_insert_ok=$true; is_pending_zero=$true; same_name_seq=$true; boot_fgs_ok=$true; resume_ok=$true; resume_range_start=1; revoked_openwrite_code=-1}; want='exit1' },
        @{ name='missing-probe-notrun'; api=31; p=@{api_level=31}; want='exit0' }
    )
    $okAll = $true
    foreach ($c in $cases) {
        $r = Test-A04Criteria -Probe $c.p
        $fail = @($r.Values | Where-Object { $_ -eq 'FAIL' })
        $exit = if ($fail.Count -gt 0) { 1 } else { 0 }
        $wantExit = if ($c.want -eq 'exit0') { 0 } else { 1 }
        $ok = ($exit -eq $wantExit)
        if (-not $ok) { $okAll = $false }
        Write-Output ("[SELFTEST] {0} exit={1} want={2} {3}" -f $c.name, $exit, $wantExit, $(if ($ok) {'OK'} else {'MISMATCH'}))
        if ($c.name -eq 'api31-timeout-notrun') {
            $expectNotRun = ($r['A04-2-datasync-timeout'] -like 'not_run*')
            if (-not $expectNotRun) { $okAll = $false; Write-Output '[SELFTEST] api31 A04-2 not_run MISMATCH' }
        }
    }
    Write-Output "SCRIPT_SHA256=$sha"
    if ($okAll) { Write-Output 'A04-SELFTEST=OK'; exit 0 } else { Write-Output 'A04-SELFTEST=FAIL'; exit 1 }
}

# ---- 窗内模式：对真机执行探针（本段在窗口内执行；未接设备时禁止运行）----
if ([string]::IsNullOrWhiteSpace($Serial)) { Write-Output 'A04: -Serial required for on-device run (or use -SelfTest)'; exit 2 }
Write-Output "A04 on-device run: serial=$Serial outDir=$OutDir (implement per execution sheet section 2; probe steps recorded into $OutDir)"
# 探针实现要点（窗内逐项落 JSON 后以 Test-A04Criteria 判分，退出码按 FAIL 计数）：
#   A04-1 am insert probe / A04-2 logcat onTimeout / A04-3 boot+bgstart / A04-4 resume probe / A04-5 revoke->openWrite -2
exit 2 # 占位：窗内执行分支由 LEAD 批窗后按执行单第 2 节实现后替换（本版先冻结判据与 SelfTest）
