package devices

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestProjectShareErrorClassification(t *testing.T) {
	const (
		machineID   = "synthetic-machine"
		sessionID   = "synthetic-session"
		issuer      = "synthetic-issuer"
		subject     = "10000000-0000-4000-8000-000000000011"
		generation  = "synthetic-gen-1"
		incarnation = "synthetic-inc-1"
	)
	auth := devicewire.ShareAuthority{Issuer: issuer, Machine: machineID, Generation: generation}
	owner := db.SessionShareOwnership{
		Machine:     machineID,
		SessionID:   sessionID,
		Issuer:      issuer,
		Subject:     subject,
		Generation:  generation,
		Incarnation: incarnation,
	}

	type testEnv struct {
		d        *Devices
		m        *Machine
		mgrPeer  *rpc.Peer
		nodePeer *rpc.Peer
		nodeConn net.Conn
	}

	newEnv := func(t *testing.T, info proto.NodeInfo, handler rpc.Handler) testEnv {
		t.Helper()
		d := New(Options{})
		d.cfg = devicewire.Config{
			ShareAuthorities: map[string]devicewire.ShareAuthority{machineID: auth},
		}
		if handler == nil {
			m := &Machine{d: d, cfg: MachineConfig{ID: machineID}, info: info}
			d.byID[machineID] = m
			return testEnv{d: d, m: m}
		}
		mgrConn, nodeConn := net.Pipe()
		mgrPeer := rpc.New("synthetic-mgr", mgrConn)
		nodePeer := rpc.New("synthetic-node", nodeConn)
		nodePeer.OnRequest = handler
		ctx, cancel := context.WithCancel(context.Background())
		go mgrPeer.Serve(ctx, mgrConn)
		go nodePeer.Serve(ctx, nodeConn)
		t.Cleanup(func() {
			cancel()
			mgrPeer.Close(nil)
			nodePeer.Close(nil)
			_ = mgrConn.Close()
			_ = nodeConn.Close()
		})
		m := &Machine{
			d:      d,
			cfg:    MachineConfig{ID: machineID},
			peer:   mgrPeer,
			online: true,
			info:   info,
		}
		d.byID[machineID] = m
		return testEnv{d: d, m: m, mgrPeer: mgrPeer, nodePeer: nodePeer, nodeConn: nodeConn}
	}

	assertFault := func(t *testing.T, err error, wantStatus int, wantCode string) {
		t.Helper()
		if err == nil {
			t.Fatalf("got nil error, want %d %s", wantStatus, wantCode)
		}
		var f shareFault
		if !errors.As(err, &f) {
			t.Fatalf("got non-shareFault error %T (%v), want %d %s", err, err, wantStatus, wantCode)
		}
		if f.status != wantStatus || f.code != wantCode {
			t.Fatalf("got shareFault{%d, %q}, want {%d, %q}", f.status, f.code, wantStatus, wantCode)
		}
	}

	capableInfo := proto.NodeInfo{
		Protocol:     nodeproto.Version,
		Capabilities: []string{nodeproto.Sessions, devicewire.ProjectionCapability},
	}

	// Class 1: Session cannot be shared (any runtime, any reason, plus assistant conversations).
	t.Run("node returns source_unsupported", func(t *testing.T) {
		env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return devicewire.ShareProjection{Complete: false, Reason: "source_unsupported", Messages: []devicewire.ShareProjectionMessage{}}, nil
		})
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, "source_unsupported")
	})

	t.Run("node returns source_incomplete", func(t *testing.T) {
		env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return devicewire.ShareProjection{Complete: false, Reason: "source_incomplete", Messages: []devicewire.ShareProjectionMessage{}}, nil
		})
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, "source_incomplete")
	})

	t.Run("node returns empty or unknown incomplete reason", func(t *testing.T) {
		for _, reason := range []string{"", "runtime_unadapted"} {
			env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
				return devicewire.ShareProjection{Complete: false, Reason: reason, Messages: []devicewire.ShareProjectionMessage{}}, nil
			})
			_, err := env.d.projectShare(context.Background(), owner, nil)
			assertFault(t, err, http.StatusConflict, "source_unsupported")
		}
	})

	t.Run("node returns internal RPC error on projection", func(t *testing.T) {
		env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return nil, &rpc.Error{Message: "unexpected parser failure"}
		})
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, "source_unsupported")
	})

	t.Run("node returns source_limit and source_changed and branch_changed", func(t *testing.T) {
		for _, tc := range []struct {
			reason string
			want   string
		}{
			{"source_limit", "source_limit"},
			{"source_changed", "source_changed"},
			{"branch_changed", "source_changed"},
		} {
			env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
				return devicewire.ShareProjection{Complete: false, Reason: tc.reason, Messages: []devicewire.ShareProjectionMessage{}}, nil
			})
			_, err := env.d.projectShare(context.Background(), owner, nil)
			assertFault(t, err, http.StatusConflict, tc.want)
		}
	})

	t.Run("projection exceeds RPC message size limit", func(t *testing.T) {
		env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return devicewire.ShareProjection{Complete: true}, nil
		})
		env.mgrPeer.WriteLimit = 8
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, "source_limit")
	})

	t.Run("assistant conversations are refused fail-closed without calling node", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			sess proto.Session
		}{
			{"assistant_flag", proto.Session{SessionID: sessionID, Assistant: true}},
			{"assistant_dir", proto.Session{SessionID: sessionID, Cwd: "/home/alice/.persona/assistant"}},
			{"health_space_dir", proto.Session{SessionID: sessionID, Cwd: "/home/alice/.persona/health"}},
			{"direction_track_dir", proto.Session{SessionID: sessionID, Cwd: "/home/alice/.persona/tracks/product-plan"}},
			{"meeting_origin", proto.Session{SessionID: sessionID, Origin: "meeting"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				called := false
				env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
					called = true
					return devicewire.ShareProjection{Complete: false, Reason: "reached_node_unexpectedly"}, nil
				})
				env.m.sessions = []proto.Session{tc.sess}
				_, err := env.d.projectShare(context.Background(), owner, nil)
				assertFault(t, err, http.StatusConflict, "source_unsupported")
				if called {
					t.Fatal("projectShare called node RPC for an assistant conversation")
				}
			})
		}
	})

	// Class 2: Persona on this computer needs an update.
	t.Run("online node lacks share_projection capability", func(t *testing.T) {
		called := false
		oldInfo := proto.NodeInfo{
			Protocol:     nodeproto.Version,
			Capabilities: []string{nodeproto.Sessions},
		}
		env := newEnv(t, oldInfo, func(context.Context, string, json.RawMessage) (any, error) {
			called = true
			return nil, errors.New("should not call node without capability")
		})
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, proto.CodeNodeOutdated)
		if called {
			t.Fatal("RPC was sent to a node that did not announce share_projection.v1")
		}
	})

	t.Run("online node protocol is too old", func(t *testing.T) {
		oldProtoInfo := proto.NodeInfo{
			Protocol:     nodeproto.MinVersion,
			Capabilities: []string{devicewire.ProjectionCapability}, // missing required Sessions
		}
		env := newEnv(t, oldProtoInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return nil, errors.New("should not call incompatible node")
		})
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, proto.CodeNodeOutdated)
	})

	t.Run("online node protocol is newer than manager", func(t *testing.T) {
		newProtoInfo := proto.NodeInfo{
			Protocol:     nodeproto.Version + 1,
			ProtocolMin:  nodeproto.Version + 1,
			Capabilities: []string{nodeproto.Sessions, devicewire.ProjectionCapability},
		}
		env := newEnv(t, newProtoInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return nil, errors.New("should not call newer-protocol node")
		})
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, "manager_unsupported")
	})

	t.Run("node answers unknown method or node_outdated or method_not_found", func(t *testing.T) {
		for _, rpcErr := range []*rpc.Error{
			{Message: "unknown method session.share_projection"},
			{Code: "unsupported", Message: "unsupported: unknown method session.share_projection"},
			{Code: proto.CodeNodeOutdated, Message: "update Persona"},
			{Code: "method_not_found", Message: "method not found"},
		} {
			env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
				return nil, rpcErr
			})
			_, err := env.d.projectShare(context.Background(), owner, nil)
			assertFault(t, err, http.StatusConflict, proto.CodeNodeOutdated)
		}
	})

	// Class 3: Computer is genuinely offline or unreachable.
	t.Run("machine missing from manager map with valid authority", func(t *testing.T) {
		d := New(Options{})
		d.cfg = devicewire.Config{
			ShareAuthorities: map[string]devicewire.ShareAuthority{machineID: auth},
		}
		_, err := d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusServiceUnavailable, devicewire.CodeMachineOffline)
	})

	t.Run("offline machine without capabilities reports machine_offline not node_outdated", func(t *testing.T) {
		env := newEnv(t, proto.NodeInfo{}, nil)
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusServiceUnavailable, devicewire.CodeMachineOffline)
	})

	t.Run("closed peer without capabilities reports machine_offline", func(t *testing.T) {
		env := newEnv(t, proto.NodeInfo{}, func(context.Context, string, json.RawMessage) (any, error) {
			return nil, nil
		})
		env.mgrPeer.Close(io.EOF)
		env.nodePeer.Close(io.EOF)
		_, err := env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusServiceUnavailable, devicewire.CodeMachineOffline)
	})

	t.Run("connection drops mid-call", func(t *testing.T) {
		var closeConn func()
		env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
			go closeConn()
			<-time.After(2 * time.Second)
			return nil, io.EOF
		})
		closeConn = func() { _ = env.nodeConn.Close() }
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := env.d.projectShare(ctx, owner, nil)
		assertFault(t, err, http.StatusServiceUnavailable, devicewire.CodeMachineOffline)
	})

	t.Run("node call times out", func(t *testing.T) {
		unblock := make(chan struct{})
		defer close(unblock)
		env := newEnv(t, capableInfo, func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-unblock:
				return nil, nil
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, err := env.d.projectShare(ctx, owner, nil)
		assertFault(t, err, http.StatusServiceUnavailable, devicewire.CodeMachineOffline)
	})

	t.Run("node is restarting", func(t *testing.T) {
		env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return nil, &rpc.Error{Code: nodeproto.CodeRestarting, Message: nodeproto.CodeRestarting}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := env.d.projectShare(ctx, owner, nil)
		assertFault(t, err, http.StatusServiceUnavailable, devicewire.CodeMachineOffline)
	})

	// Class 4: Computer connected through another hub (mesh-member-carried / derived machine).
	t.Run("mesh-carried derived machine reports mesh_machine_unsupported instead of authority_unavailable", func(t *testing.T) {
		d := New(Options{})
		d.cfg = devicewire.Config{
			ShareAuthorities: map[string]devicewire.ShareAuthority{}, // derived machines receive no ShareAuthority
		}
		m := &Machine{
			d:       d,
			cfg:     MachineConfig{ID: machineID, Kind: kindHub},
			derived: true,
			online:  true,
			info:    capableInfo,
		}
		d.fleet.derivedByID = map[string]*Machine{machineID: m}
		_, err := d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, "mesh_machine_unsupported")
	})

	// Authority and ownership security boundaries stay intact.
	t.Run("stale or missing authority on direct machine stays authority_unavailable", func(t *testing.T) {
		env := newEnv(t, capableInfo, func(context.Context, string, json.RawMessage) (any, error) {
			return nil, errors.New("must not reach node when authority is stale")
		})
		stale := owner
		stale.Generation = "stale-generation"
		_, err := env.d.projectShare(context.Background(), stale, nil)
		assertFault(t, err, http.StatusConflict, "authority_unavailable")

		delete(env.d.cfg.ShareAuthorities, machineID)
		_, err = env.d.projectShare(context.Background(), owner, nil)
		assertFault(t, err, http.StatusConflict, "authority_unavailable")
	})

	t.Run("ownership checks fail closed before projection", func(t *testing.T) {
		otherCaller := devicewire.Caller{
			Kind:         devicewire.CallerKindDevice,
			Issuer:       issuer,
			OwnerSubject: "10000000-0000-4000-8000-000000000099",
		}
		_, err := checkedShareOwner(devicewire.WithCaller(context.Background(), otherCaller), &owner, nil)
		assertFault(t, err, http.StatusNotFound, "not_found")

		_, err = checkedShareOwner(devicewire.WithCaller(context.Background(), otherCaller), nil, nil)
		assertFault(t, err, http.StatusConflict, "ownership_unbound")
	})
}
