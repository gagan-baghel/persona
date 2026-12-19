package assistant

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/dispatchmatch"
	"github.com/nwverse/persona/server/internal/proto"
)

// hostDirs judges directories by hostDir on the machines s knows (by id, name or ssh alias), reading the machine list
// at most once, and only for an absolute directory. An unknown machine is judged without its home, which "~",
// /home/<name> and /Users/<name> still cover. The result is for one caller's goroutine.
func (s *Service) hostDirs(ctx context.Context) func(machine, dir string) bool {
	var devices []Device
	read := false
	return hostDirsOf(func() []Device {
		if !read {
			devices, read = s.devices(ctx), true
		}
		return devices
	})
}

// hostDirsIn is hostDirs on a machine list already read.
func hostDirsIn(devices []Device) func(machine, dir string) bool {
	return hostDirsOf(func() []Device { return devices })
}

func hostDirsOf(list func() []Device) func(machine, dir string) bool {
	homes := map[string][2]string{}
	return func(machine, dir string) bool {
		dir = strings.TrimSpace(dir)
		if !proto.NodeAbs(dir) { // "~" or nothing: no home needed
			return dispatchmatch.HostDir(dir, "", "")
		}
		machine = strings.TrimSpace(machine)
		h, ok := homes[machine]
		if !ok {
			if machine != "" {
				if m, found := machineNamed(list(), machine); found {
					h = [2]string{m.Home, m.HomeReal}
				}
			}
			homes[machine] = h
		}
		return dispatchmatch.HostDir(dir, h[0], h[1])
	}
}
