module github.com/nwverse/persona/integrations/traex

go 1.24

require (
	github.com/nwverse/persona/integrations/codex-sdk-go v0.0.0
	github.com/nwverse/persona/integrations/runtime-sdk-go v0.0.0
)

replace github.com/nwverse/persona/integrations/codex-sdk-go => ../codex-sdk-go

replace github.com/nwverse/persona/integrations/runtime-sdk-go => ../runtime-sdk-go
