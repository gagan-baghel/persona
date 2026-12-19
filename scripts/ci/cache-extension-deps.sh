#!/bin/bash
set -euo pipefail

# The server can select newer versions than the standalone Go 1.25 modules.
# Cache their own pins before archguard runs go list and go test offline.
for mod in server/extensions/*/go.mod; do
  GOWORK=off go -C "${mod%/*}" mod download
done
