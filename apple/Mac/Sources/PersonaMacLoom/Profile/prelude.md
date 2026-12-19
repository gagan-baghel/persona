# Persona prelude

Components every Persona Mac screen shares, so screens stay consistent with the design system's page, section, card,
row, pill, empty and error patterns (docs/design/DESIGN_SYSTEM.md):

- `Page(title, subtitle)` with `slot actions` and content: the page header and background.
- `SectionTitle(text)`, `Card { … }`, `Row(title, subtitle, trailing)` with `slot leading`.
- `Pill(text, tone)`: `tone` is `secondary`, `accent`, `green`, `orange` or `red`.
- `EmptyState(text)`, `ErrorBanner(text)`.

Screens reach the hub only through `import hub` (`hub.get`, `hub.post`, …) and the app through `import app`.
The host calls `on appear()` when a screen is shown, `on hubEvent(type, event)` for every event of the hub's socket and
sets the `params` slot (the route's parameters) before `appear`.
