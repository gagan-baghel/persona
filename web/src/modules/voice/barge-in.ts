// Local barge-in (#33179): the user talking over the voice cuts it off on this device at once, instead of waiting for
// the extension's energy rule or the model to notice (1–3 s there and back). Only while the voice plays and the
// microphone records with echo cancellation: without it the voice's own sound in the microphone would cut itself off.
// It goes by the level the capture worklet already measures (capture.worklet.ts), on the same rules as the extension's
// energy rule (server/internal/modules/voice/gate.go "Barging in"): a frame has a voice in it when it is over VOICE_RMS
// (about -40 dBFS) and FLOOR_MARGIN times over the quietest the microphone has been lately; LOCAL_BARGE_MS of voice in a
// row (gaps between words up to GAP_MS, by the audio's own length) is the user cutting in.

/** A frame's RMS (0…1 of full scale) with the user's voice in it: 300 of 32768, as the extension's voiceRMS. */
export const VOICE_RMS = 300 / 32768;
/** How many times the noise floor's level a voiced frame needs (about 6 dB). */
export const FLOOR_MARGIN = 2;
/** How far back the noise floor looks, in seconds of audio. */
export const FLOOR_SECONDS = 6;
/** How long the user talks over the voice before it is cut off. */
export const LOCAL_BARGE_MS = 300;
/** The longest gap between words that keeps a stretch of voice going. */
export const GAP_MS = 120;

export class LocalBargeIn {
  private voicedMs = 0;
  private gapMs = 0;
  /** The quietest frame of each of the last FLOOR_SECONDS seconds of audio, the oldest first. */
  private lows: number[] = [];
  private secondMs = 0;

  /** Takes a frame of `ms` milliseconds at level `rms`; `armed`: the voice plays and echo is cancelled. True once the
   *  user has talked over it for LOCAL_BARGE_MS: the stretch then starts again. */
  push(rms: number, ms: number, armed: boolean): boolean {
    const voiced = this.voiced(rms, ms);
    if (!armed) {
      this.voicedMs = this.gapMs = 0;
      return false;
    }
    if (voiced) {
      this.voicedMs += this.gapMs + ms;
      this.gapMs = 0;
    } else if (this.voicedMs > 0) {
      this.gapMs += ms;
      if (this.gapMs > GAP_MS) this.voicedMs = this.gapMs = 0;
    }
    if (this.voicedMs < LOCAL_BARGE_MS) return false;
    this.voicedMs = this.gapMs = 0;
    return true;
  }

  /** Forgets the stretch under way (the voice was cut off, or stopped). */
  reset(): void {
    this.voicedMs = this.gapMs = 0;
  }

  private voiced(rms: number, ms: number): boolean {
    const level = Number.isFinite(rms) && rms > 0 ? rms : 0;
    if (this.lows.length === 0 || this.secondMs >= 1000) {
      this.lows.push(level);
      if (this.lows.length > FLOOR_SECONDS) this.lows.shift();
      this.secondMs = 0;
    } else {
      this.lows[this.lows.length - 1] = Math.min(this.lows[this.lows.length - 1], level);
    }
    this.secondMs += ms;
    // 0 until FLOOR_SECONDS of audio came: a call just begun has no floor yet, only the absolute level counts
    const floor = this.lows.length === FLOOR_SECONDS ? Math.min(...this.lows) : 0;
    return level > VOICE_RMS && level > FLOOR_MARGIN * floor;
  }
}
