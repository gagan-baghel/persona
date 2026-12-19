package noderunner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRecordedRootWindowsKeepsLengthError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 90))
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("LOCALAPPDATA", dir)
	if err := CheckSocketPaths(dir, "47000000-0000-4000-8000-0000000000a7"); !errors.Is(err, ErrSocketPathTooLong) {
		t.Fatalf("error=%v, want ErrSocketPathTooLong", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "run")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unusable root created state: %v", err)
	}
}

func TestPrivateWindowsDACL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if privateRoot(dir) {
		t.Fatal("directory with inherited DACL accepted")
	}
	if err := privatePath(dir, true); err != nil {
		t.Fatal(err)
	}
	if !privateRoot(dir) {
		t.Fatal("private directory rejected")
	}
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("directory still inherits the parent DACL")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// Windows reads the protected DACL back with SE_DACL_AUTO_INHERITED ("AI") set as well.
	want := "(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;SY)"
	if got := sd.String(); got != "D:P"+want && got != "D:PAI"+want {
		t.Fatalf("unexpected DACL: %s", got)
	}
}

// privateDirDescriptor judges the entries, owner and protection, not the SDDL spelling: any entry beyond the
// user's and SYSTEM's full access, or a different owner, inheritance or right, is refused.
func TestPrivateWindowsDescriptor(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := user.User.Sid.String()
	mine := "(A;OICI;FA;;;" + me + ")"
	system := "(A;OICI;FA;;;SY)"
	for _, c := range []struct {
		name, sddl string
		ok         bool
	}{
		{"as set", "O:" + me + "D:P" + mine + system, true},
		{"as read back", "O:" + me + "D:PAI" + mine + system, true},
		{"system first", "O:" + me + "D:PAI" + system + mine, true},
		{"no owner", "D:PAI" + mine + system, false},
		{"administrators own it", "O:BAD:PAI" + mine + system, false},
		{"not protected", "O:" + me + "D:AI" + mine + system, false},
		{"null DACL", "O:" + me + "D:PNO_ACCESS_CONTROL", false},
		{"empty DACL", "O:" + me + "D:P", false},
		{"only mine", "O:" + me + "D:PAI" + mine, false},
		{"mine twice", "O:" + me + "D:PAI" + mine + mine, false},
		{"everyone instead of SYSTEM", "O:" + me + "D:PAI" + mine + "(A;OICI;FA;;;WD)", false},
		{"extra everyone", "O:" + me + "D:PAI" + mine + system + "(A;OICI;FR;;;WD)", false},
		{"extra users", "O:" + me + "D:PAI" + mine + system + "(A;OICI;FA;;;BU)", false},
		{"extra authenticated users", "O:" + me + "D:PAI" + mine + system + "(A;OICI;FA;;;AU)", false},
		{"extra deny", "O:" + me + "D:PAI(D;OICI;FA;;;WD)" + mine + system, false},
		{"deny instead of allow", "O:" + me + "D:PAI(D;OICI;FA;;;WD)" + mine, false},
		{"inherited entries", "O:" + me + "D:PAI(A;OICIID;FA;;;" + me + ")(A;OICIID;FA;;;SY)", false},
		{"inherit only", "O:" + me + "D:PAI(A;OICIIO;FA;;;" + me + ")" + system, false},
		{"file entries", "O:" + me + "D:PAI(A;;FA;;;" + me + ")(A;;FA;;;SY)", false},
		{"generic all", "O:" + me + "D:PAI(A;OICI;GA;;;" + me + ")" + system, false},
		{"read only", "O:" + me + "D:PAI" + mine + "(A;OICI;FR;;;SY)", false},
	} {
		sd, err := windows.SecurityDescriptorFromString(c.sddl)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := privateDirDescriptor(sd, user.User.Sid); got != c.ok {
			t.Errorf("%s: privateDirDescriptor(%s) = %v, want %v", c.name, c.sddl, got, c.ok)
		}
	}
}

// A directory privatePath protected stops counting as private once its DACL grants anyone else anything, or
// inherits the parent's entries again.
func TestPrivateWindowsDACLRefusesBroaderAccess(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	base := "D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;SY)"
	for _, c := range []struct {
		name, sddl string
		info       windows.SECURITY_INFORMATION
	}{
		{"everyone", base + "(A;OICI;FR;;;WD)", windows.PROTECTED_DACL_SECURITY_INFORMATION},
		{"users", base + "(A;OICI;FA;;;BU)", windows.PROTECTED_DACL_SECURITY_INFORMATION},
		{"authenticated users", base + "(A;OICI;FA;;;AU)", windows.PROTECTED_DACL_SECURITY_INFORMATION},
		{"inherits again", base, windows.UNPROTECTED_DACL_SECURITY_INFORMATION},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "private")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := privatePath(dir, true); err != nil {
				t.Fatal(err)
			}
			if !privateRoot(dir) {
				t.Fatal("private directory rejected")
			}
			sd, err := windows.SecurityDescriptorFromString(c.sddl)
			if err != nil {
				t.Fatal(err)
			}
			acl, _, err := sd.DACL()
			if err != nil {
				t.Fatal(err)
			}
			if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|c.info, nil, nil, acl, nil); err != nil {
				t.Fatal(err)
			}
			if privateRoot(dir) {
				got, _ := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
				t.Fatalf("broader DACL accepted: %v", got)
			}
		})
	}
}

// A long data directory gets the short private mirror on the first attempt, records it and leaves no other
// pr-<hash> beside it.
func TestWindowsLongDataDirUsesItsMirror(t *testing.T) {
	base := socketTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("LOCALAPPDATA", base)
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 90))
	conv := "47000000-0000-4000-8000-0000000000a7"
	want := filepath.Join(base, mirrorName(conventionalRoot(dir)))
	if root, err := runnerRoot(dir, conv); err != nil || root != want || recordedRoot(dir, conv) != want {
		t.Fatalf("root=%q err=%v recorded=%q, want %q", root, err, recordedRoot(dir, conv), want)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(want) {
		t.Fatalf("mirror base holds %v, want only %s", entries, filepath.Base(want))
	}
}
