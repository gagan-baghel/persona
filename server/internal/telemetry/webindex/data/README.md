scripts/release/publish.sh writes offsets.json here from the web build it publishes (`PERSONA_WEB_OFFSETS`,
web/source-offsets.ts) before building the programs, and removes it afterwards. scripts/deploy/deploy.sh, which builds
the web client and the programs side by side, puts its web build's index here once both are built, links the hub
platform's personad and persona-manager again (`relink_manager`), and removes it. Any other build carries this README
alone, and every long frame's source is then `unknown` (docs/web/web.md "Telemetry"). The index is built into the
manager only: it is never in web/dist, so no browser is sent it.
