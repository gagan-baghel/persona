package kbdocadapt

import (
	"context"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	"github.com/nwverse/persona/server/internal/kb"
)

// Adapter forwards the coarse-grained kbdoc use cases one-for-one to one
// Core *kb.KBDoc surface. It owns no transaction, lock, journal or recovery
// logic and adds no behaviour of its own beyond the nil-engine guard. Its
// method set matches the domain-neutral kbdoc store surface structurally, so an
// optional feature's port is satisfied without this Core package importing it;
// the feature's composition root holds the compile-time interface assertion.
type Adapter struct {
	docs *kb.KBDoc
}

// New binds the adapter to an engine's KBDoc surface. A nil engine yields a
// fail-closed adapter: every call returns a kbdoc unavailable error instead
// of dereferencing a missing store.
func New(e *kb.Engine) *Adapter {
	a := &Adapter{}
	if e != nil {
		a.docs = e.KBDoc()
	}
	return a
}

func (a *Adapter) Commit(ctx context.Context, c kbdoc.Commit) (kbdoc.CommitReceipt, error) {
	if a.docs == nil {
		return kbdoc.CommitReceipt{}, unavailable()
	}
	return a.docs.CommitDomain(ctx, c)
}

func (a *Adapter) UpdateBook(ctx context.Context, id kbdoc.DomainID, p kbdoc.BookPatch) (int64, error) {
	if a.docs == nil {
		return 0, unavailable()
	}
	return a.docs.UpdateBook(ctx, id, p)
}

func (a *Adapter) PutAsset(ctx context.Context, id kbdoc.DomainID, asset kbdoc.AssetPut) (kbdoc.AssetRef, error) {
	if a.docs == nil {
		return kbdoc.AssetRef{}, unavailable()
	}
	return a.docs.PutAsset(ctx, id, asset)
}

func (a *Adapter) GetAsset(ctx context.Context, id kbdoc.DomainID, assetID kbdoc.AssetID, offset, max int64) (kbdoc.AssetChunk, error) {
	if a.docs == nil {
		return kbdoc.AssetChunk{}, unavailable()
	}
	return a.docs.GetAsset(ctx, id, assetID, offset, max)
}

func (a *Adapter) ReadSnapshot(ctx context.Context, id kbdoc.DomainID, parts ...kbdoc.DocKind) (kbdoc.Snapshot, error) {
	if a.docs == nil {
		return kbdoc.Snapshot{}, unavailable()
	}
	return a.docs.ReadSnapshot(ctx, id, parts...)
}

func (a *Adapter) ReadPart(ctx context.Context, id kbdoc.DomainID, kind kbdoc.DocKind) (kbdoc.DocPart, error) {
	if a.docs == nil {
		return kbdoc.DocPart{}, unavailable()
	}
	return a.docs.ReadPart(ctx, id, kind)
}

func (a *Adapter) ReadBook(ctx context.Context, id kbdoc.DomainID, book kbdoc.BookName) (kbdoc.BookPatch, error) {
	if a.docs == nil {
		return kbdoc.BookPatch{}, unavailable()
	}
	return a.docs.ReadBook(ctx, id, book)
}

func (a *Adapter) List(ctx context.Context, q kbdoc.ListQuery) (kbdoc.ListPage, error) {
	if a.docs == nil {
		return kbdoc.ListPage{}, unavailable()
	}
	return a.docs.List(ctx, q)
}

func unavailable() error {
	return &kbdoc.Error{Code: kbdoc.CodeUnavailable, Message: "knowledge base engine is not configured"}
}
