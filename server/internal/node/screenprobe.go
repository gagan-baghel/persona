package node

// screenprobe.go holds the node root's local macOS Screen Sharing probe. It stays in the root because the desktop,
// port relay and browser surfaces all use it directly; the computer-use module reads the same fact through the
// injected CuaHostBridge.ScreenSharing port rather than importing the root.

import (
	"context"
	"io"
	"net"
	"strconv"
	"time"
)

// screenPort is where macOS's Screen Sharing (VNC) listens; the live screen reaches it through the hub's port relay.
const screenPort = 5900

// screenSharing reports whether macOS's Screen Sharing answers on 127.0.0.1:screenPort.
func screenSharing(ctx context.Context) bool {
	return answersRFB(ctx, net.JoinHostPort("127.0.0.1", strconv.Itoa(screenPort)))
}

// answersRFB reports whether what listens at addr greets with RFB's version ("RFB 003.889" from macOS).
func answersRFB(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	greeting := make([]byte, 4)
	_, err = io.ReadFull(c, greeting)
	return err == nil && string(greeting) == "RFB "
}
