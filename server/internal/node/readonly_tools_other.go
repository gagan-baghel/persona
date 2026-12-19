//go:build !windows

package node

import (
	"context"
	"net"
)

func refreshReadonlySocket(context.Context, *Node, *socketOwner, string) {}
func (n *Node) restrictReadonlySocket(context.Context, net.Conn) bool    { return false }
func readonlySocketRestricted(net.Conn) (bool, error)                    { return false, nil }
