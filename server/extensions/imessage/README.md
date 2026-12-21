# Messages connector and Mac reader

For maintainers packaging Messages, `manifest.json` describes the Manager connector and the Darwin reader. The connector keeps the `imessage` ID and reads the selected Mac through the host. The host checks the official provider, the owner's machine choice and sharing permissions. It assigns the archive source and owns the checkpoint. The connector only requests conversations with contacts and cannot send replies. The owner's Messages view can still read all conversations through the host.

The built-in adapter uses the same connector and reader. A running package with a live lease takes precedence for both direct `connector.*` and `plugin.node.call` requests.

## Offline build

Use Go 1.25 or later and SQLite with JSON output. From the repository root, run the tests with the synthetic Messages home and stage the package outside the checkout.

```sh
cd server/extensions/imessage
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local
go build -mod=readonly ./...
PERSONA_IMESSAGE_HOME="$PWD/reader/testdata/home" go test -mod=readonly -race -count=1 ./...
go list -mod=readonly -deps -test ./...
stage=$(mktemp -d)
cp manifest.json "$stage/persona-extension.json"
for arch in arm64 amd64; do
  for os in darwin linux; do
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -mod=readonly -o "$stage/bin/imessage-$os-$arch" ./cmd/imessage
  done
  CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -mod=readonly -o "$stage/node/imessage-node-darwin-$arch" ./cmd/imessage-node
done
```

The Manager embeds the read tool descriptions and schemas in `tools.json`. After changing the host prompts, regenerate the file from the `server` directory with `UPDATE_GOLDEN=1 go test -count=1 -run '^TestPackagedToolDescriptors$' ./internal/connector/conformance/imessagetest` and review the diff.
