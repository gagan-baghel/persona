package nodekit

import (
	"bytes"
	"net"
	"strconv"
	"strings"
)

// ParseProcStat parses one Linux /proc/<pid>/stat line:
// "pid (comm) state ppid pgrp session tty_nr …".
// comm may contain spaces and parentheses, so it ends at the last ')'.
func ParseProcStat(b []byte) (ppid int, tty, cmd string, ok bool) {
	open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 0 || end < open {
		return 0, "", "", false
	}
	var from, to [5]int
	i := end + 1
	for k := range from {
		for i < len(b) && isStatSpace(b[i]) {
			i++
		}
		from[k] = i
		for i < len(b) && !isStatSpace(b[i]) {
			i++
		}
		if i == from[k] {
			return 0, "", "", false
		}
		to[k] = i
	}
	ppid, err := strconv.Atoi(string(b[from[1]:to[1]]))
	if err != nil {
		return 0, "", "", false
	}
	s := string(b[open+1 : to[4]])
	tty = s[from[4]-open-1:]
	if tty == "0" {
		tty = ""
	}
	return ppid, tty, s[:end-open-1], true
}

func isStatSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\t' || c == '\r' || c == '\v' || c == '\f'
}

// ParseProcNetListen parses Linux /proc/net/tcp or tcp6 contents and invokes
// visit for each LISTEN (state 0A) socket inode with its port and IP address.
func ParseProcNetListen(data string, visit func(ino uint64, port int, addr string)) {
	for i, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 10 || f[3] != "0A" {
			continue
		}
		host, port, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		p, err := strconv.ParseUint(port, 16, 16)
		if err != nil {
			continue
		}
		ino, err := strconv.ParseUint(f[9], 10, 64)
		if err != nil || ino == 0 {
			continue
		}
		addr, ok := ProcNetAddr(host)
		if !ok {
			continue
		}
		visit(ino, int(p), addr)
	}
}

// ProcNetAddr decodes a hex IPv4 or IPv6 address from /proc/net/tcp{,6}.
func ProcNetAddr(h string) (string, bool) {
	if len(h) != 8 && len(h) != 32 {
		return "", false
	}
	ip := make(net.IP, len(h)/2)
	for w := 0; w < len(h)/8; w++ {
		v, err := strconv.ParseUint(h[w*8:w*8+8], 16, 32)
		if err != nil {
			return "", false
		}
		ip[w*4], ip[w*4+1], ip[w*4+2], ip[w*4+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	return ip.String(), true
}
