package update

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
)

// OfficialSigned says whether path already carries a certificate-backed designated requirement, not merely an ad-hoc
// cdhash. It deliberately does not select a particular team: that is the release publisher's trust policy, not proof
// by itself that this package is authentic. False off macOS. (Moved from internal/nodeupdate with the Mac signer,
// #26841.)
func OfficialSigned(ctx context.Context, path string) bool {
	return OfficialSignedBy(ctx, path, CodesignRequirement, CodesignVerify)
}

// OfficialSignedBy is OfficialSigned with codesign's two runs given: requirement prints path's designated
// requirement, verify checks its signature (a caller's tests replace them).
func OfficialSignedBy(ctx context.Context, path string, requirement func(context.Context, string) ([]byte, error),
	verify func(context.Context, string) error) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	out, err := requirement(ctx, path)
	if err != nil {
		return false
	}
	text := string(out)
	if !strings.Contains(text, "designated => identifier ") || !strings.Contains(text, "certificate") || strings.Contains(text, "cdhash") {
		return false
	}
	return verify(ctx, path) == nil
}

// CodesignRequirement prints path's designated requirement with /usr/bin/codesign.
func CodesignRequirement(ctx context.Context, path string) ([]byte, error) {
	return exec.CommandContext(ctx, "/usr/bin/codesign", "-d", "-r-", path).CombinedOutput()
}

// CodesignVerify checks path's signature strictly with /usr/bin/codesign.
func CodesignVerify(ctx context.Context, path string) error {
	return exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", path).Run()
}
