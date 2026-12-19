package node

func (orcaLocal) ResumeThread(pid int) (string, error) {
	argv, err := orcaUpdateArgv(pid)
	if err != nil {
		return "", err
	}
	_, thread := updateRemoteResume(argv)
	return thread, nil
}

// orcaUpdateArgv reads a process's kernel argv for the update inventory's Orca read (tests swap in a fake table).
var orcaUpdateArgv = updateProcessArgv

// orcaUpdateRead: Orca is one of the configured hosts, so the update inventory reads it (SnapshotForUpdate), its chats
// included.
func (n *Node) orcaUpdateRead() bool {
	if n.hosts == nil {
		return false
	}
	for _, h := range n.hosts.All() {
		if _, ok := h.(*orcaHost); ok {
			return true
		}
	}
	return false
}
