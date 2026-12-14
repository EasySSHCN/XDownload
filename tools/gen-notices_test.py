# -*- coding: utf-8 -*-
"""gen-notices.py 单元回归线（R-20261207-011 终审修订配套）。

运行：
    python tools/gen-notices_test.py            # 或 python -m unittest tools.gen-notices_test

覆盖（纯函数部分不访问网络、不依赖模块缓存）：
  - escape_string      与 Go module.EscapePath/EscapeVersion 同规则（精确模块目录匹配的前提）；
  - classify_license   六类许可 + 混合许可最早命中优先 + 不可识别即报错；
  - extract_copyright  Apache 条款句式/模板行不误命中；
  - read_license_strict 严格 UTF-8（仅容忍 BOM），GBK 字节即报错，行尾规范 LF；
  - render/parse_existing 渲染→解析回环、casefold 排序、完整性强校验；
  - read_existing      CRLF 检出形态按 LF 规范化比对（git autocrlf=true）。
集成部分（有 go 工具链才跑）：
  - 现行 THIRD-PARTY-NOTICES 清单内每个模块都能按转义规则在模块缓存中精确定位到目录。
"""
import importlib.util
import os
import shutil
import sys
import tempfile
import unittest
from pathlib import Path

HERE = os.path.dirname(os.path.abspath(__file__))


def _load():
    spec = importlib.util.spec_from_file_location(
        "gen_notices", os.path.join(HERE, "gen-notices.py"))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


gen = _load()

MIT = ("Copyright (c) 2012 Example Authors.\n\nPermission is hereby granted, free of charge, "
       "to any person obtaining a copy of this software and associated documentation files.")
ISC_SLASH = ("Permission to use, copy, modify, and/or distribute this software for any "
             "purpose with or without fee is hereby granted, provided that the above copyright "
             "notice and this permission notice appear in all copies.")
ISC_PLAIN = ("Permission to use, copy, modify, and distribute this software for any purpose "
             "with or without fee is hereby granted.")
APACHE = ("\n                                 Apache License\n"
          "                           Version 2.0, January 2004\n"
          "                        http://www.apache.org/licenses/\n")
MPL = "Mozilla Public License Version 2.0\n\n1. Definitions\n"
BSD3 = ("Redistribution and use in source and binary forms, with or without modification, "
        "are permitted provided that the following conditions are met:\n"
        "Neither the name of the copyright holder nor the names of its contributors may be "
        "used to endorse or promote products derived from this software.")
BSD2 = ("Redistribution and use in source and binary forms, with or without modification, "
        "are permitted provided that the following conditions are met:\n"
        "THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS \"AS IS\".")


class EscapeTest(unittest.TestCase):
    def test_matches_go_rule_uppercase_only(self):
        cases = {
            "github.com/RoaringBitmap/roaring/v2": "github.com/!roaring!bitmap/roaring/v2",
            "github.com/BurntSushi/toml": "github.com/!burnt!sushi/toml",
            "github.com/alecthomas/atomic": "github.com/alecthomas/atomic",
            # 仅大写转义：':' '+' 等字符 Go 原样保留，不得自创 hex 转义
            "example.com:9000/mod+v1.2.3": "example.com:9000/mod+v1.2.3",
            "golang.org/x/text": "golang.org/x/text",
            # 版本号同规则（EscapeVersion）
            "v1.0.0-RC1": "v1.0.0-!r!c1",
            "v2.1.4+incompatible": "v2.1.4+incompatible",
        }
        for src, want in cases.items():
            self.assertEqual(gen.escape_string(src), want, src)

    def test_targets_matrix_covers_release_platforms(self):
        self.assertIn(("windows", "amd64"), gen.CLOSURE_TARGETS)
        self.assertIn(("android", "arm64"), gen.CLOSURE_TARGETS)
        self.assertEqual(len(gen.CLOSURE_TARGETS), len(set(gen.CLOSURE_TARGETS)))


class ClassifyTest(unittest.TestCase):
    def test_six_classes(self):
        for text, want in ((MIT, "MIT"), (ISC_SLASH, "ISC"), (ISC_PLAIN, "ISC"),
                           (APACHE, "Apache-2.0"), (MPL, "MPL-2.0"),
                           (BSD3, "BSD-3-Clause"), (BSD2, "BSD-2-Clause")):
            self.assertEqual(gen.classify_license(text), want, text[:40])

    def test_mixed_license_earliest_hit_wins(self):
        self.assertEqual(gen.classify_license(MIT + "\n\n" + BSD3 + "\n\n" + APACHE), "MIT")
        self.assertEqual(gen.classify_license(APACHE + "\n\n" + BSD3 + "\n\n" + MIT), "Apache-2.0")
        self.assertEqual(gen.classify_license(BSD3 + "\n\n" + APACHE), "BSD-3-Clause")

    def test_unknown_fails_closed(self):
        with self.assertRaises(gen.GenError):
            gen.classify_license("This software may only be served with cheese.")


class CopyrightTest(unittest.TestCase):
    def test_real_lines(self):
        self.assertEqual(gen.extract_copyright("Copyright (c) 2024-2025 Example, LLC.\n" + APACHE),
                         "Copyright (c) 2024-2025 Example, LLC.")
        self.assertEqual(gen.extract_copyright("  Copyright 2016 The Foo Contributors.\n" + BSD2),
                         "Copyright 2016 The Foo Contributors.")
        self.assertEqual(gen.extract_copyright("Copyright © 2013 Bar\n" + MIT), "Copyright © 2013 Bar")

    def test_apache_template_and_clause_not_matched(self):
        appendix = APACHE + "\n   Copyright [yyyy] [name of copyright owner]\n\n   Licensed under the Apache License"
        self.assertEqual(gen.extract_copyright(appendix), "-")
        clause = ("   (c) You must retain, in the Source form of any Derivative Works that You distribute, "
                  "all copyright, patent, trademark, and attribution notices from the Source form of the Work")
        self.assertEqual(gen.extract_copyright(APACHE + "\n" + clause), "-")


class StrictReadTest(unittest.TestCase):
    def test_bom_and_newlines(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "LICENSE"
            p.write_bytes(b"\xef\xbb\xbfline1\r\nline2\rline3\n")
            self.assertEqual(gen.read_license_strict(p), "line1\nline2\nline3\n")

    def test_gbk_bytes_rejected(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "LICENSE"
            # GBK 编码的中文版权行：字节序列不是合法 UTF-8 → 必须报错而非回退 ANSI 解码
            p.write_bytes("版权所有 2013\n".encode("gbk"))
            with self.assertRaises(gen.GenError):
                gen.read_license_strict(p)


class RenderParseTest(unittest.TestCase):
    MODS = [
        gen.Module("github.com/rs/dnscache", "v0.0.0-1", "MIT", "Copyright (c) A", MIT, "LICENSE"),
        gen.Module("github.com/RoaringBitmap/roaring/v2", "v2.16.0", "Apache-2.0", "-", APACHE, "LICENSE"),
        gen.Module("golang.org/x/text", "v0.42.0", "BSD-3-Clause", "Copyright 2009 The Go Authors.", BSD3, "LICENSE"),
    ]

    def test_render_is_deterministic_and_casefold_sorted(self):
        a, b = gen.render(self.MODS), gen.render(list(reversed(self.MODS)))
        self.assertEqual(a, b)
        self.assertLess(a.index("== github.com/RoaringBitmap/roaring/v2"),
                        a.index("== github.com/rs/dnscache"))
        self.assertIn("Apache-2.0 x1, BSD-3-Clause x1, MIT x1", a)
        self.assertTrue(a.endswith("=" * 100 + "\n"))
        self.assertNotIn("\r", a)

    def test_roundtrip_and_header_claims(self):
        text = gen.render(self.MODS)
        inventory, sections = gen.parse_existing(text)
        # MODS 故意乱序传入：渲染层按 casefold 收敛排序（github < golang）
        self.assertEqual([p for p, _, _ in inventory], [
            "github.com/RoaringBitmap/roaring/v2", "github.com/rs/dnscache", "golang.org/x/text"])
        self.assertEqual(sections["golang.org/x/text"][0], "BSD-3-Clause")
        self.assertEqual(sections["github.com/rs/dnscache"][2].rstrip("\n"), MIT.rstrip("\n"))
        # 口径自述：不读源文件头（'-' 版权行措辞不得声称扫过 source headers）
        self.assertNotIn("or source headers", text)
        self.assertIn("does not read", text)

    def test_truncated_document_fails(self):
        text = gen.render(self.MODS)
        # 掐掉末尾终止分隔线：最后一节无终止线 → 完整性强校验必须报错
        with self.assertRaises(gen.GenError):
            gen.parse_existing(text[:text.rfind(gen.RULE)])
        # 掐到只剩最后一节正文（inventory 与节不符）→ 同样报错
        with self.assertRaises(gen.GenError):
            gen.parse_existing(text[: text.rfind(gen.RULE) - len(gen.RULE) * 2])


class ReadExistingTest(unittest.TestCase):
    def test_crlf_is_normalized_for_comparison(self):
        content = gen.render(RenderParseTest.MODS)
        with tempfile.TemporaryDirectory() as d:
            lf, crlf = Path(d) / "lf", Path(d) / "crlf"
            lf.write_bytes(content.encode("utf-8"))
            crlf.write_bytes(content.replace("\n", "\r\n").encode("utf-8"))
            self.assertEqual(gen.read_existing(lf)[0], content)
            self.assertEqual(gen.read_existing(crlf)[0], content)
            self.assertNotEqual(gen.read_existing(crlf)[1], content.encode("utf-8"))

    def test_mojibake_does_not_compare_equal(self):
        content = gen.render([gen.Module("a.b/c", "v1", "MIT", "Copyright © 2013 X", MIT, "LICENSE")])
        with tempfile.TemporaryDirectory() as d:
            bad = Path(d) / "bad"
            bad.write_bytes(content.encode("gbk", errors="replace"))
            self.assertNotEqual(gen.read_existing(bad)[0], content)


@unittest.skipUnless(shutil.which("go"), "需要 go 工具链")
class InventoryCacheIntegrationTest(unittest.TestCase):
    def test_every_inventory_module_resolves_exactly_in_module_cache(self):
        repo = Path(HERE).resolve().parent
        modcache = Path(gen.run_go(repo, ["env", "GOMODCACHE"]).strip())
        inventory, _ = gen.parse_existing((repo / gen.OUTPUT_NAME).read_bytes().decode("utf-8"))
        self.assertGreaterEqual(len(inventory), 80)
        missing = [f"{p}@{v}" for p, v, _ in inventory
                   if not (modcache / (gen.escape_string(p) + "@" + gen.escape_string(v))).is_dir()]
        self.assertEqual(missing, [])


if __name__ == "__main__":
    sys.exit(unittest.main(verbosity=2))
