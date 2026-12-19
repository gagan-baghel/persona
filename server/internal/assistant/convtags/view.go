package convtags

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// The production repository reads the JSON profile, separate digest and membership under one MVCC snapshot.
// Revision-only adapters bracket their normal reads with the monotonic book revision instead. A stable
// revision means those exact members existed at the instant ReadProfile observed the profile and digest.
func readView[P any](ctx context.Context, st settings.RevisionStore) (*P, *int, Records, error) {
	if pair, ok := st.(interface {
		SettingsPairWithAttentionDigest(context.Context, string, string, any, any) (*int, error)
	}); ok {
		p, rows := new(P), Records{}
		digest, err := pair.SettingsPairWithAttentionDigest(ctx, settings.ProfileKey, BookKey, p, &rows)
		return p, digest, rows, err
	}
	bookRevision := func() (int64, error) {
		rev, _, err := st.SettingWithRevision(ctx, BookKey, &struct{}{})
		return rev, err
	}
	for range 2 {
		before, err := bookRevision()
		if err != nil {
			return nil, nil, nil, err
		}
		p := new(P)
		digest, err := settings.ReadProfile(ctx, st, p)
		if err != nil {
			return nil, nil, nil, err
		}
		rows, err := readBook(ctx, st)
		if err != nil {
			return nil, nil, nil, err
		}
		after, err := bookRevision()
		if err != nil {
			return nil, nil, nil, err
		}
		if before == after {
			return p, digest, rows, nil
		}
	}
	return nil, nil, nil, ErrGroupsChanged
}

// View runs under the profile change lock. A cached profile can be paired only with the very book
// read alongside it. publish admits a new pair before either half escapes the book lock;
// a nil profile without an error means another reader won and the caller must read again.
func (b *Book[P]) View(ctx context.Context, st settings.RevisionStore, cached *P, fresh bool, pending *int64, publish func(*P, *int) (*P, bool)) (*P, Membership, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stale := b.staleView.Swap(false) // a later refusal still expires the next read
	if stale {
		b.replaceLocked(nil)
	}
	fallback := cached != nil && cached == b.paired && pending == nil && b.pending == nil
	if fallback && fresh {
		return cached, Membership{b.records}, nil
	}
	if pending != nil {
		if err := settings.WaitForWrite(ctx, st, settings.ProfileKey, *pending); err != nil {
			return nil, Membership{}, err
		}
	}
	if b.pending != nil {
		if err := settings.WaitForWrite(ctx, st, BookKey, *b.pending); err != nil {
			return nil, Membership{}, err
		}
	}
	p, digest, rows, err := readView[P](ctx, st)
	if err != nil {
		if stale {
			b.staleView.Store(true) // do not serve the old view on a second failure
		}
		if fallback {
			return cached, Membership{b.records}, nil // keep a previously complete view; never mark it fresh
		}
		return nil, Membership{}, err
	}
	if rows == nil {
		rows = Records{} // JSON null and a missing book both mean no members
	}
	current, accepted := publish(p, digest)
	if !accepted {
		// Drop superseded records, not an earlier complete pair still identified by the
		// winning profile. Never install the candidate rows on a read collision.
		if b.paired == nil || b.paired != current {
			b.replaceLocked(nil)
		}
		if stale {
			b.staleView.Store(true)
		}
		return nil, Membership{}, nil
	}
	b.records, b.paired, b.pending = rows, current, nil
	return current, Membership{rows}, nil
}
