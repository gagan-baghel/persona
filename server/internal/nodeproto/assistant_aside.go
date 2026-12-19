package nodeproto

// AssistantAside: the node takes assistant.aside and assistant.aside_link (node/assistant_aside.go): it copies an
// assistant conversation for a read-only side chat (or gives its record) and runs the side with read-only built-in
// tools. The manager refuses a side chat on a computer whose node lacks it (409 aside_unsupported) rather than make a
// plain branch, which would be a second conversation with every tool.
const AssistantAside = "assistant_aside_v1"

func init() { Announced = append(Announced, AssistantAside) }
