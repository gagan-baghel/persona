package assistantwire

// CompactionProfile has an unknown zero value for peers predating the contract.
type CompactionProfile struct{ name string }

func DeliveryProfile() CompactionProfile                 { return CompactionProfile{"ops_delivery"} }
func DiscussionProfile() CompactionProfile               { return CompactionProfile{"open_discussion"} }
func (p CompactionProfile) Known() bool                  { return p == DeliveryProfile() || p == DiscussionProfile() }
func (p CompactionProfile) MarshalText() ([]byte, error) { return []byte(p.name), nil }
func (p *CompactionProfile) UnmarshalText(b []byte) error {
	*p = CompactionProfile{string(b)}
	if !p.Known() {
		*p = CompactionProfile{}
	}
	return nil
}

func (p CompactionProfile) Budget() int {
	if p == DiscussionProfile() {
		return 10240
	}
	return 4096
}
