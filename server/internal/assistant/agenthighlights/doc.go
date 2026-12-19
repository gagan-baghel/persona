// Package agenthighlights ranks eligible Agent sessions into explainable Highlights tiers.
//
// Needs you lists the sessions that wait on the owner first (a counted Needs you row, an unmuted awaits reply), then
// the owner's own unmuted sessions that stopped on an error or a restart, were last active less than a day ago and
// were not opened since. Focused scores the rest with half-life decay and lists the owner's own and pinned sessions
// before supervised and externally started sessions. An own session the owner messaged in the last three days stays
// in Focused however low it scores. Recently viewed is the folded fallback for quiet sessions opened in the last week.
//
//persona:layer core
package agenthighlights
