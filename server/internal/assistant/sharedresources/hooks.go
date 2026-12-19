package sharedresources

// The shared resources' test hooks (#7891): what only the root's tests take of the component, because those tests
// still run the scheduled work queue through the whole Service (orchestration_policy_test.go seeds the definitions and
// a resource's mirror it reads). Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code and tests keep its unexported
// names; a hook production code could name by accident can never be deleted.

// DefinitionsSettingKey is the setting the resources' definitions are kept in, which a root test seeds.
const DefinitionsSettingKey = resourceDefinitionsKey

// MirrorSettingKey is the setting resource id's mirror of its external runner's queue is kept in, which a root test
// seeds.
func MirrorSettingKey(id string) string { return resourceMirrorKey(id) }
