# Speech setup fixtures

These samples pin `SpeechSetup` in `schema/wire/speech-setup.schema.json` (#23457; the answer of
`GET /api/v1/extensions/-/speech-setup`, documented in `docs/extensions/volcengine-speech.md`). The generated Go,
TypeScript and Swift types are produced from that schema by `scripts/gen/extension_schema.py`.

`setup.json` is `{"version": 1, "cases": [...]}`; each case holds `expected.setup`, one answer:

- `meetings_need_a_key`: meetings are not ready and the built-in Volcengine extension has no key: the offer has three
  steps (two with console links), asks for the key (`asks_key`, `key_title`) and says where the audio goes (`note`);
  calls are ready.
- `key_saved_but_meetings_use_another_service`: the key is saved but meetings use another service: the offer has no
  steps and its button asks for nothing; calls are not ready and the hub has nothing to recommend for them.
- `both_ready`: nothing to offer.

The words are the English the hub sends. `python3 scripts/test/test_wire_schema.py` checks the samples against the
schema and that every definition is reached; `cd server && go test ./internal/extwire -run TestSpeechSetupRoundTrip`
reads each case into the generated Go type and writes it back as the same JSON.
