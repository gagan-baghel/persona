package proto

// AutoAllowOption is one "always allow" choice a connector write's card offers (Interaction.AutoAllowOptions, #30587).
// Scope is "conversation" (this assistant conversation) or "tool_target" (this action against Target across
// conversations); Duration is "conversation", "24h", "7d" or "forever". Target says what a tool_target rule pins, as
// "<argument>=<value>" ("" when the extension decides, Delegated). Delegated is true when the extension keeps the
// lease itself and re-checks every later call: the hub makes no rule of its own.
type AutoAllowOption struct {
	Scope     string `json:"scope"`
	Duration  string `json:"duration"`
	Target    string `json:"target,omitempty"`
	Delegated bool   `json:"delegated,omitempty"`
}

// AutoAllowChoice is the option the owner picked (Resolution.AlwaysAllow): its scope and duration, which must be one
// of the card's AutoAllowOptions.
type AutoAllowChoice struct {
	Scope    string `json:"scope"`
	Duration string `json:"duration"`
}

// Offered reports whether c is one of options.
func (c AutoAllowChoice) Offered(options []AutoAllowOption) (AutoAllowOption, bool) {
	for _, o := range options {
		if o.Scope == c.Scope && o.Duration == c.Duration {
			return o, true
		}
	}
	return AutoAllowOption{}, false
}
