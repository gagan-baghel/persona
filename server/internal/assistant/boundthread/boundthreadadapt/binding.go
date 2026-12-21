// Package boundthreadadapt translates the host's verified target and the manager's binding row.
//
//persona:layer adapter
package boundthreadadapt

import (
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/boundthread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func Target(owner, manager, installation, extension string, intent wire.ConversationIntent) (out outcome.Of[boundthread.Key, boundthread.Fail]) {
	namespace, failure := outcome.Unpack(boundthread.ParseNamespace(owner, manager, installation))
	if failure != nil {
		return out.Err(failure)
	}
	object, failure := outcome.Unpack(boundthread.ParseObject(extension, intent.Scope.String(), intent.ObjectRef.String()))
	if failure != nil {
		return out.Err(failure)
	}
	return boundthread.NewKey(namespace, object)
}

// Record is the exact lookup key. A focus, prompt or presentation never changes it.
type Record struct {
	OwnerScope, ManagerScope, InstallationScope, ExtensionID, ScopeKind, ObjectRef string
}

func Present(status boundthread.Status, root *assistantwire.SessionRef, revision int64) extwire.UIConversationBinding {
	body := extwire.UIConversationBinding{Status: extwire.UIConversationStatus(status.Wire()), Revision: revision}
	if root != nil {
		body.Conversation = &extwire.UIConversationRef{Machine: wireids.MachineID(root.MachineID), Session: wireids.SessionID(root.SessionID)}
	}
	return body
}

type lookup struct{ key Record }

func (writer *lookup) VisitNamespace(owner boundthread.Owner, manager boundthread.ManagerID, installation boundthread.Installation) {
	writer.key.OwnerScope, writer.key.ManagerScope, writer.key.InstallationScope = owner.Wire(), manager.Wire(), installation.Wire()
}

func (writer *lookup) VisitObject(extension boundthread.Extension, scope boundthread.Scope, reference boundthread.ObjectRef) {
	writer.key.ExtensionID, writer.key.ScopeKind, writer.key.ObjectRef = extension.Wire(), scope.Wire(), reference.Wire()
}

func Lookup(key boundthread.Key) Record {
	var writer lookup
	key.Accept(&writer)
	return writer.key
}

func Resolve(raw string, root assistantwire.SessionRef, archived bool) (out outcome.Of[boundthread.Status, boundthread.Fail]) {
	status, failure := outcome.Unpack(boundthread.ParseStatus(raw))
	if failure != nil {
		return out.Err(failure)
	}
	conversation := boundthread.ConversationAvailable()
	if root.MachineID == "" || root.SessionID == "" {
		conversation = boundthread.ConversationMissing()
	} else if archived {
		conversation = boundthread.ConversationArchived()
	}
	return out.Ok(status.Resolve(conversation))
}
