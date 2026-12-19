# Optional server modules

- Keep Core independent of modules. Register them in the composition root and use only the
  [declared manifest and module API](../../../docs/architecture/core-and-modules.md#the-module-contract).
- Even permanent built-ins such as `task-workspace` keep a thin `modapi` boundary, a runtime switch
  and support for `persona_core_only` builds. Keep one writer for each dataset.
- Verify both the disabled and trimmed cases. Withdraw routes, tools and jobs while keeping
  existing data readable. Re-enabling must resume work without duplicating it.
- The `internal_temp` inventory of legacy implementations can only shrink. Never add a temporary
  module for a new feature. Follow [Extension admission](../../../docs/extensions/extensions.md#extension-admission).
