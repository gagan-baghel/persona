# Database migrations

## Must

- Add ordinary SQL to the owning track (`hub/` or `manager/`). Use `YYYYMMDDHHMMSS_<name>.sql` with a lowercase
  name and the current UTC second from `date -u +%Y%m%d%H%M%S`.
- Keep ordinary migrations expand-only so N-1 can still read and write. Put enum and JSON `CHECK` constraints
  in the migration that creates the table. Document genuinely opaque JSON with `opaque: <reason>`.
- Put breaking changes in immutable steps under the track's `controlled/` directory. Freeze the predecessor
  generation and prerequisite cutoff for each step. Commit the transform, assertion and receipt together.

## Must Not

- Never edit, rename or delete a committed migration. Add a new file for corrections.
- Never drop or rename columns, tighten constraints on existing tables or rewrite existing data in ordinary SQL.

## Verify

From the repository root, run all three checks against a fetched main branch.

```sh
python3 scripts/ci/migration_freeze.py --base origin/main &&
python3 scripts/ci/migration_contract_check.py --base origin/main &&
python3 scripts/ci/migration_enum_check.py
```

## Docs

- [Tracks and controlled migrations](../../../../docs/server/server.md#migrations)
- [N-1 migration rules](../../../../docs/operations/n1-compatibility.md#1-migration-gap-rules)
