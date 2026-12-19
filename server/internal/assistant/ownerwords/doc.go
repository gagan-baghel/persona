// Package ownerwords keeps the owner's own words as a queue (docs/assistant/owner-utterances.md, #22402; the design is
// docs/design/proposals/owner-utterances.md): each line the owner wrote is kept once, the moment the manager learns of
// it, as a pending row of owner_utterances for a triage to sort later. Who wrote a line is not judged here: the two
// writers keep exactly what the rules already on main keep as the owner's words, and nothing else.
//
//   - A user line of a Persona conversation, when the chat search index reads it and keeps it as the owner's words
//     (searchtext.IndexText: not another session's, not Persona's own message to the model, not one it delivered for
//     someone else), and the weekly review would read it too (source.NotOwnerWords: no command, nothing injected). The
//     index's conversations leave out the health space.
//   - A message the owner's own app sent an Agent, when the manager's owner-input record keeps it (the hub's app route
//     from one of the owner's paired devices; no command, nothing carrying someone else's provenance).
//
// The text is masked for likely secrets (transcript.SanitizeShareText, the sharing scrubber) and clipped before it is
// stored. The rows stay in the manager's database: they are never pushed, never part of an event the apps receive,
// and no extension reads them; built-in modules read them through modapi.OwnerUtterancePort (Words.Port). The
// manager's root package only wires it (assistant/owner_agent_words.go): Host is all this package reads of it.
//
//persona:layer application
package ownerwords
