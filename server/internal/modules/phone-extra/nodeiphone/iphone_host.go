package nodeiphone

// The iphone program's host on a real computer: the pairing records and the bridge's sessions of internal/iphone
// (docs/extensions/iphone.md), seen through iphoneHost.

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/modules/phone-extra/iphone"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func init() { iphones = iphoneSessions{iphone.Default} }

// iphoneSessions is iphoneHost over the node's iphone.Manager. It asks m each time: iphone.Default makes the manager
// (and reads its directory) only once something asks about iPhones.
type iphoneSessions struct{ m func() *iphone.Manager }

// iphoneBridgeSeen is the last successful answer of Bridge, kept a while for the same manager and binary file:
// finding the bridge runs it (its version), and the manager asks for the status every few seconds while the app waits
// on a pairing. Negative and errored probes are never cached so installs, upgrades, removals, and transient canceled
// contexts take effect immediately.
var iphoneBridgeSeen struct {
	sync.Mutex
	at      time.Time
	mgr     *iphone.Manager
	path    string
	stat    os.FileInfo
	version string
}

const iphoneBridgeFresh = 30 * time.Second

func sameBridgeFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

// Bridge: installed, and its version ("persona-iphone-bridge 0.1.0 (wire 1)" says 0.1.0).
func (s iphoneSessions) Bridge(ctx context.Context) (bool, string) {
	m := s.m()
	seen := &iphoneBridgeSeen
	seen.Lock()
	defer seen.Unlock()

	curPath, findErr := iphone.FindBridge()
	var curStat os.FileInfo
	if findErr == nil {
		curStat, findErr = os.Stat(curPath)
	}
	if findErr == nil && seen.mgr == m && seen.path == curPath && sameBridgeFile(seen.stat, curStat) && time.Since(seen.at) < iphoneBridgeFresh {
		return true, seen.version
	}

	b := m.Bridge(ctx)
	version := b.Version
	if f := strings.Fields(version); len(f) >= 2 {
		version = f[1]
	}
	if !b.Installed || b.Error != "" {
		seen.at, seen.mgr, seen.path, seen.stat, seen.version = time.Time{}, nil, "", nil, ""
		return b.Installed, version
	}
	afterStat, afterErr := os.Stat(b.Path)
	if findErr == nil && afterErr == nil && b.Path == curPath && sameBridgeFile(curStat, afterStat) {
		seen.at, seen.mgr, seen.path, seen.stat, seen.version = time.Now(), m, b.Path, afterStat, version
	} else {
		seen.at, seen.mgr, seen.path, seen.stat, seen.version = time.Time{}, nil, "", nil, ""
	}
	return true, version
}

// Devices are the manager's devices as links. Their network addresses stay on this computer.
func (s iphoneSessions) Devices(ctx context.Context) []iphoneLink {
	devices := s.m().Devices(ctx)
	out := make([]iphoneLink, 0, len(devices))
	for _, d := range devices {
		out = append(out, iphoneLink{ID: d.UDID, Name: d.Name, ProductType: d.ProductType, IOS: d.OSVersion, Paired: d.Paired,
			USB: d.USB, State: d.State, Transport: d.Transport, ErrorCode: d.LastErrorCode, Info: d.Info, DeveloperMode: d.DeveloperMode,
			AutoPrepare: d.AutoPrepare})
	}
	return out
}

// Call is the session's call, its error as an *rpc.Error with the session's code, and whether the operation was sent
// when the session can tell (a bridge's own answer leaves that to its code, iphoneStepErr).
func (s iphoneSessions) Call(ctx context.Context, device, op string, args json.RawMessage) (json.RawMessage, error) {
	out, err := s.m().Call(ctx, device, op, args)
	if err != nil {
		return nil, iphoneSessionErr(err)
	}
	return out, nil
}

func iphoneSessionErr(err error) error {
	e := &rpc.Error{Code: iphone.Code(err), Message: err.Error()}
	switch iphone.Sent(err) {
	case proto.IPhoneNotSent:
		e.Data, _ = json.Marshal(proto.IPhoneErrorData{Sent: proto.IPhoneNotSent})
	case proto.IPhoneMaybeSent:
		e.Data, _ = json.Marshal(proto.IPhoneErrorData{Sent: proto.IPhoneMaybeSent})
	}
	return e
}

func (s iphoneSessions) Connect(device string) error { return s.m().Connect(device) }
func (s iphoneSessions) Pair(device string) error    { return s.m().StartPair(device) }
func (s iphoneSessions) Forget(device string) error  { return s.m().StartForget(device) }
func (s iphoneSessions) Install(src iphone.InstallSource) error {
	return s.m().StartInstall(src)
}
func (s iphoneSessions) Prepare(device string) error { return s.m().StartPrepare(device) }
func (iphoneSessions) DDIPresent() bool              { return iphone.DDIPresent() }
func (s iphoneSessions) Cancel()                     { s.m().Cancel() }

func (s iphoneSessions) Job() *iphoneJob {
	j := s.m().Job()
	if j == nil {
		return nil
	}
	return &iphoneJob{Kind: j.Kind, State: j.State, Step: j.Step, ErrorCode: j.Code, Error: j.Error, Waiting: j.Waiting, Stage: j.Stage,
		Device: j.UDID, Started: j.Started}
}
