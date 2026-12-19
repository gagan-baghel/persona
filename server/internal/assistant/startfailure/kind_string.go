package startfailure

import "github.com/nwverse/persona/server/internal/assistantwire"

// KindString projects a classified fact onto the stable launcher-error kind vocabulary
// (assistantwire.LauncherErrorKind's values). The assistant root keeps the same projection under its old
// ErrKind* names; neutral turn-error classifiers use this directly.
func KindString(f Fact) string {
	switch {
	case f.Is(KindTerminalMissing()):
		return string(assistantwire.LauncherErrorNotInTerminal)
	case f.Is(KindAgyStartTimeout()), f.Is(KindTimeout()):
		return string(assistantwire.LauncherErrorTimeout)
	case f.Is(KindSignedOut()), f.Is(KindAuth()):
		return string(assistantwire.LauncherErrorAuth)
	case f.Is(KindOnboarding()):
		return string(assistantwire.LauncherErrorOnboarding)
	case f.Is(KindUsageLimit()):
		return string(assistantwire.LauncherErrorUsageLimit)
	case f.Is(KindUpstreamUnavailable()):
		return string(assistantwire.LauncherErrorUpstream)
	case f.Is(KindModelRoute()):
		return string(assistantwire.LauncherErrorModelRoute)
	case f.Is(KindCLIOutdated()):
		return string(assistantwire.LauncherErrorCLIOutdated)
	}
	return string(assistantwire.LauncherErrorOther)
}
