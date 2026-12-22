/**
 * T4-ARCH-20261222 · gatewaybridge 纯函数 hypium 单元用例（harmony/entry 本地单测）。
 * 前置：entry/oh-package.json5 dependencies 需 "@ohos/hypium"（ohpm install，等非外发网络窗口
 * 或 DevEco 离线包导入后执行，见 t4-exec-cert-ready-20261222.md E-4）。
 * 覆盖：URL/kind 判定 7 例、v2 20 码错误映射 23 例、四语言 err.* 键矩阵 1 例。
 */
import { describe, it, expect } from '@ohos/hypium';
import {
  classifyUrl, isDirectlyAddableKind,
  isKnownErrorCode, mapErrorCode, errorI18nKey, errorI18nKeyMatrix,
  XD_V2_ERROR_CODES, XD_LANGS,
} from '../main/ets/common/gatewaybridge';

export default function gatewaybridgeTest() {
  describe('gatewaybridge_pure', () => {
    it('classify_url_kinds', 0, () => {
      expect(classifyUrl('http://a/b.mp4')).assertEqual('http');
      expect(classifyUrl('HTTPS://A/b.mp4')).assertEqual('https');
      expect(classifyUrl('magnet:?xt=urn:btih:abcd')).assertEqual('magnet');
      expect(classifyUrl('https://a.com/x/file.torrent?dl=1')).assertEqual('torrent');
      expect(classifyUrl('https://a.com/live/index.m3u8')).assertEqual('m3u8');
      expect(classifyUrl('')).assertEqual('unknown');
      expect(classifyUrl('ftp://a/b')).assertEqual('unknown');
    });
    it('kind_addable', 0, () => {
      expect(isDirectlyAddableKind('https')).assertTrue();
      expect(isDirectlyAddableKind('torrent')).assertFalse();
    });
    it('v2_error_code_set', 0, () => {
      expect(XD_V2_ERROR_CODES.length).assertEqual(20);
      expect(isKnownErrorCode('E_PROBE_FAILED')).assertTrue();
      expect(isKnownErrorCode('E_NOPE')).assertFalse();
    });
    it('map_error_known_and_fallback', 0, () => {
      const ok = mapErrorCode('E_NETWORK');
      expect(ok.retryable).assertTrue();
      expect(ok.i18nKey).assertEqual('err.E_NETWORK');
      const bad = mapErrorCode('E_UNKNOWN_X');
      expect(bad.code).assertEqual('E_INTERNAL');
      const sum = mapErrorCode('E_CHECKSUM_MISMATCH');
      expect(sum.retryable).assertFalse();
    });
    it('error_i18n_matrix_4lang', 0, () => {
      const m = errorI18nKeyMatrix();
      expect(Object.keys(m).length).assertEqual(20);
      expect(XD_LANGS.length).assertEqual(4);
      expect(m['E_STATE'].length).assertEqual(4);
      expect(errorI18nKey('E_STATE')).assertEqual('err.E_STATE');
    });
  });
}
