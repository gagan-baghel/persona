// Package capability says what a session may do without asking: one closed ladder of levels from low to high,
// readonly, workspace and full, an outbound switch beside it, and
// Decide, which settles a card a session raises from its level alone. Within its level a card is allowed and never
// becomes a card; past a read-only level a write is refused with its reason and never becomes a card either; anything
// else is left to the card's route.
//
// Decide reads the session's resolved level only: never how the session was started, nor whether a to-do or a plan
// holds it.
//
//persona:layer core
package capability
