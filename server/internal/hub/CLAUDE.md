# Hub

## Must

- Keep the hub limited to communication and lifecycle management. Forward business requests through the wire contracts.
- Put new business endpoints, tables and model calls in the owning manager (`assistant`, `devices` or `extmgr`).
- Keep the root package shrinking. Move helpers, planners and their tests into focused subpackages.

## Must Not

- Never import a manager or call a model from the hub.
- Never read or write another store's tables, even in a shared database. Ask the owner over the bus.

## Verify

Run from the repository root. The hub guards have individual names, so `go test ./internal/hub -run TestArchitecture`
alone skips them.

```sh
cd server &&
go test ./internal/archguard/... &&
go test ./internal/hub -run 'TestHub(AnswersOnlyItsOwnRoutes|DoesNotImportTheManager|CallsNoModel|StoreStaysSmall)' &&
go test ./internal/hub/storeguard -run TestStoresTouchTheirOwnTables
```

## Docs

- [Hub responsibilities and route guards](../../../docs/server/architecture.md#the-hub-is-only-a-communication-center)
- [Table ownership](../../../docs/server/server.md#migrations)
