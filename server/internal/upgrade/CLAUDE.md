# Upgrade policy

Start with [doc.go](doc.go) and `TestUpgradeInventory`. Change the owning declaration and review the
snapshot printed by `TestReleasePolicySnapshot`. Keep decisions and bilingual text in [release_policy.go](release_policy.go).

- Preserve N-1, format 1 and generation 1 reads and writes on both tracks during bridge preparation.
- Never combine a higher `MinClientProtocol` or `MinAppBuild` with a higher database read or write minimum
  or a new or advancing cutover in one PR or stable release.
- Call `db.ApplyControlledMigration` only from `internal/upgrade` after preflight and explicit permission.

## Maintenance procedures

1. **Add an incompatible step.** Append immutable SQL and register the step in `db.MigrationSteps`.
   Check the catalog freeze, multi-hop planning and fresh versus upgraded schemas. Leave activation off.
2. **Deprecate an interface or field.** Register providers, consumers and conditions in [retirements.json](testdata/retirements.json).
   Mark the adapter with `Deprecated:` and its ID. Follow the [retirement checks](../../../docs/protocol/rolling-upgrade-compatibility.md#retirement-checks).
3. **Raise the client minimum.** Verify bridge adoption, five-client coverage, signed links, refusal and
   recovery. Change the floor in `proto` separately and check against the previous stable snapshot.
4. **Publish a bridge or activate a cutover.** Follow the [release checklist](../../../docs/operations/hub-update.md#bridge-stable-release-readiness-checklist).
   Use `bridge=self` and the same plan for manifest and verify. Pin the anchor only after N-1 acceptance.
   Activate later with `bridge=required`, dedicated review, a [recovery drill](../../../docs/operations/testing.md#controlled-upgrade-cutover-drill),
   stopped writers, a full backup and per-step permission.

## Verify

From the repository root, use a disposable `PERSONA_TEST_DATABASE_URL` with database creation privileges
and matching PostgreSQL tools on PATH.

```sh
(
  set -e
  cd server
  go test -count=1 -v ./internal/upgrade -run '^Test(UpgradeInventory|Retirement)'
  UPGRADE_AUDIT_MIN_CLIENT=2 go test -count=1 -v ./internal/upgrade -run '^TestRetirementInventory$'
  go test -count=1 -race ./internal/upgrade/...
  go test -count=1 ./cmd/personad -run '^TestRelease'
  go test -count=1 ./internal/archguard -run 'TestUpgradeImports|TestControlledMigration|TestContractsArePure'
)
```
