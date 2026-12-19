import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === 'libpersona_screen_video.so') {
      return { url: 'wave32a-stub:libpersona_screen_video', shortCircuit: true };
    }
    if ((context.parentURL?.endsWith('.ets') || context.parentURL?.endsWith('.ts')) && specifier.startsWith('.')) {
      const base = new URL(specifier, context.parentURL);
      if (existsSync(base)) return { url: base.href, shortCircuit: true };
      const tsUrl = new URL(specifier + '.ts', context.parentURL);
      if (existsSync(tsUrl)) return { url: tsUrl.href, shortCircuit: true };
      const etsUrl = new URL(specifier + '.ets', context.parentURL);
      if (existsSync(etsUrl)) return { url: etsUrl.href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'wave32a-stub:libpersona_screen_video') {
      return {
        format: 'module',
        shortCircuit: true,
        source: 'export default undefined;'
      };
    }
    if (url.endsWith('.ets') || url.endsWith('.ts')) {
      const raw = readFileSync(new URL(url), 'utf8');
      const code = stripTypeScriptTypes(raw, { mode: 'transform' });
      return { format: 'module', shortCircuit: true, source: code };
    }
    return next(url, context);
  }
});

const contract = await import(new URL('../entry/src/main/ets/core/ScreenVideoNativeContract.ts', import.meta.url).href);
const bridgeModule = await import(new URL('../entry/src/main/ets/platform/NativeScreenVideo.ets', import.meta.url).href);

const {
  SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA,
  SCREEN_VIDEO_BUFFER_FLAG_EOS,
  SCREEN_VIDEO_BUFFER_FLAG_NONE,
  SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME,
  classifyAnnexBFlags,
  isAnnexBAccessUnitValid,
  isArrayBufferDetached,
  isValidDecoderDimensions,
  isValidFeedPayload,
  isValidSurfaceId,
  normalizeScreenVideoCodec,
  parseAnnexBNalUnits,
  validateSessionConfig,
  xorMaskInPlaceFallback
} = contract;

const { NativeScreenVideo, setNativeScreenVideoBackendForTest } = bridgeModule;

function referenceXor(bytes, mask) {
  const out = new Uint8Array(bytes.length);
  for (let i = 0; i < bytes.length; i++) {
    out[i] = bytes[i] ^ mask[i & 3];
  }
  return out;
}

test('ScreenVideoNativeContract codec, dimension, and surfaceId validation', () => {
  assert.equal(normalizeScreenVideoCodec('hevc'), 'hevc');
  assert.equal(normalizeScreenVideoCodec(' H265 '), 'hevc');
  assert.equal(normalizeScreenVideoCodec('video/hevc'), 'hevc');
  assert.equal(normalizeScreenVideoCodec('avc'), 'avc');
  assert.equal(normalizeScreenVideoCodec('H264'), 'avc');
  assert.equal(normalizeScreenVideoCodec('video/avc'), 'avc');
  assert.equal(normalizeScreenVideoCodec('vp9'), null);
  assert.equal(normalizeScreenVideoCodec(''), null);

  assert.equal(isValidDecoderDimensions(16, 16), true);
  assert.equal(isValidDecoderDimensions(1920, 1080), true);
  assert.equal(isValidDecoderDimensions(8192, 8192), true);
  assert.equal(isValidDecoderDimensions(15, 1080), false);
  assert.equal(isValidDecoderDimensions(1920, 8193), false);
  assert.equal(isValidDecoderDimensions(1920.5, 1080), false);
  assert.equal(isValidDecoderDimensions(Number.NaN, 1080), false);

  assert.equal(isValidSurfaceId('1'), true);
  assert.equal(isValidSurfaceId('18446744073709551615'), true);
  assert.equal(isValidSurfaceId('0'), false);
  assert.equal(isValidSurfaceId('000'), false);
  assert.equal(isValidSurfaceId('18446744073709551616'), false);
  assert.equal(isValidSurfaceId('abc'), false);
  assert.equal(isValidSurfaceId(''), false);

  assert.doesNotThrow(() => validateSessionConfig({ codec: 'hevc', width: 1280, height: 720, surfaceId: '123456' }));
  assert.throws(() => validateSessionConfig({ codec: 'vp9', width: 1280, height: 720, surfaceId: '123456' }), /screen_video_invalid_codec/);
  assert.throws(() => validateSessionConfig({ codec: 'avc', width: 8, height: 720, surfaceId: '123456' }), /screen_video_invalid_dimensions/);
  assert.throws(() => validateSessionConfig({ codec: 'avc', width: 1280, height: 720, surfaceId: '0' }), /screen_video_invalid_surface_id/);
});

test('ScreenVideoNativeContract Annex-B NAL parsing and flag classification', () => {
  // HEVC VPS (32 -> 0x40), SPS (33 -> 0x42), PPS (34 -> 0x44), IDR_W_RADL (19 -> 0x26)
  const hevcKeyAccessUnit = new Uint8Array([
    0, 0, 0, 1, 0x40, 0x01, 0x0c,
    0, 0, 0, 1, 0x42, 0x01, 0x01,
    0, 0, 1, 0x44, 0x01, 0xc0,
    0, 0, 0, 1, 0x26, 0x01, 0xaf, 0x02
  ]);
  assert.equal(isAnnexBAccessUnitValid(hevcKeyAccessUnit, 'hevc'), true);
  const hevcUnits = parseAnnexBNalUnits(hevcKeyAccessUnit, 'hevc');
  assert.deepEqual(hevcUnits.map((u) => u.nalType), [32, 33, 34, 19]);
  assert.equal(classifyAnnexBFlags(hevcKeyAccessUnit, 'hevc'), SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME);

  const hevcConfigOnly = new Uint8Array([0, 0, 0, 1, 0x40, 0x01, 0, 0, 0, 1, 0x42, 0x01]);
  assert.equal(classifyAnnexBFlags(hevcConfigOnly, 'hevc'), SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA);

  // AVC SPS (7 -> 0x67), PPS (8 -> 0x68), IDR (5 -> 0x65), non-IDR P-frame (1 -> 0x41)
  const avcConfig = new Uint8Array([0, 0, 0, 1, 0x67, 0x42, 0x00, 0x1e, 0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80]);
  assert.equal(classifyAnnexBFlags(avcConfig, 'avc'), SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA);

  const avcIdr = new Uint8Array([0, 0, 1, 0x65, 0x88, 0x84, 0x21]);
  assert.equal(classifyAnnexBFlags(avcIdr, 'avc'), SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME);

  const avcDelta = new Uint8Array([0, 0, 0, 1, 0x41, 0x9a, 0x22]);
  assert.equal(classifyAnnexBFlags(avcDelta, 'avc'), SCREEN_VIDEO_BUFFER_FLAG_NONE);

  assert.equal(isAnnexBAccessUnitValid(new Uint8Array([1, 2, 3, 4]), 'avc'), false);
  assert.equal(isAnnexBAccessUnitValid(new Uint8Array([0, 0, 1]), 'avc'), false);
});

test('xorMaskInPlaceFallback covers lengths 0..64, alignment offsets 0..7, aliasing, and mask validation', () => {
  const mask = new Uint8Array([0x13, 0x57, 0x9b, 0xdf]);
  for (let len = 0; len <= 64; len++) {
    for (let offset = 0; offset <= 7; offset++) {
      const backing = new ArrayBuffer(offset + len + 5);
      const fullView = new Uint8Array(backing);
      for (let i = 0; i < fullView.length; i++) {
        fullView[i] = (i * 29 + 7) & 0xff;
      }
      const beforeGuardPre = fullView.slice(0, offset);
      const beforeGuardPost = fullView.slice(offset + len);
      const sliceCopy = fullView.slice(offset, offset + len);

      xorMaskInPlaceFallback(backing, mask, offset, len);
      assert.deepEqual(fullView.slice(0, offset), beforeGuardPre);
      assert.deepEqual(fullView.slice(offset + len), beforeGuardPost);
      assert.deepEqual(fullView.slice(offset, offset + len), referenceXor(sliceCopy, mask));

      // Double XOR recovers original bytes.
      xorMaskInPlaceFallback(backing, mask, offset, len);
      assert.deepEqual(fullView.slice(offset, offset + len), sliceCopy);
    }
  }

  // Aliasing: maskKey slices inside the same ArrayBuffer being XORed.
  const aliased = new ArrayBuffer(16);
  const aliasedView = new Uint8Array(aliased);
  for (let i = 0; i < 16; i++) aliasedView[i] = (i * 17 + 3) & 0xff;
  const aliasedMask = new Uint8Array(aliased, 0, 4);
  const expectedAliased = referenceXor(aliasedView, new Uint8Array(aliasedMask));
  xorMaskInPlaceFallback(aliased, aliasedMask);
  assert.deepEqual(aliasedView, expectedAliased);

  // Reject invalid mask lengths.
  for (const badLen of [0, 1, 2, 3, 5, 8]) {
    assert.throws(() => xorMaskInPlaceFallback(new ArrayBuffer(16), new Uint8Array(badLen)), RangeError);
  }
});

test('NativeScreenVideo gracefully degrades when native .so is unavailable in host tests', () => {
  setNativeScreenVideoBackendForTest(undefined);
  assert.equal(NativeScreenVideo.isNativeAvailable(), false);
  assert.deepEqual(NativeScreenVideo.probeHardwareCodecs(), {
    hevc: false,
    avc: false,
    hevcName: '',
    avcName: ''
  });

  const session = NativeScreenVideo.createSession('hevc', 1920, 1080, '9001');
  assert.equal(session.isOpen(), false);
  assert.equal(session.feedFrame(new ArrayBuffer(16), 1000, SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME), false);
  assert.equal(session.flush(), false);
  assert.equal(session.destroy(), false);
  assert.equal(session.stats().active, false);
  assert.equal(session.stats().lastError, -1);

  const payload = new ArrayBuffer(23);
  const view = new Uint8Array(payload);
  for (let i = 0; i < view.length; i++) view[i] = i + 1;
  const mask = new Uint8Array([0xde, 0xad, 0xbe, 0xef]);
  const expected = referenceXor(view, mask);
  NativeScreenVideo.fastXorMask(payload, mask);
  assert.deepEqual(view, expected);

  assert.throws(() => NativeScreenVideo.fastXorMask(payload, new Uint8Array([1, 2, 3])), RangeError);
});

test('NativeScreenVideo wraps mocked native backend lifecycle and guards destroyed state', () => {
  const calls = { fed: [], flushed: 0, destroyed: 0, xorCalls: 0 };
  let active = false;
  try {
    setNativeScreenVideoBackendForTest({
      probeHardwareCodecs: () => ({
        hevc: true,
        avc: true,
        hevcName: 'OMX.hisi.video.decoder.hevc',
        avcName: 'OMX.hisi.video.decoder.avc'
      }),
      createDecoder: (codec, width, height, surfaceId) => {
        assert.equal(codec, 'hevc');
        assert.equal(width, 2560);
        assert.equal(height, 1440);
        assert.equal(surfaceId, '424242');
        active = true;
        return 7;
      },
      feedAccessUnit: (handle, data, ptsUs, flags) => {
        assert.equal(handle, 7);
        calls.fed.push({ bytes: data.byteLength, ptsUs, flags });
        return active;
      },
      flushDecoder: (handle) => {
        assert.equal(handle, 7);
        calls.flushed++;
        return active;
      },
      destroyDecoder: (handle) => {
        assert.equal(handle, 7);
        calls.destroyed++;
        const wasActive = active;
        active = false;
        return wasActive;
      },
      getDecoderStats: (handle) => ({
        active: handle === 7 && active,
        codecName: 'OMX.hisi.video.decoder.hevc',
        mime: 'video/hevc',
        width: 2560,
        height: 1440,
        queuedInputBuffers: 3,
        framesSubmitted: calls.fed.length,
        framesRendered: calls.fed.length,
        bytesSubmitted: calls.fed.reduce((sum, item) => sum + item.bytes, 0),
        droppedFrames: 0,
        decodeErrors: 0,
        eosCount: 0,
        streamChanges: 1,
        lastError: 0
      }),
      xorMaskInPlace: (buffer, maskKey) => {
        calls.xorCalls++;
        xorMaskInPlaceFallback(buffer, maskKey);
      }
    });

    assert.equal(NativeScreenVideo.isNativeAvailable(), true);
    const caps = NativeScreenVideo.probeHardwareCodecs();
    assert.equal(caps.hevc, true);
    assert.equal(caps.hevcName, 'OMX.hisi.video.decoder.hevc');

    const session = NativeScreenVideo.createSession('hevc', 2560, 1440, '424242');
    assert.equal(session.isOpen(), true);
    assert.equal(NativeScreenVideo.feedFrame(session, new ArrayBuffer(128), 33333, SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME), true);
    // Empty payload is rejected unless EOS flag is set; negative flags and non-finite ptsUs are rejected.
    assert.equal(NativeScreenVideo.feedFrame(session, new ArrayBuffer(0), 33334, SCREEN_VIDEO_BUFFER_FLAG_NONE), false);
    assert.equal(NativeScreenVideo.feedFrame(session, new ArrayBuffer(16), 33335, -1), false);
    assert.equal(NativeScreenVideo.feedFrame(session, new ArrayBuffer(16), Number.NaN, 0), false);
    assert.equal(NativeScreenVideo.feedFrame(session, new ArrayBuffer(16), 12.5, 0), false);
    assert.equal(NativeScreenVideo.feedFrame(session, new ArrayBuffer(0), 33336, SCREEN_VIDEO_BUFFER_FLAG_EOS), true);
    assert.equal(calls.fed.length, 2);

    // Detached ArrayBuffers are rejected across feedFrame, xorMaskInPlaceFallback, and fastXorMask.
    const toDetachFeed = new ArrayBuffer(16);
    structuredClone(toDetachFeed, { transfer: [toDetachFeed] });
    assert.equal(isArrayBufferDetached(toDetachFeed), true);
    assert.equal(isValidFeedPayload(toDetachFeed, 40000, SCREEN_VIDEO_BUFFER_FLAG_EOS), false);
    assert.equal(NativeScreenVideo.feedFrame(session, toDetachFeed, 40000, SCREEN_VIDEO_BUFFER_FLAG_EOS), false);
    assert.equal(calls.fed.length, 2);

    const toDetachMaskTarget = new ArrayBuffer(16);
    structuredClone(toDetachMaskTarget, { transfer: [toDetachMaskTarget] });
    assert.throws(() => xorMaskInPlaceFallback(toDetachMaskTarget, new Uint8Array([1, 2, 3, 4])), TypeError);
    assert.throws(() => NativeScreenVideo.fastXorMask(toDetachMaskTarget, new Uint8Array([1, 2, 3, 4])), TypeError);

    const detachedMaskBacking = new ArrayBuffer(4);
    const detachedMaskView = new Uint8Array(detachedMaskBacking);
    structuredClone(detachedMaskBacking, { transfer: [detachedMaskBacking] });
    assert.throws(() => xorMaskInPlaceFallback(new ArrayBuffer(16), detachedMaskView), TypeError);
    assert.throws(() => NativeScreenVideo.fastXorMask(new ArrayBuffer(16), detachedMaskView), TypeError);

    assert.equal(NativeScreenVideo.flush(session), true);
    const stats = NativeScreenVideo.stats(session);
    assert.equal(stats.active, true);
    assert.equal(stats.framesSubmitted, 2);
    assert.equal(stats.width, 2560);

    assert.equal(NativeScreenVideo.destroy(session), true);
    // Subsequent operations on destroyed session are no-ops and idempotent.
    assert.equal(session.isOpen(), false);
    assert.equal(NativeScreenVideo.destroy(session), false);
    assert.equal(NativeScreenVideo.feedFrame(session, new ArrayBuffer(64), 66666, 0), false);
    assert.equal(NativeScreenVideo.flush(session), false);
    assert.equal(NativeScreenVideo.stats(session).active, false);
    assert.equal(calls.destroyed, 1);

    const buf = new ArrayBuffer(33);
    NativeScreenVideo.fastXorMask(buf, new Uint8Array([1, 2, 3, 4]));
    assert.equal(calls.xorCalls, 1);
  } finally {
    setNativeScreenVideoBackendForTest(undefined);
  }
});
