package boundthread

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Owner identifies the owner independently of the viewing device. The zero Owner is invalid.
type Owner struct{ owner string }

// ManagerID identifies the manager serving the installation. The zero ManagerID is invalid.
type ManagerID struct{ managerID string }

// Installation distinguishes reinstallations of the same package. The zero Installation is invalid.
type Installation struct{ installation string }

// Extension is the canonical package identity, not an alias. The zero Extension is invalid.
type Extension struct{ extension string }

// Scope names a declared object kind. The zero Scope is invalid.
type Scope struct{ scope string }

// ObjectRef is the stable opaque reference, never a per-action focus. The zero ObjectRef is invalid.
type ObjectRef struct{ objectRef string }

func (value Owner) Wire() string        { return value.owner }
func (value ManagerID) Wire() string    { return value.managerID }
func (value Installation) Wire() string { return value.installation }
func (value Extension) Wire() string    { return value.extension }
func (value Scope) Wire() string        { return value.scope }
func (value ObjectRef) Wire() string    { return value.objectRef }

// Namespace comes exclusively from the host. The zero Namespace is invalid.
type Namespace struct {
	owner        Owner
	manager      ManagerID
	installation Installation
}

func ParseNamespace(owner, manager, installation string) (out outcome.Of[Namespace, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, strings.TrimSpace(owner) != "", "boundthread.owner.empty", "owner")
	parts = wrong(parts, strings.TrimSpace(manager) != "", "boundthread.manager.empty", "manager")
	parts = wrong(parts, strings.TrimSpace(installation) != "", "boundthread.installation.empty", "installation")
	if len(parts) != 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Namespace{owner: Owner{owner}, manager: ManagerID{manager}, installation: Installation{installation}})
}

// Object identifies a declared target within an installation. The zero Object is invalid.
type Object struct {
	extension Extension
	scope     Scope
	objectRef ObjectRef
}

func ParseObject(extension, scope, reference string) (out outcome.Of[Object, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, strings.TrimSpace(extension) != "", "boundthread.extension.empty", "extension")
	parts = wrong(parts, strings.TrimSpace(scope) != "", "boundthread.scope.empty", "scope")
	parts = wrong(parts, strings.TrimSpace(reference) != "", "boundthread.reference.empty", "objectRef")
	if len(parts) != 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Object{extension: Extension{extension}, scope: Scope{scope}, objectRef: ObjectRef{reference}})
}

// Key identifies a single binding across devices and page changes. The zero Key is invalid.
type Key struct {
	namespace Namespace
	object    Object
}

func NewKey(namespace Namespace, object Object) (out outcome.Of[Key, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, namespace != (Namespace{}), "boundthread.namespace.missing", "namespace")
	parts = wrong(parts, object != (Object{}), "boundthread.object.missing", "object")
	if len(parts) != 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Key{namespace: namespace, object: object})
}

type KeyVisitor interface {
	VisitNamespace(Owner, ManagerID, Installation)
	VisitObject(Extension, Scope, ObjectRef)
}

func (key Key) Accept(visitor KeyVisitor) {
	if key == (Key{}) {
		defect.Raise("boundthread.Key.Accept", "the zero Key")
	}
	visitor.VisitNamespace(key.namespace.owner, key.namespace.manager, key.namespace.installation)
	visitor.VisitObject(key.object.extension, key.object.scope, key.object.objectRef)
}
