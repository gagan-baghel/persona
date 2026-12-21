package localpath

import "testing"

func TestNormalizeWinLinkTarget(t *testing.T) {
	for _, tc := range []struct {
		in     string
		want   string
		wantOK bool
	}{
		{`\??\C:\Users\alice\.claude`, `C:\Users\alice\.claude`, true},
		{`\\?\C:\Users\alice\.persona`, `C:\Users\alice\.persona`, true},
		{`//?/C:/Users/alice/.persona`, `C:\Users\alice\.persona`, true},
		{`//./C:/Users/alice/.ssh`, `C:\Users\alice\.ssh`, true},
		{`\??\C:`, `C:\`, true},
		{`\\?\UNC\server\share\dir`, `\\server\share\dir`, true},
		{`//?/UNC/server/share/dir`, `\\server\share\dir`, true},
		{`\\?\UNC\?\C:\Users\alice\.ssh`, "", false},
		{`\\?\UNC\.\Volume{1234}\secret`, "", false},
		{`\??\Volume{1234-5678}\secret`, "", false},
		{`//./Volume{1234-5678}/secret`, "", false},
		{`\??\C:foo`, "", false},
		{`C:..\.ssh`, "", false},
		{`C:`, "", false},
		{`//?`, "", false},
		{`\??`, "", false},
		{`..\proj`, `..\proj`, true},
		{`\Users\alice\.claude`, `\Users\alice\.claude`, true},
	} {
		got, ok := NormalizeWinLinkTarget(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("NormalizeWinLinkTarget(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
	if !IsWinDriveRooted(`\Users\alice\.claude`) || !IsWinDriveRooted(`/Users/alice`) || IsWinDriveRooted(`\\server\share`) || IsWinDriveRooted(`..\proj`) {
		t.Fatal("IsWinDriveRooted classification failed")
	}
	if !isWinAbsPath(`C:\Users\alice`) || !isWinAbsPath(`\\server\share\dir`) || isWinAbsPath(`\Device\HarddiskVolume3\Users`) || isWinAbsPath(`..\proj`) {
		t.Fatal("isWinAbsPath classification failed")
	}
}
