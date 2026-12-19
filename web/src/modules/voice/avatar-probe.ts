// WebCodecs capability probe for the live talking-head avatar (docs/assistant/voice.md 5.13).
// `start.avatar` is offered only when this browser can decode both H.264 Annex-B (VideoDecoder without `description`)
// and Opus (AudioDecoder, 48 kHz mono). On insecure contexts or browsers without both decoders, nothing changes.

export interface AvatarProbeEnv {
  secure: boolean;
  videoDecoder?: { isConfigSupported(config: VideoDecoderConfig): Promise<{ supported?: boolean }> };
  audioDecoder?: { isConfigSupported(config: AudioDecoderConfig): Promise<{ supported?: boolean }> };
  hasChunks?: boolean;
}

/** Annex-B H.264 Constrained Baseline configs (no `description` => Annex-B in WebCodecs). */
export const AVATAR_H264_PROBE_CONFIGS: readonly VideoDecoderConfig[] = [
  { codec: "avc1.42E01F", hardwareAcceleration: "no-preference", optimizeForLatency: true },
  { codec: "avc1.42001E", hardwareAcceleration: "no-preference", optimizeForLatency: true },
];

/** RFC 7587 Opus 48 kHz mono config matching the hub relay. */
export const AVATAR_OPUS_PROBE_CONFIG: AudioDecoderConfig = {
  codec: "opus",
  sampleRate: 48000,
  numberOfChannels: 1,
};

function defaultProbeEnv(): AvatarProbeEnv {
  return {
    secure: typeof isSecureContext === "boolean" ? isSecureContext : false,
    videoDecoder: typeof VideoDecoder !== "undefined" && typeof VideoDecoder.isConfigSupported === "function" ? VideoDecoder : undefined,
    audioDecoder: typeof AudioDecoder !== "undefined" && typeof AudioDecoder.isConfigSupported === "function" ? AudioDecoder : undefined,
    hasChunks: typeof EncodedVideoChunk !== "undefined" && typeof EncodedAudioChunk !== "undefined",
  };
}

/** Maximum time call startup waits for `isConfigSupported` before defaulting to no avatar offer. */
export const AVATAR_PROBE_TIMEOUT_MS = 300;

let cachedDefault: boolean | null = null;
let inFlightDefault: Promise<boolean> | null = null;
let pendingProbe: Promise<boolean> | null = null;
let cacheEpoch = 0;

/** Checks whether the browser supports WebCodecs H.264 Annex-B video and Opus audio decoding, bounded by `timeoutMs`. */
export function probeAvatarCodecs(env?: AvatarProbeEnv, timeoutMs = AVATAR_PROBE_TIMEOUT_MS): Promise<boolean> {
  if (env) return raceProbeTimeout(runProbeSafe(env), timeoutMs);
  if (cachedDefault !== null) return Promise.resolve(cachedDefault);
  if (inFlightDefault) return inFlightDefault;
  const epoch = cacheEpoch;
  const prior = pendingProbe;
  const probe = runProbeSafe(defaultProbeEnv()).then((supported) => {
    // Cache the browser's answer whenever it settles, even if an earlier call timed out waiting for it;
    // a timeout itself is never cached as unsupported.
    if (cacheEpoch === epoch && cachedDefault === null) cachedDefault = supported;
    if (pendingProbe === probe) pendingProbe = null;
    return supported;
  });
  pendingProbe = probe;
  const target = prior ? Promise.race([prior, probe]) : probe;
  const run = raceProbeTimeout(target, timeoutMs).finally(() => {
    if (inFlightDefault === run) inFlightDefault = null;
  });
  inFlightDefault = run;
  return run;
}

/** Clears the cached browser probe result (tests only). */
export function resetAvatarProbeCache(): void {
  cachedDefault = null;
  inFlightDefault = null;
  pendingProbe = null;
  cacheEpoch++;
}

function runProbeSafe(env: AvatarProbeEnv): Promise<boolean> {
  if (!env.secure || !env.videoDecoder || !env.audioDecoder || env.hasChunks === false) {
    return Promise.resolve(false);
  }
  return runProbe(env).catch(() => false);
}

function raceProbeTimeout(probe: Promise<boolean>, timeoutMs: number): Promise<boolean> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<boolean>((resolve) => {
    timer = setTimeout(() => resolve(false), Math.max(0, timeoutMs));
  });
  return Promise.race([probe, timeout]).finally(() => {
    if (timer !== undefined) clearTimeout(timer);
  });
}

async function runProbe(env: AvatarProbeEnv): Promise<boolean> {
  if (!env.secure || !env.videoDecoder || !env.audioDecoder || env.hasChunks === false) return false;
  let videoOk = false;
  for (const config of AVATAR_H264_PROBE_CONFIGS) {
    try {
      const res = await env.videoDecoder.isConfigSupported(config);
      if (res?.supported) {
        videoOk = true;
        break;
      }
    } catch {
      // try next profile/level
    }
  }
  if (!videoOk) return false;
  try {
    const audioRes = await env.audioDecoder.isConfigSupported(AVATAR_OPUS_PROBE_CONFIG);
    return audioRes?.supported === true;
  } catch {
    return false;
  }
}
