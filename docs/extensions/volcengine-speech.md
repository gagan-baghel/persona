# Volcengine speech (built-in extension `personad volc`, #8712)

For owners with a Volcengine account (its speech service, Doubao Speech / openspeech): one key, pasted on the phone, and meetings
transcribe on the hub with Volcengine's streaming recognition, and answers Persona gives in a meeting it takes part in are read aloud
in a Volcengine voice. Without a key nothing changes: on-device transcription, the GPT-Live adapter and the phone's own voice work as
before.

Who it serves: everyday owners who already pay for, or want, a Chinese-first speech service. The form shows one key, a voice and two
switches; models, voice ids and the old console's App ID are under **Advanced**.

Code: `server/extensions/volc` owns the manifest, translations, program and `volctest` stand-in. The host binds the
standard speech declaration to the assistant's `meeting_transcription_choice.go`. The default-on `volc` module switch
controls availability, not the owner's decision to enable the extension. A build with `persona_without_volc` or
`persona_core_only` has no built-in program. It can still run a separately installed package.

## Setting it up

1. In the Volcengine console for Doubao Speech (`console.volcengine.com/speech/new`): sign in and complete identity verification.
2. On the overview page, **一键开通** (turn everything on; a new account also gets a free trial: 20 hours of recognition and 20,000
   characters of synthesis for each model generation). Otherwise, under **开通管理**, turn on **豆包流式语音识别模型2.0** and
   **豆包语音合成模型2.0**.
3. Under **API Key管理**, copy the default key (or create one).
4. In the app: **Settings › Extensions › Volcengine Speech**, turn it on, paste the key, **Save** (the key is tried on the service
   first, "Connection test"), then turn on **Use for Meeting Transcription**.

The extension must be on to save a key: the hub asks the running program to try the key before saving it (the generic `settings_check`,
`docs/extensions/extensions.md` "Settings the user fills in (#5906)"), and says so when it is off.

## The extension

A fresh host registers the built-in extension switched off. An existing package installed under the
ID `volc` keeps its place. Hosts with the built-in provider can preview a signed same-ID successor in
the official marketplace and roll back to the built-in after the first upgrade. See
`docs/extensions/extensions.md`, “Moving a built-in provider to the official marketplace”.
The built-in program is `personad volc` (and `persona-manager volc`), speaking the extension protocol (RPC on stdin / stdout, the
Go SDK's `ext.Main`) and serving HTTP on its socket. The standalone program (`server/cmd/volc`) uses the same
manifest and version. From `server`, build it with `GOWORK=off GOPROXY=off go build -o <package>/volc ./cmd/volc`,
run `<package>/volc manifest > <package>/persona-extension.json`, and copy `extensions/volc/locales/*.json` into `<package>/l10n/`.

An older installation keeps its settings and sealed key. Its network permission does not grant `speech.provide`:
the owner must approve the new scope before the sandboxed program can receive the credential. The official handoff
and rollback preserve that installation. Disabling it keeps the key but stops speech. Uninstalling a successor revokes
the key and leaves the built-in switched off, even after a restart, whether the owner keeps or deletes the data.

| Contribution | Id | What |
| --- | --- | --- |
| `transcription` | `volc` | Meetings on the hub and extensions' own audio ("Recognition") |
| `speech` | `volc` | Meeting answers read aloud ("Synthesis") |
| `ui` (`extension_page`) | `status` | **Connection and Test**: each service's last outcome and **Test Connection** ("Connection test") |

The manifest is written in English with its translations (`locales`: name, description, the form, the key, the page's title).
It lists the one host the program reaches, `openspeech.bytedance.com`, under its network permissions. The key is a secret shown by
its last four characters, sealed on the hub (`plugin_secrets`) and delivered privately in `initialize` or `settings.check`.

### The form

| Field | Kind | Notes |
| --- | --- | --- |
| `meetings` | toggle, asks first | **Use for Meeting Transcription** ("One switch"): never saved with the settings |
| `read_answers` | toggle, on | **Read Answers Aloud**: off, the `speech` contribution says `setup: "off"` and the phone uses its own voice |
| `voice` | choice | Six synthesis 2.0 voices (`volc.Voices`), Vivi 2.0 first (it also speaks Japanese and other languages) |
| `advanced.asr_model` | choice | The recognition resource: 2.0 by the hour (the default), 2.0 by concurrency, 1.0 by the hour, 1.0 by concurrency |
| `advanced.voice_id` | text | Any voice id from the console's voice library, in place of `voice` |
| `advanced.app_id` | text | The old console's App ID: the key field then holds its Access Token |
| secret `key` | secret | The new console's API Key (or the old console's Access Token) |

### Credentials

The new console's API Key goes as `X-Api-Key` to both services. With an App ID (the old console), recognition gets `X-Api-App-Key` and
synthesis `X-Api-App-Id` (the two services name it differently), each with `X-Api-Access-Key`. Every request carries a fresh
`X-Api-Request-Id` (recognition also `X-Api-Connect-Id`). The service's diagnostic headers are not sent to the UI.

## One switch

**Use for Meeting Transcription** is the assistant's meeting transcription choice, shown and set from the extension's settings, so the
owner turns everything on in one place and the switch can never disagree with Recording settings:

- The details show it as the choice is: on while `meeting_transcription_extension` is `volc/volc` (the host asks the assistant
  over `meeting.transcription_choice`).
- The host applies the switch separately after a successful save. When it differs from the choice: on makes `volc/volc`
  the choice (pinned to the installation, as `PUT /api/v1/assistant` does) and new meetings default to **On the hub**
  (`meeting_transcription_default: hub`); off returns a choice of `volc/volc` to the built-in one (`""`) and new meetings to the phone,
  and leaves any other choice alone. A save that changes only the switch stores nothing and restarts nothing.
- Turning it on asks first (`x-confirm`): new meetings transcribe on the hub, their audio goes to Volcengine as it is recorded, and the
  hub deletes it once the minutes are written.
- It is a change only the owner makes on a device (the settings routes need full credentials). The assistant's settings tool
  (`persona_settings` `extension.volc`) neither lists nor sets it, as it never sets the transcription choice
  ([meeting-minutes.md](../assistant/meeting-minutes.md) "Choosing the mode").
- `meeting.transcription_choice` (`assistantwire.MeetingTranscriptionChoose`) is the manager's call to the assistant in its process,
  not on the extensions' allowlist.

## Recommending it

Where meetings are started without a speech service (#23457), the web and the iPhone recommend this extension with three short
steps and one button. The hub decides it (`server/internal/extmgr/speech_setup.go`, full credentials only; the wire shape is
`schema/wire/speech-setup.schema.json`, fixtures in `spec/fixtures/speech-setup`):

- `GET /api/v1/extensions/-/speech-setup` answers `SpeechSetup`. `meetings.ready` is the assistant's `meeting_transcription_ready`,
  read over `meeting.transcription_choice` (its `ready`). `calls.ready`: a voice extension runs with an upstream.
- `meetings.offer`, only while not ready. With no key saved: the steps (turn the speech service on in the console, copy the API key,
  paste it), the first two with the console page they happen on, a button that asks for the key (`asks_key`, `key_title`), and a
  `note` saying where the audio goes. With a key saved and meetings on another service: no steps and a button that asks for nothing.
  Nothing once meetings use this extension with a key (then it is set up but failing, and the meeting's own words say why), and
  nothing in a build without it.
- The button posts `POST /api/v1/extensions/-/speech-setup/meetings` `{key?}`, which turns the extension on when it is off, waits for
  the program to run (at most 30 s), saves the key with the same check as Settings (a refused key is not saved: `check_failed` with
  a localized message), and turns on **Use for Meeting Transcription** ("One switch"), then answers `SpeechSetup` again (after waiting at most
  5 s for the assistant to find the hub ready). Saving the key from the meeting's steps means using it for meetings, so the steps
  and the note say so instead of a second confirmation; the switch in the extension's settings turns it off again.
- `calls.offer`, only while no voice extension can take a call and the built-in voice extension is in this build: the same steps
  (the third says calls work right away) and key while this extension has no new-console key; a button that asks for nothing while
  it has one and either it or the voice extension is off; nothing once both are on with it. Its button posts
  `POST /api/v1/extensions/-/speech-setup/calls` `{key?}`: this extension on, the key saved with its check, then the built-in voice
  extension on, which takes the key as its upstream ("Relation to #1229"); it waits at most 5 s for the voice extension to run. With
  the old console's App ID set it refuses (409 `old_console`, saying to clear App ID first): that token is not a realtime key. The
  note says what is said in a call goes to Volcengine; switching this extension off ends that.
- The words come in the request's language (`hub-volc_extension.setup_*`). The console links open Volcengine's pages directly, so the
  steps do not depend on its menu names.

## Connection test

- **Saving a key or the settings** runs `settings.check` on the settings about to be saved: one recognition session given 0.6 s of
  silence and its last packet (billed by the second), and, while answers are read aloud, the synthesis of two characters. A service
  that calls the silence empty audio (`45000002`) has answered. Recognition must work; synthesis too while **Read Answers Aloud** is on.
  What the run in effect already did well is not tried again: another voice tries synthesis only; the switches alone try nothing.
- **Test Connection** on the extension's page tries the saved settings, at most once in 10 seconds, and answers in a toast.
- The status page explains a failure in the owner's language (`locales/messages`, `why_*`): the key refused (copy one again from **API Key管理**),
  a model not turned on (turn **<model>** on under **开通管理**, the console's own name for it), a voice not allowed, the quota used
  up or the concurrent sessions taken (**我的资源**), no network from the hub machine. The host replaces rejected settings checks with a generic localized error and discards provider logs.
- The page shows each service's last outcome, from a test or from real use (a job's first session, a read-aloud), with the time to the
  first answer. Outcomes are kept in the extension's data directory (`status.json`) for the settings they were for (a fingerprint of the
  key, the App ID, the model and the voice), so the check that saved a key is on the page once the extension restarts with it.

## Recognition

The `transcription` contribution `volc` meets the contract of [meeting-minutes.md](../assistant/meeting-minutes.md)
"The `transcription` extension point": `/transcription/volc/info` answers protocol 1 with `live`, `replay`, `interim` and
`exact_times` (and `speakers` while the model is 2.0, "Speakers"), and `setup: "key"` until a key is saved. A job is one WebSocket from the manager; the program stores nothing.
Sentence times are the service's own (every job's `ready` lists `exact_times`): an utterance's session milliseconds, mapped to
recording seconds from where the session's audio began. Audio a session skips without sending it (it fell out of the job's buffer
before its turn, `warning behind`) moves the two clocks apart; the mapping keeps the times after it right, and an utterance that runs
across such a skip ends where the audio it began in does.

The service: `wss://openspeech.bytedance.com/api/v3/sauc/<endpoint>`, a binary protocol (a 4-byte header: version, message type and
flags, serialization and compression; a sequence number; a payload size; a gzipped JSON request or audio), PCM16 16 kHz mono in
packets of 200 ms, the last one flagged with a negative sequence number. The request: `model_name: bigmodel`, punctuation and number
normalization on, `show_utterances`, no language (the service hears Chinese, English and dialects mixed, so every word stays in the
language it was said in, as the contract wants).

- **Live** (`bigmodel_async`, the optimized two-way endpoint, with `enable_nonstream`): the service answers as it hears, and once a
  sentence ends (its voice activity detection, 800 ms) recognizes it again with the non-streaming model and marks it `definite`. Each
  definite utterance not handed on yet is a `sentence` (its times the service's, mapped as above); the
  last one not definite is the `interim` caption. `ready` goes out once the first session started, so a refused key or a model not
  turned on ends the job at once (`upstream_forbidden`).
- **Sessions**: one at a time takes new audio. A session ends where the audio does at a `flush` (its last sentences, then `flushed`),
  a hole (`seek` forward), a pause of 3 s (the service ends a session that gets no packet for 8 s) and the job's `end`; it rolls over at
  the first pause after 20 minutes (at the latest after 25: the service documents no limit). The next one starts with the next audio.
  A session that drops is replaced at once, then after 2 and 4 s, from the end of its last sentence, out of the job's last minute of
  audio (`warning session_dropped`); a fourth failure in a row ends the job (its kind's code below; `upstream_failed` before
  `ready` is `upstream_unavailable`). A session that drops while it finishes (its audio all sent) is not replaced: its last seconds are left to the
  phone's own text and the final pass. Sentences go out in order: a session's wait while an earlier one is still open.
- **Pace**: audio goes to the service as it comes, a burst (the manager's backlog after `ready`) at most twice real time, counted in
  the audio a session was sent (a skip costs no time). `ack` follows what the sessions were sent, every 5 s of audio.
- **Replay** (`bigmodel_nostream`, the streaming-input endpoint: more accurate, results once the audio ends): windows of about five
  minutes, ended at the first half second of quiet after that (at the latest 30 s more), at a hole and at `end`, each one session, its
  audio at the job's `speed`. A window's utterances are its sentences, then `window`; a window with no text where the transcript of
  record had some (6 characters or more, and one per 5 s) is `kept: true`, so the hub's live text stays. In a meeting's final pass (it
  has a transcript of record) a window that fails is tried once more; a second failure ends the job (the manager tries the pass again).
  In a job with no transcript of record (an extension's, "Transcription for extensions" in extensions.md) a window that fails is tried
  three times (at once, then after 2 and 4 s); after the third it goes out as `kept: true`, which the manager hands the extension as a
  gap, and the job goes on (#8887). Failures still count in a row across windows: a fourth with no window getting through in between
  (a service that is down) ends the job. A window waiting to be tried again holds back the windows after it, so they go out in order.
  The final pass bills about the meeting's length again. A job that asks for speakers runs differently ("Speakers").
- **Hotwords** (`request.corpus.context`, `{"hotwords": [{"word": …}]}`): the job's glossary (the meeting's title and calendar title,
  its attendees, then the owner's glossary) with the titles (the first two terms when longer than 8 characters or with a space) moved
  last: names and the owner's own terms matter most. Live sessions take what fits in the service's 100 tokens (a Chinese or Japanese
  character one, a Latin word one per four letters), leaving out terms over 20 characters; replay takes up to 5000 terms. The glossary
  is spellings only.
- **Usage**: the sessions' `audio_info.duration`, summed, in `usage` every 30 s and before `done`.
- **Codes**: a refused key, a model not turned on or a voice not allowed is `upstream_forbidden`; the quota, concurrency or a busy
  service `upstream_busy`; no network `upstream_unavailable`; anything else `upstream_failed` (#13446: the manager passes the kind
  on to the phone, which says why and what to do). The service documents few of its refusals, so its words
  are read too (`classify`: "not granted" is a model not turned on, "quota" and "concurrency" busy); in recognition a refusal that
  names a speaker is about telling speakers apart, never a voice (`classifyASR`).
- **Diagnostics**: only verbose tests capture job and session diagnostics. Both packaged and built-in programs discard them
  so that a service error cannot echo credentials into logs.

### Speakers

A replay job whose `start` asks for speakers (`speakers: true`) and runs on a 2.0 model tells who is speaking (#23507). `/info`
lists `speakers` while the saved model is 2.0, and such a job's `ready` lists it too. On 1.0 the job runs as above, without labels.
The recording manager asks for it in a meeting's final pass and turns the labels into the meeting's speaker timeline
([meeting-minutes.md](../assistant/meeting-minutes.md) "Speakers from the final pass").

- **One session**: the whole recording goes to one session of `bigmodel_nostream` with `enable_speaker_info`,
  `ssd_version: "200"` and `result_type: "single"`, so one set of speaker ids holds for the meeting. The service tells at most 10
  speakers apart, and nothing says the ids of two sessions match, so they are treated as unrelated. The service documents no limit on
  a session's length. It ends a session that gets no packet for 8 s, which a hole no longer causes (below).
- **Results as they come**: each definite sentence not handed on yet is a `sentence` with `speaker: "<session>:<id>"` (the
  session's number and the service's `additions.speaker_id`, a string or a number). Sentences are told apart by their end times, so
  a service that sends every sentence again (`full`) reads the same as one that sends only new ones.
- **Holes**: a hole does not end the session. It is sent 3 s of silence and then the audio after the hole, with an anchor where
  that starts, so the times stay recording seconds.
- **Windows**: the job keeps them itself. One closes once its sentences span five minutes. A stretch of more than 30 s without a
  sentence is a window of its own, judged as a window without text: kept where the transcript of record has text there, so the live
  text stays. A drop closes the open window where the next session starts, and the end closes the last one. Windows follow on
  without gaps, and a sentence always goes out before its window, so the manager's resume point and progress work as with windows of
  their own sessions.
- **Drops**: a session that drops is replaced from the end of its last sentence, out of the job's last 15 minutes of audio, and its
  replacement has ids of its own. A session that handed on a sentence starts the failure count again. A restart point no longer held
  ends the job (`upstream_failed`) rather than skipping audio: the manager tries again from its last window, with the audio it
  keeps. A session that was sent audio and answers nothing for a minute counts as dropped.
- **Falling back**: when the service refuses the request itself (an error answering it, but not a busy service, one of its
  55xxxxxx codes or the network), the job asks again at once without `ssd_version`, then without speakers. Neither counts as a
  failure or changes the page. A failure with no progress since the previous one, or no sentence in the first 4 minutes of audio
  where the transcript of record has text, turns speakers off for the rest of the job: it goes on from there in windows, without
  labels. The text is never shorter for it.
- **The final result** is waited for a minute after the last packet, longer while results keep coming, at most 3.5 minutes.

## Synthesis

The `speech` contribution `volc` (`docs/extensions/extensions.md` "Speech"): `/speech/volc/info` → `{"protocol": 1, "rate": 24000}`,
with `setup: "key"` before a key and `"off"` while **Read Answers Aloud** is off; `POST /speech/volc/speak` reads the text in the
settings' voice with the service's one-way HTTP endpoint (`https://openspeech.bytedance.com/api/v3/tts/unidirectional`, `pcm` at 24
kHz): lines of JSON, each with a piece of base64 audio, ended by code `20000000`; streamed to the caller as they come. A text longer
than 300 characters goes in pieces cut at sentence ends (the endpoint documents no limit; its older one takes 1024 bytes). The resource
follows the voice: `seed-tts-2.0` for the 2.0 voices (`*_uranus_*`), `seed-tts-1.0` for any other.

The iPhone's use of it (a meeting answer said in this voice before the voice extension's or its own) comes with the app's part of #8712.

## Relation to #1229

#1229 is Volcengine's full-duplex realtime dialogue (Seeduplex) as an upstream of the voice extension: calls and meeting calls.
The new console's one key covers recognition, synthesis and Seeduplex, so the voice extension takes the key saved here: while this
built-in or its verified official successor is enabled with the speech grant and a new-console key, the manager hands it to the built-in voice extension as the `volc` upstream
(`PERSONA_VOICE_VOLC_CONFIG`, [voice.md](../assistant/voice.md) "5.11 Volcengine upstream"), and a call connects with nothing else set
up. An old console's App ID gives no upstream (its Access Token is not a realtime key). Saving another key, switching this extension
off or on, or setting an App ID restarts the voice extension with what it now has. This extension itself still does one-way speech only.

## Privacy

- Only a meeting recorded with **On the hub** sends audio to Volcengine, as it is recorded, and only once the owner turned
  **Use for Meeting Transcription** on (or chose it in Recording settings): installing or turning on the extension sends nothing. The hub
  deletes a meeting's audio once its minutes are written ([meeting-minutes.md](../assistant/meeting-minutes.md) "Gaps and the final pass"). Extensions granted `transcription` send their own audio through the same choice.
- Telling speakers apart ("Speakers") uses the same final-pass sessions and the same audio: nothing more is sent, and the hub
  keeps only who spoke when, never a voice feature (#23507).
- Reading an answer aloud sends its text to Volcengine.
- The key is never in a log, a reply, the repository or test data (tests use made-up keys with the stand-in service).

## Tests

- `server/extensions/volc`: the client against `volctest`, a stand-in written from the service's documentation independently of the
  client (its own framing): live jobs (captions, sentences and their recording times, flush, end, usage, the request and its hotwords),
  a dropped session replaced without a sentence said twice or out of order, a hole, a pause, refusals (`upstream_forbidden`,
  `no_upstream`), replay windows (kept ones; a failing window as a gap in an extension's job, a service that goes down, a final pass
  that still ends), the old console's headers, synthesis and its errors, the settings check (what it tries, its
  words), the page. Jobs with speakers (`speakers_test.go`): labels and their windows in one session; one session across a hole
  with the stand-in's no-packet timeout on; a drop with a new set of ids and no sentence lost or said twice; a refused request asked
  again without `ssd_version`, then without speakers, and a busy service not read as a refusal; sessions that fail before any
  progress, and one that stops answering; no sentence where the live pass had text; a quiet stretch kept where it had text; a restart
  point no longer held; and results recorded in the shape the service documents (`testdata/speakers`: only new sentences, every
  sentence again, ids as numbers and one missing).
- `server/internal/extmgr` `TestVolcSetup`, `TestVolcMeetingsSwitch`: the hub runs the real program (the test binary as `volc`) against
  the stand-in over a test-only Unix socket: off until turned on, needs setup without a key, a refused key not saved, a key checked, sealed
  and handed over, the transcription's `/info`, speech through the apps' forward, the page's title in the request's language, the switch
  and the assistant's choice.
- `server/internal/assistant` `TestMeetingTranscriptionChoice`.
- `server/internal/extmgr` `TestSpeechSetupMeetingsOffer`, `TestSpeechSetupCallsOffer`, `TestSpeechSetupWithoutAssistantAndForExtensions`: the offer as the
  extension and the choice change, in the request's language; the button's route (no key, a refused key, a key, turning it on
  for meetings); both routes refused to extension tokens; `server/internal/extwire`
  `TestSpeechSetupRoundTrip`: the fixtures.
- `TestVolcLegacyConsentAndLifecyclePostgres` exercises approval, disable, official handoff and both uninstall choices
  across restarts. `TestVolcBuiltinMarketHandoff` checks the signed package, stable recording pin and rollback.
- Nothing here calls the real service. A real check (latency, errors, which contribution transcribed) is done on a device once the owner
  has saved a key.
