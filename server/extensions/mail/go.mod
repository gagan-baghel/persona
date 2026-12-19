module github.com/nwverse/persona/server/extensions/mail

go 1.25.0

require (
	github.com/emersion/go-imap/v2 v2.0.0-beta.8
	github.com/emersion/go-message v0.18.2
	github.com/emersion/go-sasl v0.0.0-20241020182733-b788ff22d5a6
	github.com/emersion/go-smtp v0.25.0
	github.com/nwverse/persona/sdk/go v0.0.0
)

require (
	golang.org/x/net v0.57.0
	golang.org/x/text v0.40.0 // indirect
)

replace github.com/nwverse/persona/sdk/go => ../../../sdk/go
