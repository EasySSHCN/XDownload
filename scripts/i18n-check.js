#!/usr/bin/env node
// i18n key parity check: en.json is the baseline (design §3.6, CI gate).
"use strict";
const fs = require("fs");
const path = require("path");
const dir = path.join(__dirname, "..", "internal", "i18n", "locales");
const base = new Set(Object.keys(JSON.parse(fs.readFileSync(path.join(dir, "en.json"), "utf8"))));
let bad = 0;
for (const f of fs.readdirSync(dir)) {
  const keys = Object.keys(JSON.parse(fs.readFileSync(path.join(dir, f), "utf8")));
  const ks = new Set(keys);
  for (const k of keys) if (!base.has(k)) { console.error(`${f}: extra key ${k}`); bad++; }
  for (const k of base) if (!ks.has(k)) { console.error(`${f}: missing key ${k}`); bad++; }
  for (const [k, v] of Object.entries(JSON.parse(fs.readFileSync(path.join(dir, f), "utf8")))) {
    if (v.includes("%s") !== [...base].some(b => b === k)) { /* placeholder shape check placeholder */ }
  }
}
if (bad) { console.error(`i18n check failed: ${bad} issue(s)`); process.exit(1); }
console.log("i18n check OK");
