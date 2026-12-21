package wire

// NamesProgress is the stored progress of the sender-name backfill.
type NamesProgress struct {
	Scans   map[string]*MemberScan `json:"scans,omitempty"`   // chat id -> its member list scan
	Contact map[string]int64       `json:"contact,omitempty"` // open id -> when contact/v3 had no name for it (Unix s)
	Message map[string]int64       `json:"message,omitempty"` // sender id -> when its sample message carried no name
	Mention map[string]int64       `json:"mention,omitempty"` // chat id + "\x00" + hour -> when a mention scan there ended
}

// MemberScan is one chat's member list scan across rounds.
type MemberScan struct {
	Next  string   `json:"next,omitempty"`
	Pages int      `json:"pages,omitempty"`
	Done  bool     `json:"done,omitempty"`
	Seen  []string `json:"seen,omitempty"` // sorted sender ids every page read since At was checked for
	At    int64    `json:"at"`             // when the scan started (Unix s)
}
