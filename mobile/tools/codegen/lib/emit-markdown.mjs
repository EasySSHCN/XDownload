// Deterministic GENERATED.md writer. It contains source hashes, output hashes,
// generator version, coverage tables and reproduction commands. No timestamps.

import { sha256Hex } from './model.mjs';

function code(value) {
  return `\`${value}\``;
}

function hashTable(rows) {
  const lines = ['| 文件 | SHA-256 |', '|---|---|'];
  for (const [name, hash] of rows) {
    lines.push(`| ${code(name)} | ${code(hash)} |`);
  }
  return lines.join('\n');
}

export function emitGeneratedMarkdown(model, sourceHashes, generatorVersion, outputTexts) {
  const sourceInfo = model.sourceInfo ?? {
    schemaFile: 'engine-api.schema.json',
    errorsFile: 'errors.json',
    schemaPath: 'mobile/contracts/engine-api.schema.json',
    errorsPath: 'mobile/contracts/errors.json'
  };
  const v2 = model.contractVersion === 2;
  const scopeLabel = v2 ? 'v2 全量' : 'P1 最小集';
  const cliFlag = v2 ? ' --v2' : '';
  const lines = [];
  lines.push('# XDownload Mobile Contracts · Generated Artifacts');
  lines.push('');
  lines.push(`> GENERATED — 勿手改，源：${sourceInfo.schemaFile} + ${sourceInfo.errorsFile}`);
  lines.push('');
  lines.push(`- 生成器：${code('mobile/tools/codegen/generate.mjs')} v${generatorVersion}`);
  lines.push(`- 契约版本：${model.contractVersion}`);
  lines.push('- 时间策略：生成物仅含固定版本号、源文件 SHA-256 与契约常量；同一输入复现逐字节一致结果。');
  lines.push('- 校验模式：`--check` 在内存中重新生成，并与目标目录逐文件逐字节比较；陈旧、缺失或多余文件均以退出码 1 结束并打印相对路径。');
  lines.push('');
  lines.push('## 源文件 SHA-256');
  lines.push('');
  lines.push(hashTable([
    [sourceInfo.schemaPath, sourceHashes[sourceInfo.schemaFile]],
    [sourceInfo.errorsPath, sourceHashes[sourceInfo.errorsFile]]
  ]));
  lines.push('');
  lines.push('## 生成物');
  lines.push('');
  const outputs = [...Object.keys(outputTexts)]
    .sort()
    .map((rel) => [rel, sha256Hex(Buffer.from(outputTexts[rel], 'utf8'))]);
  lines.push(hashTable(outputs));
  lines.push('');
  lines.push('- `kotlin/`（package `cn.xdownload.mobile.contract`，plain data class / enum / typealias，按用途拆分小文件）：`XdConstants.kt`（契约版本与方法/事件常量）、`XdAliases.kt`、`XdEnums.kt`、`XdModels.kt`（数据模型）。');
  lines.push('- `arkts/`（按用途拆分小文件）：`XdConstants.ets`（契约版本与方法/事件列表）、`XdEnums.ets`（枚举 + `errorRetryableDefault`）、`XdModels.ets`（别名 + interface）、`XdGuards.ets`（运行期类型守卫）。');
  lines.push('');
  lines.push('## 覆盖类型');
  lines.push('');
  lines.push(`### 枚举（${model.enums.length}）`);
  lines.push('');
  for (const entry of model.enums) {
    const extra = entry.name === 'ErrorCode' ? `（defaultRetryable 取自 ${sourceInfo.errorsFile}）` : '';
    lines.push(`- ${code(entry.name)}：${entry.values.length} 项${extra}`);
  }
  lines.push('');
  lines.push(`### 数据模型（${model.objects.length}）`);
  lines.push('');
  for (const entry of model.objects) {
    lines.push(`- ${code(entry.name)}（${entry.fields.length} 字段）`);
  }
  lines.push('');
  lines.push(`### 类型别名（${model.aliases.length}）`);
  lines.push('');
  for (const entry of model.aliases) {
    lines.push(`- ${code(entry.name)}`);
  }
  lines.push('');
  lines.push(`## 方法映射（${scopeLabel}）`);
  lines.push('');
  lines.push('| method | params 模型 | result 模型 |');
  lines.push('|---|---|---|');
  for (const method of model.methods) {
    lines.push(`| ${code(method.name)} | ${code(method.paramsType)} | ${code(method.resultType)} |`);
  }
  lines.push('');
  lines.push(`## 事件映射（${scopeLabel}）`);
  lines.push('');
  lines.push('| type | data 模型 |');
  lines.push('|---|---|');
  for (const event of model.events) {
    lines.push(`| ${code(event.name)} | ${code(event.dataType)} |`);
  }
  lines.push('');
  lines.push('## 复现与 CI');
  lines.push('');
  lines.push('```bash');
  lines.push('# 在 XDownload 仓库根执行');
  lines.push(`node mobile/tools/codegen/generate.mjs${cliFlag}`);
  lines.push(`node mobile/tools/codegen/generate.mjs${cliFlag} --check`);
  lines.push('```');
  lines.push('');
  lines.push('- 写入模式：重生成 Kotlin（4 文件）/ ArkTS（4 文件）/ 本文件，并清理输出目录内的陈旧生成物与空目录。');
  lines.push('- 检查模式：退出码 0 表示逐字节一致；退出码 1 表示存在差异。');
  lines.push(`- CI 用法：执行 \`node mobile/tools/codegen/generate.mjs${cliFlag} --check\`，未重生成即失败。`);
  lines.push('');
  if (v2) {
    lines.push('## v2 错误码（schema/errors 渲染）');
    lines.push('');
    lines.push(`以下 ${Object.keys(model.errorsDoc.codes ?? {}).length} 个错误码与 \`engine-api.v2.schema.json\` \`ErrorCode.enum\` 双向一致；retryable 为 \`${sourceInfo.errorsFile}\` 的默认值。`);
    lines.push('');
    lines.push('| code | retryable |');
    lines.push('|---|---|');
    for (const codeName of Object.keys(model.errorsDoc.codes ?? {}).sort()) {
      lines.push(`| ${code(codeName)} | ${code(String(model.errorsDoc.codes[codeName].retryable))} |`);
    }
    lines.push('');
    lines.push('## v2 范围');
    lines.push('');
    lines.push('v2 为硬切契约（信封 `v=2`，`contractVersion`/`minClientVersion=2`，C ABI 保持 1）：在 v1 方法集上追加 `task.selectFiles` / `task.update` / `task.reorder` / `url.probe`，`task.action` 追加 `retry`、`retrigger_publish`（S2b2 遗留项：BT/magnet 目录发布失败后重试发布，配套 `TaskDetail.publishRetryable`），`task.get` 返回 `TaskDetail`，并新增 `TaskDetail`/`FileEntry`/`PeerEntry`/`ConnectionEntry`/`SegmentEntry`/`TrackerEntry`/`ProbeResult`/`ChecksumStatus`/`TaskUpdatePatch` 等模型与 `E_CHECKSUM_MISMATCH` 错误码。v1 契约文件与 v1 生成物归档只读，保持零差异。');
  } else {
    lines.push('## P4 扩展');
    lines.push('');
    lines.push('P4 方法、事件、错误码与模型先在 schema 的 `$defs`（及 `methods` / `eventData`）登记，再运行生成器。当前生成范围为 P1 最小契约集；`task.get.include` 的 P4 枚举位与 `E_STORAGE_COMMIT` / `E_STORAGE_EXPORT` / `E_BAD_RESPONSE` 错误码已按 schema 生成，P4 方法本身仍待 P4 登记。');
  }
  lines.push('');
  return `${lines.join('\n').replace(/\n+$/, '')}\n`;
}
