package node

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// machine.diagnose and machine.cleanup reach machdiag, which refuses what is not in its fixed lists (#8037).
func TestMachineDiagnoseDispatch(t *testing.T) {
	n := &Node{}
	for _, c := range []struct{ method, params string }{
		{proto.MethodMachineDiagnose, `{"sections":["environment"]}`},
		{proto.MethodMachineCleanup, `{"ids":["/"]}`},
		{proto.MethodMachineCleanup, `{}`},
	} {
		_, err := n.handle(context.Background(), c.method, json.RawMessage(c.params))
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != "bad_request" {
			t.Errorf("%s %s: %v", c.method, c.params, err)
		}
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return
	}
	out, err := n.handle(context.Background(), proto.MethodMachineDiagnose, json.RawMessage(`{"sections":["processes"]}`))
	if err != nil {
		t.Fatal(err)
	}
	d, ok := out.(proto.Diagnosis)
	if !ok || d.Processes == nil || d.Processes.Count == 0 || d.Disk != nil || d.Tools != nil {
		t.Fatalf("diagnosis = %#v", out)
	}
}

func TestMachineProcessKillGuardrails(t *testing.T) {
	var killed []struct {
		pid int
		sig string
	}

	n := &Node{machineProcs: &machineProcsOps{
		inspect: func(_ context.Context, pid int) (proto.MachineProcess, bool, string, error) {
			switch pid {
			case 99999:
				return proto.MachineProcess{}, true, "", nil
			case 500:
				return proto.MachineProcess{}, false, "unsupported os", nil
			}
			reason := map[int]string{100: "persona_ancestor", 200: "persona_node", 201: "persona_hub"}[pid]
			return proto.MachineProcess{PID: pid, Owned: pid != 400, Protected: reason != "", ProtectedReason: reason}, true, "", nil
		},
		sendSignal: func(pid int, sig string) error {
			killed = append(killed, struct {
				pid int
				sig string
			}{pid: pid, sig: sig})
			return nil
		},
	}}
	expectRefusal := func(params, wantCode string) {
		t.Helper()
		_, err := n.handle(context.Background(), proto.MethodMachineProcessKill, json.RawMessage(params))
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != wantCode {
			t.Fatalf("kill(%s): got err=%v, want rpc code %q", params, err, wantCode)
		}
	}
	expectRefusal(`{"pid":302,"signal":"SIGHUP"}`, proto.CodeInvalidSignal)
	expectRefusal(`{"pid":1,"signal":"SIGTERM"}`, proto.CodeProcessProtected)
	expectRefusal(`{"pid":99999,"signal":"SIGTERM"}`, proto.CodeProcessNotFound)
	expectRefusal(`{"pid":400,"signal":"SIGTERM"}`, proto.CodeProcessNotOwned)
	expectRefusal(`{"pid":200,"signal":"SIGTERM"}`, proto.CodeProcessProtected)
	expectRefusal(`{"pid":100,"signal":"SIGTERM"}`, proto.CodeProcessProtected)
	expectRefusal(`{"pid":201,"signal":"SIGKILL"}`, proto.CodeProcessProtected)

	expectRefusal(`{"pid":500,"signal":"SIGTERM"}`, proto.CodeProcessUnsupported)
	if len(killed) != 0 {
		t.Fatalf("refused kills still sent signals: %+v", killed)
	}

	// Allowed SIGTERM & SIGKILL on owned non-protected process.
	out, err := n.handle(context.Background(), proto.MethodMachineProcessKill, json.RawMessage(`{"pid":300,"signal":"SIGTERM"}`))
	if err != nil {
		t.Fatalf("allowed SIGTERM failed: %v", err)
	}
	if res := out.(proto.MachineProcessKillResult); !res.Sent || res.PID != 300 || res.Signal != "SIGTERM" {
		t.Fatalf("unexpected kill result: %+v", res)
	}
	out, err = n.handle(context.Background(), proto.MethodMachineProcessKill, json.RawMessage(`{"pid":301,"signal":"SIGKILL"}`))
	if err != nil {
		t.Fatalf("allowed SIGKILL failed: %v", err)
	}
	if res := out.(proto.MachineProcessKillResult); !res.Sent || res.PID != 301 || res.Signal != "SIGKILL" {
		t.Fatalf("unexpected kill result: %+v", res)
	}
	if len(killed) != 2 || killed[0].pid != 300 || killed[0].sig != "SIGTERM" || killed[1].pid != 301 || killed[1].sig != "SIGKILL" {
		t.Fatalf("unexpected sent signals: %+v", killed)
	}
}

func TestMachineServiceActionGuardrailsAndExecution(t *testing.T) {
	var calls [][]string
	n := &Node{
		serviceRunner: &machineServiceRunner{
			goos:     "linux",
			lookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
			run: func(_ context.Context, _ int, name string, args ...string) ([]byte, bool, error) {
				calls = append(calls, append([]string{name}, args...))
				if name == "docker" && len(args) > 0 && args[0] == "inspect" {
					id := args[len(args)-1]
					if id == "112233445566" {
						return []byte("/persona-postgres\n"), false, nil
					}
					return []byte("/my-web\n"), false, nil
				}
				return []byte("ok\n"), false, nil
			},
		},
	}

	// 1. Unconfirmed action is refused.
	_, err := n.handle(context.Background(), proto.MethodMachineServiceAction,
		json.RawMessage(`{"kind":"systemd","id":"redis.service","action":"restart","confirmed":false}`))
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != "bad_request" {
		t.Fatalf("unconfirmed should fail with bad_request, got %v", err)
	}

	// 2. Protected systemd unit is refused.
	_, err = n.handle(context.Background(), proto.MethodMachineServiceAction,
		json.RawMessage(`{"kind":"systemd","id":"personad-node.service","action":"stop","confirmed":true}`))
	if !errors.As(err, &re) || re.Code != proto.CodeServiceProtected {
		t.Fatalf("protected systemd unit should fail with %s, got %v", proto.CodeServiceProtected, err)
	}

	// 3. Protected Docker container passed by container ID is resolved and refused.
	_, err = n.handle(context.Background(), proto.MethodMachineServiceAction,
		json.RawMessage(`{"kind":"docker","id":"112233445566","action":"stop","confirmed":true}`))
	if !errors.As(err, &re) || re.Code != proto.CodeServiceProtected {
		t.Fatalf("protected docker container by ID should fail with %s, got %v", proto.CodeServiceProtected, err)
	}
	if len(calls) != 1 || calls[0][0] != "docker" || calls[0][1] != "inspect" {
		t.Fatalf("expected only docker inspect call before refusal, got %#v", calls)
	}

	// 4. Normal systemd restart succeeds with exact -- separator.
	calls = nil
	raw, err := n.handle(context.Background(), proto.MethodMachineServiceAction,
		json.RawMessage(`{"kind":"systemd","id":"redis.service","action":"restart","confirmed":true}`))
	if err != nil {
		t.Fatalf("redis restart error: %v", err)
	}
	res := raw.(proto.MachineServiceActionResult)
	if !res.OK || len(calls) != 1 || strings.Join(calls[0], " ") != "systemctl --user restart -- redis.service" {
		t.Fatalf("res=%#v calls=%#v", res, calls)
	}

	// 5. Normal Docker restart inspects then restarts with -- separator.
	calls = nil
	raw, err = n.handle(context.Background(), proto.MethodMachineServiceAction,
		json.RawMessage(`{"kind":"docker","id":"abcdef123456","action":"restart","confirmed":true}`))
	if err != nil {
		t.Fatalf("docker restart error: %v", err)
	}
	res = raw.(proto.MachineServiceActionResult)
	if !res.OK || len(calls) != 2 || strings.Join(calls[1], " ") != "docker restart -- abcdef123456" {
		t.Fatalf("res=%#v calls=%#v", res, calls)
	}
}

func TestMachineServiceLaunchdAction(t *testing.T) {
	var got []string
	n := &Node{
		serviceRunner: &machineServiceRunner{
			goos:     "darwin",
			uid:      func() int { return 501 },
			lookPath: func(bin string) (string, error) { return "/bin/" + bin, nil },
			run: func(_ context.Context, _ int, name string, args ...string) ([]byte, bool, error) {
				got = append([]string{name}, args...)
				return nil, false, nil
			},
		},
	}

	// Protected com.persona.* label refused.
	_, err := n.handle(context.Background(), proto.MethodMachineServiceAction,
		json.RawMessage(`{"kind":"launchd","id":"com.persona.node","action":"restart","confirmed":true}`))
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != proto.CodeServiceProtected {
		t.Fatalf("expected service_protected, got %v", err)
	}

	// Allowed launchd restart uses kickstart -k gui/<uid>/<label>.
	_, err = n.handle(context.Background(), proto.MethodMachineServiceAction,
		json.RawMessage(`{"kind":"launchd","id":"homebrew.mxcl.redis","action":"restart","confirmed":true}`))
	if err != nil {
		t.Fatalf("launchd restart error: %v", err)
	}
	if strings.Join(got, " ") != "launchctl kickstart -k gui/501/homebrew.mxcl.redis" {
		t.Errorf("got %q", got)
	}
}

func TestMachineServiceDockerActionFailsClosedOnInspectFailure(t *testing.T) {
	t.Run("inspect error refuses action", func(t *testing.T) {
		var calls [][]string
		n := &Node{
			serviceRunner: &machineServiceRunner{
				goos:     "linux",
				lookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
				run: func(_ context.Context, _ int, name string, args ...string) ([]byte, bool, error) {
					calls = append(calls, append([]string{name}, args...))
					if name == "docker" && len(args) > 0 && args[0] == "inspect" {
						return []byte("Error response from daemon: busy\n"), false, errors.New("exit status 1")
					}
					return []byte("ok\n"), false, nil
				},
			},
		}

		_, err := n.handle(context.Background(), proto.MethodMachineServiceAction,
			json.RawMessage(`{"kind":"docker","id":"112233445566","action":"stop","confirmed":true}`))
		if err == nil {
			t.Fatal("expected error when docker inspect fails, got nil")
		}
		if !strings.Contains(err.Error(), "busy") {
			t.Fatalf("expected inspect error detail, got %v", err)
		}
		if len(calls) != 1 || calls[0][0] != "docker" || calls[0][1] != "inspect" {
			t.Fatalf("docker action must not run after inspect error; calls=%#v", calls)
		}
	})

	t.Run("inspect timeout returns timeout rpc error without acting", func(t *testing.T) {
		var calls [][]string
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		n := &Node{
			serviceRunner: &machineServiceRunner{
				goos:     "linux",
				lookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
				run: func(rctx context.Context, _ int, name string, args ...string) ([]byte, bool, error) {
					calls = append(calls, append([]string{name}, args...))
					if name == "docker" && len(args) > 0 && args[0] == "inspect" {
						return nil, false, rctx.Err()
					}
					return []byte("ok\n"), false, nil
				},
			},
		}

		_, err := n.handle(ctx, proto.MethodMachineServiceAction,
			json.RawMessage(`{"kind":"docker","id":"112233445566","action":"stop","confirmed":true}`))
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != "timeout" {
			t.Fatalf("expected timeout rpc.Error, got %v", err)
		}
		if len(calls) != 1 || calls[0][0] != "docker" || calls[0][1] != "inspect" {
			t.Fatalf("docker action must not run after inspect timeout; calls=%#v", calls)
		}
	})

	for _, rawOut := range []string{"", "\n", "/\n"} {
		t.Run("empty inspect name refuses action", func(t *testing.T) {
			var calls [][]string
			n := &Node{
				serviceRunner: &machineServiceRunner{
					goos:     "linux",
					lookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
					run: func(_ context.Context, _ int, name string, args ...string) ([]byte, bool, error) {
						calls = append(calls, append([]string{name}, args...))
						if name == "docker" && len(args) > 0 && args[0] == "inspect" {
							return []byte(rawOut), false, nil
						}
						return []byte("ok\n"), false, nil
					},
				},
			}

			_, err := n.handle(context.Background(), proto.MethodMachineServiceAction,
				json.RawMessage(`{"kind":"docker","id":"112233445566","action":"stop","confirmed":true}`))
			if err == nil {
				t.Fatalf("expected error when docker inspect returns %q, got nil", rawOut)
			}
			if len(calls) != 1 || calls[0][0] != "docker" || calls[0][1] != "inspect" {
				t.Fatalf("docker action must not run when inspect output is %q; calls=%#v", rawOut, calls)
			}
		})
	}
}
