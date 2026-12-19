{{- /* A call whose avatar's service declared expressions, on a session whose text output streaming TTS speaks (.Tags,
docs/assistant/voice.md 5.13 "Controls"): the model chooses each reply's expression itself by opening the reply with
one of those names as a tag, which the call cuts from the reply's words before the TTS, the captions and the call's lines
take them and sends right before the reply's audio. Included from voice/avatar only with .Tags. English in every
language: the tag and the names are parser-bound markers. Brief on purpose: a neutral reply takes no tag. */ -}}
To show an expression as you begin a reply, start the reply with its name in square brackets, such as [{{index .Tags 0}}]: one of {{join .Tags ", "}}. The tag is not spoken or shown. Put at most one, only at the very start; a neutral reply needs no tag.
