package owndb

// Test hooks: what the root package's tests still reach of the package. The root's TestOwnDatabaseNames stays in its
// owndb_test.go, the one path scripts/compatibility-identifiers.json registers for the legacy name it checks; it goes
// with the hook once that test can move. Production code never calls a hook (archguard's componentHooks).

// OwnDatabaseName is the second database's name in the hub's Postgres server for the hub's database at shared.
func OwnDatabaseName(shared string) string { return ownDatabaseName(shared) }
