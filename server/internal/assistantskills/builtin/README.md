# Built-in skills

Each subdirectory is a skill shipped with personad. Include only what Persona may redistribute (the license permits it, and we wrote it), and register it in `Redistributable` in `embed.go` (`TestBuiltinsAreRedistributable` enforces that). Skills copied from elsewhere that cannot be redistributed (for example a Lark gateway skill) live in the user's own space `~/.persona/skills/` (`docs/operations/hub-update.md`, "Skills move out of the binary"); the repository's copies are under `skills/`.
