// Package storeguard holds the hub's store and settings-key guard (store_tables_guard_test.go): what the hub and the
// managers ask of their stores touches only their own side's tables and settings keys. It lives here, not in the hub
// root, so the hub root package's tests do not grow: that package only shrinks.
//
//persona:layer testkit
package storeguard
