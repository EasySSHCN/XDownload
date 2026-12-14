// Package lanzoupan hosts the integration tests for the lanzou-pan example
// extension (examples/exts/lanzou-pan): a httptest-backed mock of the real
// lanzou share flow as captured on 2026-12-08 (acw_sc__v2 JS challenge ->
// share page -> iframe sign page -> /ajaxfiles.php POST -> dom/file direct
// link), the legacy challenge-free/ajaxm.php form, folder expansion,
// password shares, failure propagation, and a real-site smoke probe gated by
// LANZOU_SMOKE_URL. The challenge gate validates cookies against an
// independent Go reference implementation (acwReference) pinned to two
// real (arg1 -> cookie) pairs, and testdata/acw_challenge_real.html is a
// captured genuine WAF challenge page used as a golden parse sample. The
// package body is a doc stub so `go build ./...` sees a well-formed package;
// the extension itself is manifest.json + index.js, loaded by
// internal/ext.Engine exactly like any installed extension.
package lanzoupan
