package nodeproto

// CodexReadOnlyNetwork announces that the node runs Codex read-only turns in
// the native readOnly sandbox with networkAccess enabled (allowing loopback
// reporting to the node and read-only HTTPS access while disk writes remain
// kernel-denied) and approval policy "never". Older nodes omit this capability
// and keep their conservative non-networked read-only mapping.
const CodexReadOnlyNetwork = "codex_readonly_network_v1"

func init() { Announced = append(Announced, CodexReadOnlyNetwork) }
