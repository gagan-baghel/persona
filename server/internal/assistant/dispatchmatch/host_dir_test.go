package dispatchmatch

import "testing"

func TestHostDir(t *testing.T) {
	for _, tc := range []struct {
		dir, home, real string
		want            bool
	}{
		{dir: "~", want: true},
		{dir: "~/", want: true},
		{dir: "/", want: true},
		{dir: "/home", want: true},
		{dir: "/home/alice", want: true},
		{dir: "/home/alice/", want: true},
		{dir: "/Users/me", want: true},
		{dir: "/root", want: true},
		{dir: "/tmp", want: true},
		{dir: "/var/tmp/", want: true},
		{dir: `C:\`, want: true},
		{dir: `c:\users`, want: true},
		{dir: `C:\Users\Alice\`, want: true},
		{dir: `\\server\share`, want: true},
		{dir: "/data/u", home: "/data/u", want: true},
		{dir: "/mnt/real/u", home: "/home/u", real: "/mnt/real/u", want: true},
		{dir: `D:\Profiles\Me`, home: `d:\profiles\me`, want: true},
		{dir: ""},
		{dir: "code"},
		{dir: "~/code"},
		{dir: "/home/alice/src/app"},
		{dir: "/home/alice/.persona/scratch/todo_123"},
		{dir: "/Users/me/code"},
		{dir: "/tmp/build"},
		{dir: "/opt/ops"},
		{dir: "/code/app"},
		{dir: "/data/u/app", home: "/data/u"},
		{dir: `C:\Users\Alice\code`},
		{dir: `D:\work`},
		{dir: `\\server\share\team`},
	} {
		if got := HostDir(tc.dir, tc.home, tc.real); got != tc.want {
			t.Errorf("HostDir(%q, %q, %q) = %v, want %v", tc.dir, tc.home, tc.real, got, tc.want)
		}
	}
}
