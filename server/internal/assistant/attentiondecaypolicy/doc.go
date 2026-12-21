// Package attentiondecaypolicy turns notification ignore statistics into an
// opt-in suggestion or a reversible downgrade for ordinary P1 reminders.
// Urgent and system notices never enter the policy. It has no delivery quota,
// window counter or route of its own.
//
//persona:layer application
package attentiondecaypolicy
