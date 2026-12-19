package prompts

import "github.com/nwverse/persona/server/internal/proto"

// BackgroundRoundKind is the kind of round text with source starts when it is one the owner did not start, else "":
// supervision, another conversation's message, a patrol, a follow-up, or a task notice (proto.SourceNotice). Persona
// continuing the owner's own work (a usage limit that reset or moved it to a backup launcher, a wake for what it waits
// on: ContinuesOwnWork) is not one, as it is no background round in the apps ("Background rounds").
func BackgroundRoundKind(text string, source *proto.MessageSource) string {
	if source != nil && source.Kind == proto.SourceNotice && source.OwnerSubscribed {
		return ""
	}
	if source == nil || source.Kind == proto.SourceNotice {
		// Task notices and reports to a reporting conversation keep their
		// preemption behavior when the relay supplies explicit provenance.
		if in := ParseInjected(text); in != nil {
			if in.Kind == proto.InjectedTaskNotice {
				return proto.SourceNotice
			}
			if source != nil && in.Kind == proto.InjectedSystem && in.State == "supervise" {
				return proto.SourceSupervision
			}
		}
		return ""
	}
	switch source.Kind {
	case proto.SourceSupervision, proto.SourceConversation, proto.SourcePatrol:
		return source.Kind
	case proto.SourceFollowup:
		if ContinuesOwnWork(ParseInjected(text)) {
			return ""
		}
		return source.Kind
	}
	return ""
}

// BackgroundRounds follows a transcript's items in order and tells which belong to a background round: from a user
// line BackgroundRoundKind names, through the replies to it, up to the next user line. The zero value is outside any
// round.
type BackgroundRounds struct{ in bool }

// In reports whether it, the transcript's next item, belongs to a background round. Every item is passed in order,
// including the ones the caller then skips for other reasons, so a round is followed to its end.
func (r *BackgroundRounds) In(it proto.Item) bool {
	if it.Role == "user" && it.Kind == proto.KindText {
		r.in = BackgroundRoundKind(it.Text, ItemSource(it)) != ""
	}
	return r.in
}
