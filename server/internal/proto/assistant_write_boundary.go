package proto

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type AssistantWriteMode string

const (
	AssistantWriteOff     AssistantWriteMode = "off"
	AssistantWriteConfirm AssistantWriteMode = "confirm"
	AssistantWriteEnforce AssistantWriteMode = "enforce"
)

// AssistantWriteBoundary is an operator policy for the owner's main conversation.
type AssistantWriteBoundary struct {
	Mode          AssistantWriteMode `json:"mode,omitempty"`
	WritableRoots []string           `json:"writable_roots,omitempty"`
	OSSandbox     bool               `json:"os_sandbox,omitempty"`
}

func (p AssistantWriteBoundary) IsZero() bool {
	return p.Mode == "" || p.Mode == AssistantWriteOff
}

func (p AssistantWriteBoundary) Equal(other AssistantWriteBoundary) bool {
	if p.IsZero() && other.IsZero() {
		return true
	}
	return p.Mode == other.Mode && p.OSSandbox == other.OSSandbox && slices.Equal(p.WritableRoots, other.WritableRoots)
}

func (p AssistantWriteBoundary) Validate() error {
	switch p.Mode {
	case "", AssistantWriteOff, AssistantWriteConfirm, AssistantWriteEnforce:
	default:
		return fmt.Errorf("mode must be off, confirm or enforce")
	}
	for _, root := range p.WritableRoots {
		if (!filepath.IsAbs(root) && !strings.HasPrefix(root, "~/")) ||
			root == filepath.VolumeName(root)+string(filepath.Separator) || strings.ContainsAny(root, "\x00\r\n") {
			return fmt.Errorf("writable_roots must contain absolute paths or paths under ~/")
		}
	}
	return nil
}
