// Package tonecardadapt converts between tonecard and the tone-card contracts in assistantwire: it checks a set
// before it is saved, resolves the card for a place, derives a place's setting from its signals, names the speaker a
// surface fixes, and makes the bindings the first save starts with.
//
// Settings are derived without a model (tonecard.DeriveSetting): a group of at most 10 members, the owner included,
// can be familiar; a chat is familiar when the owner wrote in it on at least 3 of the last 30 days, or 5 where its
// reach is unknown; announcement and broadcast channels, external or cross-organisation chats, mail of unknown reach
// and chats of unknown shape are public and professional. A missing signal never makes a setting more casual.
//
//persona:layer adapter
package tonecardadapt
