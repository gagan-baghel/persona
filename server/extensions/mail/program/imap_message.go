package program

import "context"

func (s *Service) GetMessage(ctx context.Context, account string, uid uint32, box string) (*MailMessage, error) {
	out, err := s.imap().GetMessage(ctx, account, uid, box, 0)
	return out, hostError(err)
}

func (s *Service) SeenFlags(ctx context.Context, account, box string, uids []uint32) (map[uint32]bool, error) {
	out, err := s.imap().SeenFlags(ctx, account, box, uids)
	return out, hostError(err)
}

func (s *Service) SetFlags(ctx context.Context, account string, uid uint32, req SetFlagsRequest) error {
	return hostError(s.imap().SetFlags(ctx, account, uid, req))
}
