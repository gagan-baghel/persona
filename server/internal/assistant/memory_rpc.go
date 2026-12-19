package assistant

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/memoryread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// memoryRead is what an extension granted assistant.memory.read reads of the assistant's memory (#7891,
// internal/assistant/memoryread). It holds no state, so the root makes one on each use. The spaces an extension may
// be shown, the memory call on the assistant's computer and the codes of its failures stay here, behind its Host.
func (s *Service) memoryRead() *memoryread.Component { return memoryread.New(&memoryReadHost{s}) }

// extensionMemory answers assistant.memory (conversations_rpc.go).
func (s *Service) extensionMemory(ctx context.Context, p assistantwire.AssistantMemoryParams) (assistantwire.AssistantMemoryResult, error) {
	return s.memoryRead().ExtensionMemory(ctx, p)
}

// memoryReadHost is the memory read's Host: the Service it forwards to, held in a field so that the compiler writes
// the adapter no wrapper for each of the Service's methods.
type memoryReadHost struct{ s *Service }

func (h *memoryReadHost) MemorySpaces(ctx context.Context) []string { return h.s.memorySpaces(ctx) }
func (h *memoryReadHost) ExtensionHides(ctx context.Context, space string) bool {
	return h.s.extensionHides(ctx, space)
}
func (h *memoryReadHost) Memory(ctx context.Context, op map[string]any, out any) error {
	return h.s.memory(ctx, op, out)
}
func (h *memoryReadHost) CallError(err error) error       { return memoryCallError(err) }
func (h *memoryReadHost) Logf(format string, args ...any) { h.s.logf(format, args...) }

// memorySpaces are the tracks whose memory an extension may be shown, the main track first.
func (s *Service) memorySpaces(ctx context.Context) []string {
	out := []string{""}
	for _, e := range s.tracks(ctx) {
		if e.Slug != "" {
			out = append(out, e.Slug)
		}
	}
	return out
}

// memoryCallError codes what reaching the assistant's memory failed on as the conversations' calls code it: no
// assistant computer, or one not connected, is machine_offline.
func memoryCallError(err error) error {
	switch {
	case errors.Is(err, errNoAssistantMachine):
		return &rpc.Error{Code: assistantwire.CodeMachineOffline, Message: "the assistant's computer is not set up"}
	case errors.Is(err, errMemoryMachineOffline):
		return &rpc.Error{Code: assistantwire.CodeMachineOffline, Message: "the assistant's computer is not connected"}
	}
	return conversationsCallError(err)
}

// errMemoryMachineOffline: the assistant's computer has not reported its home yet, so its memory cannot be found.
var errMemoryMachineOffline = errors.New("assistant machine is offline")
