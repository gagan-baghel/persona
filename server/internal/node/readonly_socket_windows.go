//go:build windows

package node

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// allowReadonlyCodexSocket grants connection access to this socket alone. Windows
// AF_UNIX requires FILE_WRITE_DATA even to connect; granting a filesystem root
// would also allow project writes. Codex's elevated sandbox checks both its user
// group and the read-only capability SID persisted in CODEX_HOME/cap_sid.
func allowReadonlyCodexSocket(path, codexHome string) error {
	sid, err := readonlyCodexSID(codexHome)
	if err != nil {
		return err
	}
	group, _, _, err := windows.LookupSID("", "CodexSandboxUsers")
	if err != nil {
		return fmt.Errorf("find Codex sandbox group: %w", err)
	}
	return grantReadonlySocketData(path, sid, group)
}

func readonlyCodexSID(home string) (*windows.SID, error) {
	f, err := os.Open(filepath.Join(home, "cap_sid"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var caps struct {
		Readonly string `json:"readonly"`
	}
	if err := json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&caps); err != nil {
		return nil, fmt.Errorf("read Codex read-only capability: %w", err)
	}
	// Codex generates four random uint32 components under S-1-5-21. Reject
	// well-known or arbitrary trustee SIDs rather than granting a broad group.
	parts := strings.Split(caps.Readonly, "-")
	if len(parts) != 8 || strings.Join(parts[:4], "-") != "S-1-5-21" {
		return nil, fmt.Errorf("invalid Codex read-only capability SID")
	}
	for _, part := range parts[4:] {
		if _, err := strconv.ParseUint(part, 10, 32); err != nil {
			return nil, fmt.Errorf("invalid Codex read-only capability SID")
		}
	}
	return windows.StringToSid(caps.Readonly)
}

func grantReadonlySocketData(path string, capability, group *windows.SID) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Open the reparse point itself. Opening it normally follows the AF_UNIX
	// reparse point and fails with ERROR_CANT_ACCESS_FILE (1920).
	h, err := windows.CreateFile(p, windows.READ_CONTROL|windows.WRITE_DAC,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("open read-only tool socket ACL: %w", err)
	}
	defer windows.CloseHandle(h)
	var reparse [16 << 10]byte
	var returned uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_GET_REPARSE_POINT, nil, 0,
		&reparse[0], uint32(len(reparse)), &returned, nil); err != nil {
		return fmt.Errorf("verify read-only tool socket: %w", err)
	}
	const afUnixTag = 0x80000023
	if returned < 4 || binary.LittleEndian.Uint32(reparse[:4]) != afUnixTag {
		return fmt.Errorf("read-only tool endpoint is not an AF_UNIX socket")
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if acl == nil {
		return fmt.Errorf("read-only tool socket has no restrictive DACL")
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(capability)
	pin.Pin(group)
	entries := make([]windows.EXPLICIT_ACCESS, 0, 2)
	for _, sid := range []*windows.SID{capability, group} {
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.FILE_WRITE_DATA,
			AccessMode:        windows.GRANT_ACCESS,
			Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID,
				TrusteeType: windows.TRUSTEE_IS_UNKNOWN, TrusteeValue: windows.TrusteeValueFromSID(sid)},
		})
	}
	merged, err := windows.ACLFromEntries(entries, acl)
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION,
		nil, nil, merged, nil)
}
