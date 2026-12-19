package node

import (
	"context"
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
)

// The handoff is already inline on the wire, so older nodes and starts without a prepared
// thread still receive the complete context. Only a confirmed import replaces the body.
func deliverCompactHandoff(ctx context.Context, prompt, id string, inject func(context.Context, string) error) (string, error) {
	blocks, _ := compat.FindLeadingContextBlocks(prompt)
	for _, block := range blocks {
		attrs := block.Attrs()
		if !strings.Contains(attrs, ` kind="engine-switch"`) || !strings.Contains(attrs, ` handoff_id="`+id+`"`) {
			continue
		}
		if strings.TrimSpace(prompt[block.OpenEnd():block.CloseAt()]) == "" {
			return prompt, nil
		}
		err := inject(ctx, prompt[block.Start():block.End()])
		var re *codexError
		if errors.As(err, &re) && re.Code == -32601 {
			return prompt, nil
		}
		if err != nil {
			return "", err
		}
		return prompt[:block.OpenEnd()] + "\n\n" + prompt[block.CloseAt():], nil
	}
	return prompt, nil
}

func (thread *codexPreparedThread) injectHandoff(ctx context.Context, text string) error {
	return thread.server.wire.call(ctx, "thread/inject_items", map[string]any{
		"threadId": thread.raw,
		"items": []map[string]any{{
			"type": "message", "role": "user",
			"content": []map[string]string{{"type": "input_text", "text": text}},
		}},
	}, nil)
}
