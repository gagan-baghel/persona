# Office skill program

`personad office` and the `persona-office` skill use the same local command. The skill runs `cmd/office` directly, without a hub or node service. The built-in command uses the server's Go module; a nested `go.mod` here would hide it from the server build.

To stage the standalone source from the repository root, use an empty directory outside the checkout:

```sh
stage=$(mktemp -d)
cp -R server/extensions/office "$stage/office"
cd "$stage/office"
mv standalone.mod go.mod
mv standalone.sum go.sum
mv manifest.json persona-extension.json
export GOWORK=off
go test -mod=readonly -race ./...
go build -mod=readonly -o "$stage/office-cli" ./cmd/office
```

For a marketplace build, use the staged directory as `extensions/office` in a clean packaging checkout. Run `scripts/package.sh office` there. It builds `cmd/office` for each platform in `contributes.skills[].programs.office`.

For `personad extension pack`, first put those builds at the declared `assets/` paths in the staged directory. The packer includes assets but does not compile declarative skill programs. Each computer receives just its own build as `bin/office` (`bin/office.exe` on Windows).
