// Package utterance keeps the owner's own words as a queue (docs/assistant/owner-utterances.md): where each line
// arrived, through which channel, whose words its record says they are, and how a triage sorted it.
//
// Who wrote a line is not decided here: the manager keeps only lines its source rule judged the owner's (the chat
// search index's for Persona's conversations, the owner-input record for the app's sends to an Agent), and this
// package holds what that rule said. Its own rules are the shape of a stored line (a place, a time, a channel, a source
// and words, every one present), the shape of a triage (a verdict with its reason, the model and the prompt version
// that made it), and the window and page size a reader asks for.
//
//persona:layer core
package utterance
