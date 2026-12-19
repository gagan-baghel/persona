// Package aggregatecursor serves personal dashboards and clients with bounded, signed read-only changes across
// registered extension sources. It registers no route itself: a composition root supplies the
// assistant.aggregate_cursor switch, whose zero and default value is off.
//
//persona:layer application
package aggregatecursor
