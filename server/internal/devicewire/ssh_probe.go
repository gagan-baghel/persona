package devicewire

import "github.com/nwverse/persona/server/internal/buswire"

const (
	SSHProbeCapability = "devices.ssh_probe"
	MethodSSHProbe     = "devices.ssh_probe"
)

var SSHProbeMethod = buswire.Method[SSHProbeRequest, SSHProbeReply]{Name: MethodSSHProbe}

type SSHProbeRequest struct {
	Host string `json:"ssh_host"`
}

// ValidHost accepts one literal SSH alias. Existing configuration files use a separate, broader syntax.
func (r SSHProbeRequest) ValidHost() bool {
	if len(r.Host) == 0 || len(r.Host) > 253 {
		return false
	}
	for i, c := range r.Host {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', i > 0 && (c == '.' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// SSHProbeReply carries an outcome only. SSH diagnostics may contain local paths or output from the remote computer.
type SSHProbeReply struct {
	Outcome SSHProbeOutcome `json:"outcome"`
}

type SSHProbeOutcome string

const (
	SSHProbeOK             SSHProbeOutcome = "ok"
	SSHProbeInvalidHost    SSHProbeOutcome = "invalid_ssh_host"
	SSHProbeMissing        SSHProbeOutcome = "ssh_missing"
	SSHProbeTimeout        SSHProbeOutcome = "ssh_timeout"
	SSHProbeHostKey        SSHProbeOutcome = "ssh_host_key"
	SSHProbeAuthentication SSHProbeOutcome = "ssh_authentication"
	SSHProbeResolve        SSHProbeOutcome = "ssh_resolve"
	SSHProbeRefused        SSHProbeOutcome = "ssh_refused"
	SSHProbeUnreachable    SSHProbeOutcome = "ssh_unreachable"
	SSHProbeFailed         SSHProbeOutcome = "ssh_failed"
)
