package extmgr

import (
	"context"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
)

// The built-in voice extension stands in for an outdated official package (#28665). The official voice package
// (nwverse/persona-extensions, extensions/voice) is a port of internal/modules/voice pinned to a persona revision and
// published on its own cycle; a hub deploy changes only personad, and the installed package only changes when the
// official market publishes a newer version. The module records the package version that carries this build's voice
// code (builtinext.Voice.PackageVersion, internal/modules/voice/official_package.json). An installed official package
// below it runs older voice code than the hub's own (a meeting bot asking for a continuous meeting call got a
// push-to-talk one, and never spoke), so the host runs `personad voice` in the package's slot instead: the same row,
// settings, key and socket, the built-in's runtime and grants (the code is the hub's own, as before the owner's
// upgrade). Nothing is written: the package stays installed and upgrades from the market as any package does, and once
// its version reaches the record its own program runs again. The choice is made at each start of the extension's
// program: a hub restart or deploy, an upgrade of the package, a restart of the extension.

// voicePackageOlder says whether an installed official voice package of version installed carries older voice code
// than this build's (record, builtinext.Voice.PackageVersion): a package is published under exactly the version the
// record names at its port's source revision, so the record being newer means the package predates this code. With no
// record, never. An installed version this host cannot read as a version (malformed, or with build metadata, which a
// package version never has) counts as older; a pre-release counts as older than its own release (1.0.2-rc.1 than
// 1.0.2) and as newer than the release before (1.0.3-rc.1 than 1.0.2).
func voicePackageOlder(record, installed string) bool {
	return record != "" && extension.NewerVersion(record, installed)
}

// voiceStandIn is the extension to start in p's place: the built-in voice program under p's row when p is an
// installed official voice package older than this build's voice code (voicePackageOlder); nil to start p itself. Not
// for a package running elsewhere (attached sockets) or one the owner sandboxed (the built-in never runs in a sandbox;
// the sandbox state is read here once, and the caller does not confine a stand-in, hubExtension.standIn), nor on a
// build without the module.
func (ps *extensions) voiceStandIn(ctx context.Context, p *extension.Extension) *extension.Extension {
	if ps == nil || ps.h == nil || p == nil || p.Legacy != nil || p.Record.Remote != nil ||
		p.Record.Source != extension.SourceInstalled || p.Record.ID != voiceExtensionID {
		return nil
	}
	voice, ok := builtinext.VoiceExtension(ps.modules())
	if !ok || !voicePackageOlder(voice.PackageVersion, p.Record.Version) || !ps.isVoiceProvider(p) {
		return nil
	}
	if st := ps.sandboxOf(ctx, p); st.applies && st.Enabled {
		ps.logf("extension %s: the official package %s carries older voice code than this hub's (%s), but it is sandboxed, so it "+
			"runs as installed", p.Record.ID, p.Record.Version, voice.PackageVersion)
		return nil
	}
	m := voiceManifest(ps.h, voice, p.Record.ID, "")
	q := *p
	q.Full, q.Manifest, q.Dir = m, m.Without(p.Record.DisabledContributions), ""
	// The built-in's runtime and grants under the package's row: voiceSpec gives it what it gives the built-in.
	q.Record.Source, q.Record.Granted = extension.SourceBuiltin, m.Permissions
	ps.logf("extension %s: the installed official package %s carries older voice code than this hub's (it needs %s): "+
		"running the hub's built-in voice in its place until the package is updated", p.Record.ID, p.Record.Version, voice.PackageVersion)
	return &q
}

// voiceStandingIn says whether extension id's program running now is the built-in voice standing in for a package.
func (ps *extensions) voiceStandingIn(id string) bool {
	hp := ps.get(id)
	return hp != nil && hp.standIn.Load() && hp.proc != nil
}

// voiceUpstreamsID is the voice extension that is given the quota gateway's and Volcengine's upstreams (voiceSpec): the
// built-in's id, else the official package's while the built-in stands in for it; "" for none.
func (ps *extensions) voiceUpstreamsID() string {
	if ps.voiceID != "" {
		return ps.voiceID
	}
	if ps.voiceStandingIn(voiceExtensionID) {
		return voiceExtensionID
	}
	return ""
}
