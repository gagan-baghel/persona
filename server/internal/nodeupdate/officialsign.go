package nodeupdate

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/update"
)

const (
	officialSignTimeout = 5 * time.Second
)

// macAppBundleUpdate is the reason a launchd node inside a macOS .app bundle gives: replacing that single binary
// breaks the bundle seal. The hub translates it by this original text (devices-deploy.node_mac_app_bundle).
const macAppBundleUpdate = "Persona 后台服务位于 macOS .app 应用包内，不能原地替换单个二进制文件：请更新或重新安装完整的 Persona Link.app"

// officialRequirement and officialVerify are codesign's two runs behind OfficialSigned (tests replace them).
var (
	officialRequirement = update.CodesignRequirement
	officialVerify      = update.CodesignVerify
)

// OfficialSigned is update.OfficialSigned (moved there for the hub, #26841) with this package's runs.
func OfficialSigned(ctx context.Context, path string) bool {
	return update.OfficialSignedBy(ctx, path, officialRequirement, officialVerify)
}

// preserveOfficial keeps a certificate-backed signature already on a binary.
// A configured local certificate is not a license to replace another valid
// signature, and ad-hoc re-signing would break the release's permission grants.
func preserveOfficial(ctx context.Context, path string) bool {
	return OfficialSigned(ctx, path)
}

// InAppBundle reports whether path resides inside a macOS .app bundle directory.
func InAppBundle(path string) bool {
	return inAppBundle(path)
}

// inAppBundle reports whether path resides inside a macOS .app bundle directory.
func inAppBundle(path string) bool {
	if path == "" {
		return false
	}
	for dir := filepath.Dir(filepath.Clean(path)); ; {
		base := filepath.Base(dir)
		if len(base) > len(".app") && strings.HasSuffix(strings.ToLower(base), ".app") {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

var errOfficialSignature = errors.New("the official signed binary did not verify")
