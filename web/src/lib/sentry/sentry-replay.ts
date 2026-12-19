// The Sentry SDK's replay on error (docs/web/web.md "Sentry SDK"): its own lazy chunk, which lib/sentry/sentry-start.ts
// adds once the SDK runs. It only buffers: the last minute of the page in memory, uploaded only when an error is
// reported, and then the page goes on recording until it is reloaded or for at most MAX_REPLAY_MS. Every text and every
// input is masked, every image, video, audio and SVG blocked, and the attributes that can carry a name, a label, a link
// or an id are masked too; no request or response detail is kept, and what is recorded passes scrubRecordingEvent.
// Only the app's own page is recorded: other origins' frames are not. The recorder hands the SDK its snapshots without a
// hook, so the transport scrubs each recording before it leaves (lib/sentry/scrub.ts scrubEnvelope).
import { addIntegration, addEventProcessor, replayIntegration } from "@sentry/react";
import { scrubRecordingEvent, scrubReplayEvent, type Scrubbers } from "./scrub";

/** After an error, at most this long is recorded. */
export const MAX_REPLAY_MS = 5 * 60_000;

/** Attributes masked as well as the text: whatever may name a person, a conversation, a file or a link. */
export const MASKED_ATTRIBUTES = [
  "title", "placeholder", "aria-label", "aria-description", "aria-valuetext", "alt", "label", "value", "name", "id", "for",
  "href", "src", "srcset", "poster", "action", "download", "data-testid", "data-id",
];

export function addReplay(s: Scrubbers): void {
  addEventProcessor((event) => (event.type === "replay_event" ? scrubReplayEvent(event, s) : event));
  addIntegration(
    replayIntegration({
      maskAllText: true,
      maskAllInputs: true,
      blockAllMedia: true,
      maskAttributes: MASKED_ATTRIBUTES,
      networkDetailAllowUrls: [],
      networkCaptureBodies: false,
      networkRequestHeaders: [],
      networkResponseHeaders: [],
      stickySession: false,
      // uncompressed, so the transport can scrub each recording before it leaves (scrub.ts scrubEnvelope); the
      // transport gzips the whole envelope instead
      useCompression: false,
      maxReplayDuration: MAX_REPLAY_MS,
      beforeAddRecordingEvent: (event) => scrubRecordingEvent(event, s),
    }),
  );
}
