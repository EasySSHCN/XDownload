# mutation-check.ps1 说明（判据变异抽验）

把 2026-12-13 复审时人工做的「改坏判据 → 相关测试必须变红 → 恢复」抽验脚本化，输出机读标记供闸门读取。

## 用法
```powershell
scripts\mutation-check.ps1 -Target internal\core\persist\snapshot.go              # 全量 6 条
scripts\mutation-check.ps1 -Target internal\core\metalink\guard.go -Only bool-invert
scripts\mutation-check.ps1 -Target <file.go> -TestRun 'TestBackupsBounded' -TimeoutSec 120 -KeepArtifacts
scripts\mutation-check.ps1 -Target <file.go> -SelfTest                            # 必须 ERROR + exit 2
```

`-Target`（必填，仓库内 .go）`-TestPkg`（缺省按 Target 目录推导；显式给出会覆盖全部条目，跨包清单别给）
`-TestRun`（-run 正则）`-Only`（按 name 选一条）`-KeepArtifacts` `-TimeoutSec`（默认 300）

## 判定与退出码
测试非零退出 = `KILLED`（好）；仍 exit 0 = `SURVIVED`（判据没人守）；锚点缺失/编译失败/超时 = `ERROR`（不算 KILLED）。
exit 0 = 全部 KILLED；1 = 有 SURVIVED；2 = 有 ERROR。终局行 `MUTATION-RESULT=KILLED n/N` 供闸门 grep。

## 内置变异（6 类，锚点取自真实代码）
| name | 语义 | 文件 : 锚点 | 预期抓到 |
|---|---|---|---|
| cmp-flip | `>` → `>=` | persist/snapshot.go : `if ver > SnapshotSchemaVersion {` | TestCorruptPrimaryFallsBackToBackup / TestSnapshotWithBOMStillLoads |
| guard-drop | 删守卫体改空块 | metalink/guard.go : ftp-as-manifest 守卫 | TestCheckURLFTPRoleSplit |
| bool-invert | `if !ok` → `if ok` | metalink/guard.go : parseAtomsIP | TestCheckURLDeformedPrivateIPv4 |
| nil-return | `return rows, 1, nil` → `return nil, 1, nil` | persist/snapshot.go : decodeSnapshot | TestLegacyArrayMigratesToVersioned |
| bound-off-by-one | `backupKeep = 3` → `4` | persist/snapshot.go : const 块 | TestBackupsBounded |
| early-return | 首行插 `if true { return }` | persist/snapshot.go : rotateBackups | TestCorruptPrimaryFallsBackToBackup |

## 隔离方式（为什么不用 git worktree）

复制出无 .git 的临时副本（`%TEMP%\xdl-mutation-<utc>-<pid>`，只含 internal/ cmd/ examples/ web/ assets/ 与仓库根文件）：
worktree 只含 HEAD 内容，会漏掉其他会话未提交的改动（测的就不是工作树真实代码），且要写 `.git/worktrees` 有锁与残留风险。
变异只在副本上做，每条跑完立即恢复并校验 sha256，结束删副本 —— 仓库工作树零改动。

## 与 release.ps1 / CI 接入

- release.ps1 0/9 之前跑一次 `-Target internal\core\persist\snapshot.go`，要求 `MUTATION-RESULT=KILLED 6/6`，否则 `throw`（与 `EVIDENCE=OK` 同级硬门槛）。
- CI：单 job 执行同一命令并 grep 终局行；`-SelfTest` 作为脚本自身健康检查（exit 2 为通过）。
- 维护：新增判据后先 `-SelfTest` 验锚点，再全量跑；SURVIVED 要么补测试，要么从清单移除并在本文记理由。
