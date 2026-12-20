// Quota-scope key composition. The node resolves the physical path (symlinks) and absolute-path
// admission; the opaque hashed scope itself is pure.

package usagequota

// ProfileScopeKey builds "<agent>:<sha256(physical directory)>" for a resolved absolute profile
// directory. The caller has already required the directory to be absolute and resolved symlinks.
func ProfileScopeKey(agent, physicalDir string) string {
	return agent + ":" + HashKey(physicalDir)
}
