package proto

// FeatureMachineCapabilityManifest is the wire feature name advertised by the hub only while the
// default manager declares assistantwire.CapabilityMachineCapabilityManifest (and by nodes via
// nodeproto.MachineCapabilityManifest). It is intentionally not appended unconditionally to Features.
const FeatureMachineCapabilityManifest = "machine.capability_manifest"
