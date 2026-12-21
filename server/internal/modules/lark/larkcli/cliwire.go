package larkcli

// The adapter's configuration, values and error kinds live in the contract internal/cliwire; these names keep the
// package's code and callers compiling unchanged (#13404).

import (
	cli "github.com/nwverse/persona/server/extensions/lark/larkcli"
	"github.com/nwverse/persona/server/internal/cliwire"
)

type (
	AuthStatus           = cliwire.AuthStatus
	BotAppID             = cliwire.BotAppID
	Chat                 = cliwire.Chat
	ChatGroupFlag        = cliwire.ChatGroupFlag
	ChatList             = cliwire.ChatList
	ChatMember           = cliwire.ChatMember
	ChatMembers          = cliwire.ChatMembers
	ChatMemberTruncation = cliwire.ChatMemberTruncation
	ChatMemberType       = cliwire.ChatMemberType
	Comment              = cliwire.Comment
	CommentPage          = cliwire.CommentPage
	Config               = cliwire.Config
	ConfigInfo           = cliwire.ConfigInfo
	Document             = cliwire.Document
	Error                = cliwire.Error
	ErrorKind            = cliwire.ErrorKind
	MemberChatID         = cliwire.MemberChatID
	MemberOpenID         = cliwire.MemberOpenID
	Mention              = cliwire.Mention
	Message              = cliwire.Message
	MessagePage          = cliwire.MessagePage
	Profile              = cliwire.Profile
	Reply                = cliwire.Reply
	ReplyList            = cliwire.ReplyList
	ReplyPage            = cliwire.ReplyPage
	SearchOptions        = cliwire.SearchOptions
	Sender               = cliwire.Sender
	StateStore           = cliwire.StateStore
	WikiNode             = cliwire.WikiNode
	WikiNodeList         = cliwire.WikiNodeList
	WikiSpace            = cliwire.WikiSpace
	WikiSpaceList        = cliwire.WikiSpaceList
)

const (
	ChatGroupUnspecified   = cliwire.ChatGroupUnspecified
	ChatGroupTrue          = cliwire.ChatGroupTrue
	ChatGroupFalse         = cliwire.ChatGroupFalse
	ConnectorID            = cliwire.ConnectorID
	Expired                = cliwire.Expired
	KindExpired            = cliwire.KindExpired
	KindMissingPermission  = cliwire.KindMissingPermission
	KindNotInstalled       = cliwire.KindNotInstalled
	KindNotLoggedIn        = cliwire.KindNotLoggedIn
	KindBotNotInChat       = cliwire.KindBotNotInChat
	KindOther              = cliwire.KindOther
	KindRateLimited        = cliwire.KindRateLimited
	KindStalePageToken     = cliwire.KindStalePageToken
	KindTimeout            = cliwire.KindTimeout
	KindUnsupportedVersion = cliwire.KindUnsupportedVersion
	MinimumVersion         = cliwire.MinimumVersion
	MissingPermission      = cliwire.MissingPermission
	NotInstalled           = cliwire.NotInstalled
	NotLoggedIn            = cliwire.NotLoggedIn
	Other                  = cliwire.Other
	RateLimited            = cliwire.RateLimited
	Timeout                = cliwire.Timeout
	UnsupportedVersion     = cliwire.UnsupportedVersion
)

var (
	KindOf         = cliwire.KindOf
	NewError       = cliwire.NewError
	ReadAsMeScopes = cliwire.ReadAsMeScopes
)

// cliError is how the runner makes its errors (cliwire.NewError).
var cliError = cliwire.NewError

// The extension classifies the reply. Only the host produces the wire error
// and attaches allowlisted diagnostic fields.
type commandResult = cli.Result

func classifyFailure(result commandResult) *Error {
	diagnostic := cliwire.ParseDiagnostic(result.Stdout(), result.Stderr())
	kind, scopes := cli.ClassifyFailure(result, diagnostic != nil)
	if !kind.Valid() {
		return nil
	}
	return &Error{Kind: ErrorKind(kind.String()), MissingScopes: scopes, Diagnostic: diagnostic}
}
