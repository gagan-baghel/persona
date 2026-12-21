package program

import (
	gomail "github.com/emersion/go-message/mail"

	portable "github.com/nwverse/persona/server/extensions/mail"
)

func msgIDs(h gomail.Header, key string) []string { return portable.MsgIDs(h, key) }
func parseMsgIDTokens(s string) []string          { return portable.ParseMsgIDTokens(s) }
