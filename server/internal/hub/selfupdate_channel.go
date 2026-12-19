package hub

import (
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/update"
)

// Stable and beta are two GitHub feeds, not different names for web-dev.
// The latter is an operator-configured private source and remains unchanged.
func (u *updater) betaLocked() bool { return u.settings.Source == update.ChannelBeta }

func (u *updater) channelLocked() string {
	if u.betaLocked() {
		return update.ChannelBeta
	}
	return update.ChannelStable
}

func (u *updater) selectedBeta() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.betaLocked()
}

type releaseTarget struct {
	channel  string
	beta     bool
	cacheDir string
	source   updateSource
}

// releaseSourceLocked chooses the feed for one release operation with u.mu held.
// For beta it returns the pointer feed whose manifest identifies the immutable
// prerelease tag, so later prereleases cannot change files after a check.
func (u *updater) releaseSourceLocked() (updateSource, error) {
	s := u.h.updateSource()
	if !u.betaLocked() || s.url == "" {
		return s, nil
	}
	feed, err := update.BetaFeed(s.url)
	if err != nil {
		return updateSource{}, err
	}
	s.url = feed
	return s, nil
}

// releaseTargetLocked snapshots the selected release channel, feed source, and
// Android cache subdirectory atomically under u.mu.
func (u *updater) releaseTargetLocked() (releaseTarget, error) {
	t := releaseTarget{
		channel: u.channelLocked(),
		beta:    u.betaLocked(),
	}
	if t.beta {
		t.cacheDir = "beta"
	}
	s, err := u.releaseSourceLocked()
	if err != nil {
		return t, err
	}
	t.source = s
	return t, nil
}

func (u *updater) releaseTarget() (releaseTarget, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.releaseTargetLocked()
}

// installSource keeps both the hub and the optional node packages on the same
// immutable beta tag after a candidate was selected.
func (u *updater) installSource(m *update.Manifest) (updateSource, error) {
	u.mu.Lock()
	beta := u.betaLocked()
	s, err := u.releaseSourceLocked()
	u.mu.Unlock()
	if err != nil || !beta || s.url == "" {
		return s, err
	}
	pinned := update.BetaReleaseBase(s.url, m)
	if pinned == "" {
		return updateSource{}, errInvalidBetaVersion
	}
	s.url = pinned
	return s, nil
}

var errInvalidBetaVersion = i18n.Err("hub-selfupdate.err_beta_channel")
