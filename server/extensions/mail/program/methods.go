package program

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/sdk/go/wire"
	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

// Methods exposes the connector protocol and the existing authenticated Mail routes.
func (s *Service) Methods() ext.Handler {
	var manifest wire.ConnectorManifest
	var m wire.Manifest
	if err := json.Unmarshal(portable.Manifest, &m); err != nil {
		panic(err)
	}
	b, _ := json.Marshal(m.Contributes.Connectors[0])
	if err := json.Unmarshal(b, &manifest); err != nil {
		panic(err)
	}
	manifest.Protocol = 2
	var actions, reads wire.ConnectorTools
	for _, tool := range s.Tools() {
		if tool.Name == ToolMove || tool.Name == ToolSend {
			actions.Tools = append(actions.Tools, tool)
		} else {
			reads.Tools = append(reads.Tools, tool)
		}
	}
	handler := s.Handler()
	var pending moves
	var applied writes[mailwire.Result]
	methods := ext.Methods{
		"manifest": ext.Method(func(context.Context, wire.ConnectorParams) (wire.ConnectorManifest, error) { return manifest, nil }),
		"status": ext.Method(func(context.Context, wire.ConnectorParams) (wire.ConnectorStatus, error) {
			return wire.ConnectorStatus{State: wire.ConnectorStateOk}, nil
		}),
		"tools.list":   ext.Method(func(context.Context, wire.ConnectorParams) (wire.ConnectorTools, error) { return reads, nil }),
		"actions.list": ext.Method(func(context.Context, wire.ConnectorParams) (wire.ConnectorTools, error) { return actions, nil }),
		"tools.call": ext.Method(func(ctx context.Context, p mailwire.Call) (wire.ConnectorCallResult, error) {
			if p.Name == ToolSend || p.Name == ToolMove {
				return wire.ConnectorCallResult{}, ext.Unsupported(p.Name)
			}
			result := s.Call(i18n.With(ctx, i18n.Lang(p.Language)), p.Name, p.Args, nil)
			if result.IsError {
				return wire.ConnectorCallResult{}, errors.New(result.Content[0].Text)
			}
			return wire.ConnectorCallResult{Text: result.Content[0].Text}, nil
		}),
		"tools.json": ext.Method(func(ctx context.Context, p mailwire.Call) (mailwire.JSONResult, error) {
			raw, ok, err := s.CallJSON(ctx, p.Name, p.Args)
			return mailwire.JSONResult{Data: raw, Available: ok}, err
		}),
		"actions.describe": ext.Method(func(ctx context.Context, p mailwire.Call) (mailwire.Approval, error) {
			ctx = i18n.With(ctx, i18n.Lang(p.Language))
			out := mailwire.Approval{Action: wire.ConnectorAction{Name: p.Name}}
			switch p.Name {
			case ToolMove:
				summary, apply, err := s.PrepareMove(ctx, p.Args)
				if err != nil {
					return out, moveRPCError(ctx, err)
				}
				out.Summary, out.Token = summary, pending.add(p.Args, apply)
			case ToolSend:
				d, err := portable.ParseSend(p.Args)
				if err != nil {
					return out, err
				}
				out.Summary = portable.SendSummary(d)
				if len(d.Attachments) > 0 {
					out.Files = attachmentSummary(ctx, d)
				}
			default:
				return out, ext.Unsupported(p.Name)
			}
			return out, nil
		}),
		"actions.do": ext.Method(func(ctx context.Context, p mailwire.Apply) (mailwire.Result, error) {
			ctx = i18n.With(ctx, i18n.Lang(p.Language))
			return applied.do(p.RequestID, func() (mailwire.Result, error) {
				var out mailwire.Result
				switch p.Name {
				case ToolMove:
					apply := pending.take(p.Token, p.Args)
					if apply == nil {
						return out, moveRPCError(ctx, moveApprovalRequired)
					}
					result, err := apply(ctx)
					if err != nil {
						return out, moveRPCError(ctx, err)
					}
					raw, err := json.Marshal(result)
					out.Text = string(raw)
					return out, err
				case ToolSend:
					result, ref := s.CallApprovedSend(ctx, p.Args, func(context.Context, string, json.RawMessage) bool { return p.FilesApproved })
					out.Text, out.Failed, out.MessageRef = result.Content[0].Text, result.IsError, ref
					return out, nil
				}
				return out, ext.Unsupported(p.Name)
			})
		}),
		"archive.changes": ext.Method(s.changes),
		"mail.http": ext.Method(func(ctx context.Context, p mailwire.HTTPRequest) (mailwire.HTTPResponse, error) {
			lang := i18n.Lang(p.Language)
			r, err := http.NewRequestWithContext(i18n.With(ctx, lang), p.Method, p.URI, bytes.NewReader(p.Body))
			if err != nil {
				return mailwire.HTTPResponse{}, err
			}
			r.Header = p.Header
			w := httptest.NewRecorder()
			handler.ServeHTTP(localWriter{w, lang}, r)
			return mailwire.HTTPResponse{Code: w.Code, Header: w.Header(), Body: w.Body.Bytes()}, nil
		}),
		"mail.accounts": ext.Method(func(context.Context, wire.Empty) ([]MailAccount, error) { return s.ListAccounts() }),
		"mail.add":      ext.Method(func(_ context.Context, p AddAccountRequest) (*MailAccount, error) { return s.AddAccount(p) }),
		"mail.delete": ext.Method(func(_ context.Context, p mailwire.MessageRef) (wire.Empty, error) {
			return wire.Empty{}, s.DeleteAccount(p.Account.String())
		}),
		"mail.export": ext.Method(func(_ context.Context, p mailwire.MessageRef) ([]byte, error) {
			return s.ExportAccount(p.Account.String())
		}),
		"mail.import": ext.Method(func(_ context.Context, data []byte) (*MailAccount, error) { return s.ImportAccount(data) }),
		"mail.folders": ext.Method(func(ctx context.Context, p mailwire.MessageRef) ([]string, error) {
			return s.IntakeMailboxes(ctx, p.Account.String())
		}),
		"mail.list": ext.Method(s.ListMessages),
		"mail.message": ext.Method(func(ctx context.Context, p mailwire.MessageRef) (mailwire.Body, error) {
			m, err := s.GetMessage(ctx, p.Account.String(), p.UID, p.Mailbox)
			return mailwire.Body{Message: m, Degraded: m != nil && m.BodyDegraded}, err
		}),
		"mail.flags": ext.Method(func(ctx context.Context, p mailwire.MessageRef) (map[uint32]bool, error) {
			return s.SeenFlags(ctx, p.Account.String(), p.Mailbox, p.UIDs)
		}),
		"mail.file": ext.Method(func(ctx context.Context, p mailwire.MessageRef) (mailwire.File, error) {
			a, data, err := s.FetchAttachment(ctx, p.Account.String(), p.UID, p.Mailbox, p.Attachment.String(), min(p.Max, MaxSavedAttachment))
			return mailwire.File{Metadata: a, Data: data}, err
		}),
		"mail.reply":    ext.Method(func(ctx context.Context, p SendRequest) (wire.Empty, error) { return wire.Empty{}, s.Send(ctx, p) }),
		"mail.guide":    ext.Method(func(_ context.Context, p [2]string) (string, error) { return s.PasswordGuide(p[0], p[1]), nil }),
		"mail.readable": ext.Method(func(_ context.Context, html string) (string, error) { return ReadableText(html), nil }),
		"mail.plain":    ext.Method(func(_ context.Context, html string) (string, error) { return PlainText(html), nil }),
	}.For(id)
	return func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		out, err := methods(ctx, method, raw)
		if err == nil {
			return out, nil
		}
		if code := mailwire.ErrorCode(err); code != "" {
			return nil, &ext.Error{Code: code, Message: err.Error()}
		}
		var coded interface{ Code() string }
		if errors.As(err, &coded) {
			return nil, &ext.Error{Code: coded.Code(), Message: err.Error()}
		}
		return out, err
	}
}

type localWriter struct {
	http.ResponseWriter
	lang i18n.Lang
}

func (w localWriter) Lang() i18n.Lang { return w.lang }

func moveRPCError(ctx context.Context, err error) error {
	failure := moveResponseError(err)
	return &ext.Error{Code: failure.Code(), Message: i18n.Localize(failure, i18n.From(ctx))}
}

// A token names the exact resolved destination and UID set, including the
// folder generation. Never re-resolve a move after the user has approved it.
type moves struct {
	mu      sync.Mutex
	pending map[string]pendingMove
}
type pendingMove struct {
	args    string
	expires time.Time
	apply   mailwire.PreparedMove
}

func (m *moves) add(args json.RawMessage, apply mailwire.PreparedMove) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil {
		m.pending = make(map[string]pendingMove)
	}
	now := time.Now()
	for token, p := range m.pending {
		if !now.Before(p.expires) {
			delete(m.pending, token)
		}
	}
	token := rand.Text()
	m.pending[token] = pendingMove{string(args), now.Add(15 * time.Minute), apply}
	return token
}

func (m *moves) take(token string, args json.RawMessage) mailwire.PreparedMove {
	m.mu.Lock()
	defer m.mu.Unlock()
	move := m.pending[token]
	delete(m.pending, token)
	if move.args != string(args) || !time.Now().Before(move.expires) {
		return nil
	}
	return move.apply
}

func WithLanguage(ctx context.Context, lang string) context.Context {
	return i18n.With(ctx, i18n.Lang(lang))
}
