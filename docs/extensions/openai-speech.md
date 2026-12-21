# OpenAI-compatible speech (built-in extension `personad openai-speech`, #32084)

For owners who run a local speech server (such as Whisper, Speaches, Kokoro, or whisper.cpp) or use any OpenAI-compatible speech API: enter the server URL and optionally an API key, and Persona uses it for hub meeting transcription, dictation, and reading meeting answers aloud. The extension starts off by default; until enabled and configured, existing speech behavior does not change.

Who it serves: everyday owners and self-hosters who want to connect local or OpenAI-compatible speech services without locking into a single hosted vendor. Primary settings stay concise (server URL, model, voice, and read-aloud toggle); language hint and pause/window tuning live under **Advanced**.

Code: `server/extensions/openai-speech` owns the manifest, trilingual translations, HTTP/WebSocket handlers, VAD chunking, and unit tests. `server/cmd/openai-speech` packages the same program independently. `server/internal/modules/all/openai_speech.go` registers it as a built-in standard extension (`builtinext.RegisterStandard`), gated by `!persona_without_openai_speech && !persona_core_only`.

## Setting it up

1. Run an OpenAI-compatible speech server (for example a local Whisper/Speaches/Kokoro server at `http://127.0.0.1:8000/v1`) or prepare credentials for a hosted OpenAI-compatible API (`https://api.openai.com/v1`).
2. In Persona: open **Settings › Integrations**, find **OpenAI-Compatible Speech**, and enable it.
3. Enter **Transcription Server URL** (a base URL such as `http://127.0.0.1:8000/v1` or a full `/v1/audio/transcriptions` endpoint). Leave **API Key** empty for local servers that do not require authentication, or paste a Bearer token if your server checks `Authorization`.
4. Save settings. Persona verifies connectivity with `settings.check` before saving.
5. In **Settings › Assistant › Meeting Transcription** (or dictation settings), choose **OpenAI-Compatible Speech** as the transcription service.

Where meetings or calls cannot start yet and the hub shows a recommended speech setup offer, the web interface also provides a secondary **Configure another service** button to open **Settings › Integrations** directly.

## The extension

A fresh host registers the built-in extension switched off (`EnabledByDefault: false`). It uses `permissions.network` entries `config:stt_url:http` and `config:tts_url:http` rather than `x-speech-provider`, so custom HTTPS hosts and local HTTP loopback servers (`http://127.0.0.1:...`) work through the hub's standard configured-network egress policy (`server/internal/extension/configured.go`).

| Contribution | Id | What |
| --- | --- | --- |
| `transcription` | `openai` | Hub meeting transcription (live and replay), dictation, and extension transcription |
| `speech` | `openai` | Reading meeting answers aloud |
| `ui` (`extension_page`) | `status` | **Connection and Test**: last outcome for recognition and synthesis plus **Test Connection** |

The built-in program is `personad openai-speech` (and `persona-manager openai-speech`), speaking extension protocol 1 via `sdk/go/ext` and serving HTTP on its Unix socket. The standalone binary (`server/cmd/openai-speech`) runs the same program.

### Configuration fields

| Field | Kind | Notes |
| --- | --- | --- |
| `stt_url` | URI | Base URL (such as `http://127.0.0.1:8000/v1` or `https://api.openai.com/v1`) or full `/audio/transcriptions` endpoint |
| `stt_model` | string | Default `whisper-1` |
| `tts_url` | URI | Optional. When empty and `stt_url` is set, derives the sibling `/audio/speech` endpoint |
| `tts_model` | string | Default `tts-1` |
| `tts_voice` | string | Default `alloy` |
| `tts_sample_rate` | integer | PCM sample rate in Hz (`8000`–`48000`, default `24000`) |
| `read_answers` | boolean | Default `true`. When off, `/speech/openai/info` reports `setup: "off"` and the device voice is used |
| `advanced.language` | string | Optional ISO language code (`en`, `zh`, `ja`). Empty by default to preserve automatic mixed-language detection |
| `advanced.vad_silence_ms` | integer | Pause duration (`200`–`3000` ms, default `700`) used to split live utterances |
| `advanced.live_window_s` | integer | Maximum live utterance length (`3`–`60` s, default `15`) before forced split |
| secret `key` | secret | Optional Bearer token (`hint: "last4"`). Omitted from HTTP requests when empty |

## Connection test

- **Saving settings** runs `settings.check` through the hub's temporary check proxy (`ext.SettingsCheckClient`), verifying reachability and authentication without requiring an API key when unset:
  - When `stt_url` is set, sends 0.5 seconds of 16 kHz mono silence WAV to `POST <stt_endpoint>`.
  - When `read_answers` is enabled and a TTS endpoint is resolved, requests a tiny synthesis (`"Hi"`) from `POST <tts_endpoint>`.
  - When `tts_url` is left blank (derived from `stt_url`) and an STT-only local server responds `404` on `/audio/speech` while STT succeeds, the status page records TTS as unavailable without blocking saving a working STT configuration. An explicit `tts_url` returning `404` fails the check.
- **Test Connection** on the `status` page probes saved settings at most once every 10 seconds and persists outcomes in `status.json` inside the extension's data directory.
- HTTP errors (`401`, `403`, `404`, `429`, `5xx`) map to localized messages in `en`, `zh-Hans`, and `ja`.

## Recognition

The `transcription` contribution `openai` serves protocol 1 (`sdk/go/wire/transcription.go`):

- `GET /transcription/openai/info` reports `features: ["live", "replay", "exact_times"]`, with `setup: "url"` when `stt_url` is empty.
- `GET /transcription/openai/ws` accepts 16 kHz mono PCM16LE binary frames and JSON control frames (`start`, `seek`, `flush`, `reference`, `end`):
  - **Live mode**: 20 ms energy VAD with a 6-second sliding noise floor trims leading silence (retaining a 200 ms pre-roll), splits utterances on pauses (`advanced.vad_silence_ms`) or at `advanced.live_window_s`, encodes each chunk as 16 kHz mono WAV, and calls `POST <stt_endpoint>` with `multipart/form-data` (`file`, `model`, `response_format=verbose_json`, optional `language`, and glossary terms mapped to `prompt`).
  - Segment timestamps from `verbose_json` are mapped onto recording seconds (`exact_times`); minimal servers returning only `{"text": ...}` fall back to the chunk window timestamps.
  - `flush` transcribes any buffered speech and emits `flushed` only after all preceding sentences have been sent; `seek` flushes pre-hole audio and shifts recording positions; `end` drains queued chunks, reports `usage`, and sends `done`.
  - **Replay mode**: groups audio into pause-aligned windows (up to 30 seconds), emits `sentence` and `window` frames, preserves reference text (`kept: true`) when a window yields no text over an existing transcript of record, and retries transient `429`/`5xx`/network failures.

## Synthesis

The `speech` contribution `openai` serves protocol 1:

- `GET /speech/openai/info` reports `{"protocol": 1, "rate": <tts_sample_rate>}`, with `setup: "url"` when no TTS endpoint is configured and `setup: "off"` when **Read Answers Aloud** is turned off.
- `POST /speech/openai/speak` posts JSON (`model`, `input`, `voice`, `response_format: "pcm"`, plus `speed` when supplied) to `<tts_endpoint>` and streams 2-byte-aligned mono PCM16LE with `Content-Type: audio/pcm` and `X-Persona-Audio-Rate`. If an OpenAI-compatible server returns a RIFF/WAVE header despite requesting `pcm`, the header is stripped transparently and its sample rate is forwarded.

## Privacy

- Audio and text are sent only to the URLs configured by the owner, and only after the owner enables the extension and selects it.
- The optional API key is stored sealed by the hub and never written to logs, status files, or error replies.

## Tests

- `server/extensions/openai-speech`: unit and WebSocket tests against local `httptest` mock endpoints covering URL normalization, WAV encoding, keyless and keyed requests, glossary prompt, language hint, live VAD splitting, max utterance window splitting, `flush`, `seek`, `end`, replay windows and retries, TTS streaming and WAV stripping, HTTP error classification, `settings.check`, and the `status` page.
- `server/internal/extmgr`: `TestNoOpenAISpeechWithoutItsModule`, `TestOpenAISpeechManifestAndLocales`, and `TestOpenAISpeechSetupAndSpeechRelay` verify manifest parsing, trilingual locales, module switch gating, default-off registration, keyless `settings.check`, `/transcription/openai/info`, and relayed `/speech/openai/speak`.
- `server/internal/modules/all`: `TestOpenAISpeechStandardRegistration` and `TestEverySeamFollowsTheSwitch` verify build-tag registration and runtime module switch gating.
- Web unit tests in `web/src/modules/voice/chat/VoiceCall.test.tsx` and `web/src/modules/recording/meetings/MeetingsPage.test.tsx` verify the secondary Settings navigation action on speech setup offers.
