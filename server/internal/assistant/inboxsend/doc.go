// Package inboxsend owns the pure coordination and classification rules for an Inbox
// reply send (Phase 3 Track I2, #34262): draft/reply-card version verification,
// per-item repeat dedup decisions, in-doubt detection and the client-facing failure
// retention table.
//
// It imports neither the assistant root nor the book: the root owns the mutable
// InboxItem graph, the per-item mutex and the HTTP/i18n rendering, and maps the strong
// wire/error values into this package's typed inputs. Every rule computes from its
// arguments, so it is a library and is unit/race tested without a Service.
//
//persona:layer library
package inboxsend
