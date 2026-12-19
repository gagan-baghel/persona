package hub

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/lazyre"
)

var localWebShellID = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (h *Hub) openLocalWebShell(id string) *cachedWebShell {
	if !localWebShellID.MatchString(id) {
		return nil
	}
	shells, err := os.OpenRoot(filepath.Join(h.cfg.dir, "shells"))
	if err != nil {
		return nil
	}
	defer shells.Close()
	root, err := shells.OpenRoot(id)
	if err != nil {
		return nil
	}
	if st, err := root.Stat("index.html"); err != nil || !st.Mode().IsRegular() {
		root.Close()
		return nil
	}
	return &cachedWebShell{selector: "local/" + id, fs: root.FS(), tags: &rootTags{}, close: root.Close}
}
