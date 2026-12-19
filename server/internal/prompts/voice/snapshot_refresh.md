{{- /* The bound conversation's snapshot told again within a session (#33179), on a dialect whose service takes context
without answering it (quietContextWire): after a result was told, so the model knows where things stand now. Data:
VoiceInstructions with the new Target; voice/target holds the framing. */ -}}
This is an update of what you know, not something to answer: say nothing about it now and do not call any tools because of it. It replaces the snapshot you were given before.

{{template "voice/target" .}}
