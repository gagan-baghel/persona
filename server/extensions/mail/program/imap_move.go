package program

import (
	"context"
	"errors"

	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

type moveError struct{ portable.MoveError }

func (e moveError) Error() string           { return e.Text(i18n.En) }
func (e moveError) Text(l i18n.Lang) string { return i18n.T(l, e.Key()) }

var (
	invalidMove          = moveError{portable.InvalidMove}
	moveApprovalRequired = moveError{portable.MoveApprovalRequired}
)

func moveHostError(err error) error {
	var failure portable.MoveError
	if errors.As(err, &failure) {
		return moveError{failure}
	}
	return hostError(err)
}

type moveFailure interface {
	error
	Code() string
	HTTPStatus() int
}

func moveResponseError(err error) moveFailure {
	var coded moveFailure
	if errors.As(err, &coded) {
		return coded
	}
	if errors.Is(err, ErrTimedOut) {
		err = portable.ErrTimedOut
	}
	return moveError{portable.MoveResponseError(err)}
}

func (s *Service) moves(ctx context.Context) *portable.Moves {
	l := i18n.From(ctx)
	return s.imap().Moves(func(key string, args map[string]any) string {
		return i18n.T(l, key, args)
	}, s.beforeBatchChunk)
}

func (s *Service) moveMessage(ctx context.Context, accountID string, uid uint32, req MoveRequest) (MoveResult, error) {
	result, err := s.moves(ctx).MoveMessage(ctx, accountID, uid, req)
	return result, moveHostError(err)
}

func (s *Service) moveMessages(ctx context.Context, accountID string, req BatchMoveRequest) (BatchMoveResult, error) {
	result, err := s.moves(ctx).MoveMessages(ctx, accountID, req)
	return result, moveHostError(err)
}
