//go:build !linux

package herdr

import "net"

func (c *Client) recordPeerPID(net.Conn) {}
