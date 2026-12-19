// Package privacy decides whether outbound text from a conversation needs the owner's confirmation before leaving
// Persona.
//
// A text carries its own tagged categories plus its source space's default categories; when tagging times out or fails,
// every registered space uses only its default categories (never the conversation's accumulated categories). Handing
// work to a caller's own custody descendant stays inside the privacy boundary, while a space whose default categories
// already require confirmation (such as health) or an unknown space confirms every hand-off.
//
//persona:layer core
package privacy
