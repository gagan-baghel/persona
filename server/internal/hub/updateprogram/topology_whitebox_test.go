package updateprogram

import "testing"

func TestDarwinNodeSharesParsing(t *testing.T) {
	const target = "/shared program/personad"
	const child = "  23    19 /shared program/personad node --stdio\n"
	const assistant = "  19     1 /shared program/persona-manager assistant\n"
	for _, test := range []struct {
		processes string
		exclusive bool
	}{
		{child + assistant, true},
		{"  19     1 /shared program/personad assistant\n" + child, true},
		{child + "  19     1 sshd\n" + "  20     1 /shared program/personad assistant\n", false},
		{child + assistant + "  24     1 /shared program/personad node --attach --supervised\n", false},
		{assistant + "  24    19 /shared program/personad node --stdio --attach\n", false},
		{"  24     1 /shared program/persona-node node --attach\n", true},
	} {
		if got := NoDarwinNodeShares(target, test.processes); got != test.exclusive {
			t.Errorf("%q: exclusive = %t, want %t", test.processes, got, test.exclusive)
		}
	}
}
