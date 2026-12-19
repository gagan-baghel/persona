package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"strings"
	"testing"
	"testing/synctest"
)

func TestFrameObserverCountsEnvelopes(t *testing.T) {
	for _, mode := range []string{"lines", "lanes"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				observed := make(chan FrameObservation, 32)
				left, right := pipePair(t, "h", "n", func(left, right *Peer) {
					left.ObserveFrame = func(f FrameObservation) { observed <- f }
					left.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
						return nil, &Error{Message: "refused"}
					}
					right.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
						return map[string]int{"n": 7}, nil
					}
					if mode == "lanes" {
						left.EnableLanes(nil, nil)
						right.EnableLanes(nil, nil)
					}
				})
				ctx := context.Background()
				drain := func() map[FrameObservation]int {
					synctest.Wait()
					got := map[FrameObservation]int{}
					for len(observed) > 0 {
						got[<-observed]++
					}
					return got
				}
				remoteID := "n1"
				if mode == "lanes" {
					requireOK(t, right.UpgradeLanes(ctx))
					remoteID = "n2"
					var request, grant, marker int
					for frame, count := range drain() {
						if frame.Name != lanesMethod || frame.Bytes <= 0 {
							t.Fatalf("unexpected negotiation frame %+v", frame)
						}
						switch {
						case frame.Inbound && frame.Kind == FrameRequest:
							request += count
						case !frame.Inbound && frame.Kind == FrameReply:
							grant += count
						case frame.Inbound && frame.Kind == FrameEvent:
							marker += count
						default:
							t.Fatalf("unexpected negotiation frame %+v", frame)
						}
					}
					if request != 1 || grant != 1 || marker != 1 {
						t.Fatalf("negotiation counts = %d %d %d", request, grant, marker)
					}
				}
				detail := "GET /items/{item}"
				requireOK(t, left.CallWithFrameDetail(ctx, "http.request", Marshaled(`{}`), nil, detail))
				if err := right.Call(ctx, "remote.request", Marshaled(`{}`), nil); err == nil || err.Error() != "refused" {
					t.Fatalf("remote call error = %v", err)
				}
				big := `"` + strings.Repeat("x", 2*frameMax) + `"`
				requireOK(t, right.Notify("notice", Marshaled(big)))
				requireOK(t, left.Notify("notice", Marshaled(`{"x":1}`)))

				want := map[FrameObservation]int{}
				expect := func(frame FrameObservation, wire string) {
					frame.Bytes = len(wire)
					want[frame]++
				}
				expect(FrameObservation{Kind: FrameRequest, Name: "http.request", Detail: detail},
					`{"id":"h1","method":"http.request","params":{}}`)
				expect(FrameObservation{Inbound: true, Kind: FrameReply, Name: "http.request", Detail: detail},
					`{"id":"h1","result":{"n":7}}`)
				expect(FrameObservation{Inbound: true, Kind: FrameRequest, Name: "remote.request"},
					`{"id":"`+remoteID+`","method":"remote.request","params":{}}`)
				expect(FrameObservation{Kind: FrameReply, Name: "remote.request"},
					`{"id":"`+remoteID+`","error":{"message":"refused"}}`)
				expect(FrameObservation{Inbound: true, Kind: FrameEvent, Name: "notice"},
					`{"event":"notice","params":`+big+`}`)
				expect(FrameObservation{Kind: FrameEvent, Name: "notice"},
					`{"event":"notice","params":{"x":1}}`)
				if got := drain(); !maps.Equal(got, want) {
					t.Fatalf("observed %+v, want %+v", got, want)
				}
			})
		})
	}
}

type frameObserverBrokenWriter struct{}

func (frameObserverBrokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestFrameObserverSkipsFailedWritesAndInvalidInput(t *testing.T) {
	p := New("h", frameObserverBrokenWriter{})
	var got []FrameObservation
	p.ObserveFrame = func(f FrameObservation) { got = append(got, f) }
	if err := p.Notify("failed", Marshaled(`{}`)); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("failed write observed as %+v", got)
	}
	reply := `{"id":"unmatched","result":{}}`
	if err := p.Serve(context.Background(), strings.NewReader("{invalid}\n"+reply+"\r\n")); !errors.Is(err, io.EOF) {
		t.Fatalf("serve error = %v", err)
	}
	want := FrameObservation{Inbound: true, Kind: FrameReply, Bytes: len(reply)}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("observed %+v, want %+v", got, want)
	}
}
