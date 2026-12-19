package webfonts

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func readChoice(ctx context.Context, st Store, key string) (webFontChoice, error) {
	v := webFontChoice{Preset: "default"}
	if st == nil {
		return v, errors.New("web font settings need a database")
	}
	_, err := st.Setting(ctx, key, &v)
	return v, err
}

// Current reads the same preference as the Web endpoint.
func Current(ctx context.Context, st Store, key string) (string, error) {
	v, err := readChoice(ctx, st, key)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// Prepare defers writes until approval. Recheck the previous choice under
// the store lock so a concurrent change in the browser cannot be lost.
func Prepare(ctx context.Context, store func() Store, role string, raw json.RawMessage) (before, after string, apply func(context.Context) (string, error), err error) {
	key := "web.fonts." + role
	allowed := assistantwire.WebFontPresets(role)
	var next webFontChoice
	if len(allowed) == 0 || json.Unmarshal(raw, &next) != nil || !next.normalize() || (next.Preset != "custom" && !slices.Contains(allowed, next.Preset)) {
		return "", "", nil, errors.New("invalid font choice for " + key)
	}
	old, err := readChoice(ctx, store(), key)
	if err != nil {
		return "", "", nil, err
	}
	a, err := json.Marshal(old)
	if err != nil {
		return "", "", nil, err
	}
	b, err := json.Marshal(next)
	if err != nil {
		return "", "", nil, err
	}
	if old == next {
		return string(a), string(b), nil, nil
	}
	return string(a), string(b), func(ctx context.Context) (string, error) {
		st, ok := store().(interface {
			UpdateSetting(context.Context, string, func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error)
		})
		if !ok {
			return "", errors.New("web font changes require an atomic settings store")
		}
		saved, err := st.UpdateSetting(ctx, key, func(raw json.RawMessage) (json.RawMessage, error) {
			current := webFontChoice{Preset: "default"}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &current); err != nil {
					return nil, err
				}
			}
			if current != old {
				return nil, errors.New("font changed during approval, read it again")
			}
			return b, nil
		})
		if err != nil {
			return "", err
		}
		return string(saved), nil
	}, nil
}
