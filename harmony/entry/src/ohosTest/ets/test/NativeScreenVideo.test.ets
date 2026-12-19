import { describe, it, expect } from '@ohos/hypium';
import nativeScreenVideo from 'libpersona_screen_video.so';
import {
  SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA,
  SCREEN_VIDEO_BUFFER_FLAG_EOS,
  SCREEN_VIDEO_BUFFER_FLAG_NONE,
  SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME,
  classifyAnnexBFlags,
  isAnnexBAccessUnitValid,
  isValidFeedPayload,
  xorMaskInPlaceFallback
} from '../../../main/ets/core/ScreenVideoNativeContract';
import { NativeScreenVideo } from '../../../main/ets/platform/NativeScreenVideo';

function makePatternBuffer(length: number, seed: number): ArrayBuffer {
  const buf = new ArrayBuffer(length);
  const view = new Uint8Array(buf);
  for (let i = 0; i < length; i++) {
    view[i] = (i * 37 + seed) & 0xff;
  }
  return buf;
}

function buffersEqual(a: ArrayBuffer, b: ArrayBuffer): boolean {
  if (a.byteLength !== b.byteLength) {
    return false;
  }
  const va = new Uint8Array(a);
  const vb = new Uint8Array(b);
  for (let i = 0; i < va.length; i++) {
    if (va[i] !== vb[i]) {
      return false;
    }
  }
  return true;
}

export default function nativeScreenVideoTests(): void {
  describe('NativeScreenVideo', (): void => {
    it('probe_hardware_codecs_returns_valid_capability_shape', 0, (): void => {
      const direct = nativeScreenVideo.probeHardwareCodecs();
      const bridged = NativeScreenVideo.probeHardwareCodecs();
      expect(typeof direct.hevc).assertEqual('boolean');
      expect(typeof direct.avc).assertEqual('boolean');
      expect(typeof direct.hevcName).assertEqual('string');
      expect(typeof direct.avcName).assertEqual('string');
      expect(bridged.hevc).assertEqual(direct.hevc);
      expect(bridged.avc).assertEqual(direct.avc);
      expect(bridged.hevcName).assertEqual(direct.hevcName);
      expect(bridged.avcName).assertEqual(direct.avcName);
    });

    it('xor_mask_in_place_matches_fallback_across_sizes_and_rejects_invalid_keys', 0, (): void => {
      const mask = new Uint8Array([0x5a, 0xa5, 0x3c, 0xc3]);
      for (let len = 0; len <= 64; len++) {
        const nativeBuf = makePatternBuffer(len, 11);
        const fallbackBuf = makePatternBuffer(len, 11);
        nativeScreenVideo.xorMaskInPlace(nativeBuf, mask);
        xorMaskInPlaceFallback(fallbackBuf, mask);
        expect(buffersEqual(nativeBuf, fallbackBuf)).assertTrue();

        // Double XOR restores original payload.
        NativeScreenVideo.fastXorMask(nativeBuf, mask);
        expect(buffersEqual(nativeBuf, makePatternBuffer(len, 11))).assertTrue();
      }

      const largeNative = makePatternBuffer(4099, 73);
      const largeFallback = makePatternBuffer(4099, 73);
      nativeScreenVideo.xorMaskInPlace(largeNative, mask);
      xorMaskInPlaceFallback(largeFallback, mask);
      expect(buffersEqual(largeNative, largeFallback)).assertTrue();

      let invalidRejected = false;
      try {
        nativeScreenVideo.xorMaskInPlace(new ArrayBuffer(8), new Uint8Array([1, 2, 3]));
      } catch (_) {
        invalidRejected = true;
      }
      expect(invalidRejected).assertTrue();
    });

    it('decoder_handle_guards_and_annex_b_helpers_behave_safely', 0, (): void => {
      expect(nativeScreenVideo.destroyDecoder(999999)).assertFalse();
      expect(nativeScreenVideo.flushDecoder(999999)).assertFalse();
      const stats = nativeScreenVideo.getDecoderStats(999999);
      expect(stats.active).assertFalse();
      expect(stats.framesSubmitted).assertEqual(0);

      const hevcIdr = new Uint8Array([0, 0, 0, 1, 0x26, 0x01, 0xaa, 0xbb]);
      expect(isAnnexBAccessUnitValid(hevcIdr, 'hevc')).assertTrue();
      expect(classifyAnnexBFlags(hevcIdr, 'hevc')).assertEqual(SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME);

      const avcSps = new Uint8Array([0, 0, 1, 0x67, 0x42, 0x00, 0x1e]);
      expect(isAnnexBAccessUnitValid(avcSps, 'avc')).assertTrue();
      expect(classifyAnnexBFlags(avcSps, 'avc')).assertEqual(SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA);

      expect(isValidFeedPayload(new ArrayBuffer(0), 1000, SCREEN_VIDEO_BUFFER_FLAG_NONE)).assertFalse();
      expect(isValidFeedPayload(new ArrayBuffer(0), 1000, SCREEN_VIDEO_BUFFER_FLAG_EOS)).assertTrue();
      expect(isValidFeedPayload(new ArrayBuffer(16), 1000, -1)).assertFalse();
      expect(isValidFeedPayload(new ArrayBuffer(16), Number.NaN, 0)).assertFalse();

      let emptyNonEosRejected = false;
      try {
        nativeScreenVideo.feedAccessUnit(999999, new ArrayBuffer(0), 1000, SCREEN_VIDEO_BUFFER_FLAG_NONE);
      } catch (_) {
        emptyNonEosRejected = true;
      }
      expect(emptyNonEosRejected).assertTrue();

      let negativeFlagRejected = false;
      try {
        nativeScreenVideo.feedAccessUnit(999999, new ArrayBuffer(8), 1000, -1);
      } catch (_) {
        negativeFlagRejected = true;
      }
      expect(negativeFlagRejected).assertTrue();

      let nonFinitePtsRejected = false;
      try {
        nativeScreenVideo.feedAccessUnit(999999, new ArrayBuffer(8), Number.NaN, 0);
      } catch (_) {
        nonFinitePtsRejected = true;
      }
      expect(nonFinitePtsRejected).assertTrue();
    });
  });
}
