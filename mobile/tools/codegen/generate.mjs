#!/usr/bin/env node
// XDownload mobile contract code generator (zero dependencies, Node.js built-ins only).
// Usage:
//   node mobile/tools/codegen/generate.mjs [--out <dir>]
//   node mobile/tools/codegen/generate.mjs --check [--out <dir>]
// Exit codes: 0 = generated/unchanged or check passed; 1 = generation/check failed; 2 = bad arguments.

import {
  existsSync,
  lstatSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  rmSync,
  rmdirSync,
  statSync,
  writeFileSync
} from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  GENERATOR_VERSION,
  buildContractModel,
  loadContractSources,
  sha256Hex
} from './lib/model.mjs';
import { emitKotlin } from './lib/emit-kotlin.mjs';
import { emitArkTs } from './lib/emit-arkts.mjs';
import { emitGeneratedMarkdown } from './lib/emit-markdown.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const mobileDir = resolve(here, '../..');
const contractsDir = join(mobileDir, 'contracts');
const defaultOutDirs = {
  v1: join(contractsDir, 'generated'),
  v2: join(contractsDir, 'v2', 'generated')
};

function printUsage() {
  console.log('usage: node mobile/tools/codegen/generate.mjs [--check] [--out <dir>] [--v2 | --contract v1|v2]');
}

function parseArgs(argv) {
  const options = { check: false, outDir: null, contract: 'v1', help: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--check') {
      options.check = true;
    } else if (arg === '--v2') {
      options.contract = 'v2';
    } else if (arg === '--contract' || arg.startsWith('--contract=')) {
      const value = arg === '--contract' ? argv[i + 1] : arg.slice('--contract='.length);
      if (!value || value.startsWith('--')) throw new Error('--contract requires v1 or v2');
      if (value !== 'v1' && value !== 'v2') throw new Error(`unknown contract profile: ${value}`);
      options.contract = value;
      if (arg === '--contract') i += 1;
    } else if (arg === '--out') {
      const value = argv[i + 1];
      if (!value || value.startsWith('--')) {
        throw new Error('--out requires a directory path');
      }
      options.outDir = resolve(process.cwd(), value);
      i += 1;
    } else if (arg.startsWith('--out=')) {
      const value = arg.slice('--out='.length);
      if (!value) throw new Error('--out requires a directory path');
      options.outDir = resolve(process.cwd(), value);
    } else if (arg === '--help' || arg === '-h') {
      options.help = true;
    } else {
      throw new Error(`unknown argument: ${arg}`);
    }
  }
  if (!options.outDir) options.outDir = defaultOutDirs[options.contract];
  return options;
}

function displayPath(path) {
  const rel = relative(process.cwd(), path).split(sep).join('/');
  return rel || '.';
}

function resolveInside(root, relPath) {
  const rootAbs = resolve(root);
  const target = resolve(rootAbs, relPath.split('/').join(sep));
  if (target !== rootAbs && !target.startsWith(`${rootAbs}${sep}`)) {
    throw new Error(`output path escapes target directory: ${relPath}`);
  }
  return target;
}

function walkFiles(root) {
  if (!existsSync(root)) return [];
  const rootAbs = resolve(root);
  const out = [];
  const visit = (dir) => {
    for (const name of readdirSync(dir).sort()) {
      const abs = join(dir, name);
      const st = lstatSync(abs);
      if (st.isDirectory()) visit(abs);
      else out.push(relative(rootAbs, abs).split(sep).join('/'));
    }
  };
  visit(rootAbs);
  return out.sort();
}

function firstDiffOffset(actual, expected) {
  const length = Math.min(actual.length, expected.length);
  for (let i = 0; i < length; i += 1) {
    if (actual[i] !== expected[i]) return i;
  }
  return length;
}

function pruneEmptyDirs(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue;
    const child = join(dir, entry.name);
    pruneEmptyDirs(child);
    if (readdirSync(child).length === 0) rmdirSync(child);
  }
}

function buildOutputs(contract) {
  const { schema, errorsDoc, sourceHashes, sourceInfo } = loadContractSources(contractsDir, contract);
  const model = buildContractModel(schema, errorsDoc, sourceInfo);
  const texts = {};
  for (const [rel, text] of emitKotlin(model, sourceHashes)) texts[rel] = text;
  for (const [rel, text] of emitArkTs(model, sourceHashes)) texts[rel] = text;
  texts['GENERATED.md'] = emitGeneratedMarkdown(model, sourceHashes, GENERATOR_VERSION, texts);
  return {
    model,
    sourceHashes,
    files: new Map(Object.entries(texts).map(([rel, text]) => [rel, Buffer.from(text, 'utf8')]))
  };
}

function checkOutput(outDir, files) {
  if (existsSync(outDir) && !statSync(outDir).isDirectory()) {
    throw new Error(`--out target is not a directory: ${outDir}`);
  }
  const issues = [];
  for (const [rel, expected] of files) {
    const abs = resolveInside(outDir, rel);
    if (!existsSync(abs) || !statSync(abs).isFile()) {
      console.error(`MISSING ${rel}`);
      issues.push('MISSING');
      continue;
    }
    const actual = readFileSync(abs);
    if (!actual.equals(expected)) {
      const offset = firstDiffOffset(actual, expected);
      console.error(`STALE ${rel} (actual=${actual.length}B expected=${expected.length}B firstDiff=${offset})`);
      issues.push('STALE');
    }
  }
  for (const rel of walkFiles(outDir)) {
    if (!files.has(rel)) {
      console.error(`EXTRA ${rel}`);
      issues.push('EXTRA');
    }
  }
  if (issues.length > 0) {
    console.error(`CODEGEN-CHECK FAIL count=${issues.length} out=${displayPath(outDir)}`);
    process.exitCode = 1;
    return;
  }
  console.log(`CODEGEN-CHECK PASS files=${files.size} out=${displayPath(outDir)}`);
}

function writeOutput(outDir, files) {
  if (existsSync(outDir) && !statSync(outDir).isDirectory()) {
    throw new Error(`--out target is not a directory: ${outDir}`);
  }
  const existing = walkFiles(outDir);
  const unrelated = existing.filter((rel) => !files.has(rel));
  if (existing.length > 0 && !existing.includes('GENERATED.md') && unrelated.length > 0) {
    throw new Error('--out target holds files outside the generated set; point it to an empty directory or an existing generated directory');
  }

  mkdirSync(outDir, { recursive: true });
  for (const rel of [...files.keys()].sort()) {
    const abs = resolveInside(outDir, rel);
    const expected = files.get(rel);
    mkdirSync(dirname(abs), { recursive: true });
    const same = existsSync(abs) && statSync(abs).isFile() && readFileSync(abs).equals(expected);
    if (same) {
      console.log(`UNCHANGED ${rel}`);
    } else {
      writeFileSync(abs, expected);
      console.log(`WROTE ${rel} sha256=${sha256Hex(expected)}`);
    }
  }
  for (const rel of existing) {
    if (files.has(rel)) continue;
    const abs = resolveInside(outDir, rel);
    rmSync(abs, { force: true });
    console.log(`REMOVED ${rel}`);
  }
  pruneEmptyDirs(outDir);
  console.log(`CODEGEN OK files=${files.size} out=${displayPath(outDir)}`);
}

function main() {
  let options;
  try {
    options = parseArgs(process.argv.slice(2));
  } catch (error) {
    console.error(`CODEGEN FAIL ${error.message}`);
    printUsage();
    process.exit(2);
  }
  if (options.help) {
    printUsage();
    process.exit(0);
  }

  try {
    const { files } = buildOutputs(options.contract);
    if (options.check) {
      checkOutput(options.outDir, files);
    } else {
      writeOutput(options.outDir, files);
    }
  } catch (error) {
    console.error(`CODEGEN FAIL ${error.message}`);
    process.exitCode = 1;
  }
}

main();
