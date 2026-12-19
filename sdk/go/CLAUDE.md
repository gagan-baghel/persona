# Go extension SDK

- Reuse existing methods and permission scopes. Keep domain algorithms in extensions.
- A new public SDK method, hub RPC, permission or contribution capability must serve two independent
  production domains. Cite a production call site or manifest for each and expose only what they share.
- Use logical IDs for assets. Never expose host paths, database handles or internal service objects.
- Preserve released wire contracts. Add optional fields and test older peers in both directions.
  Follow the [retirement checks](../../docs/protocol/rolling-upgrade-compatibility.md#retirement-checks)
  before removing compatibility.

See [Extension admission](../../docs/extensions/extensions.md#extension-admission).
