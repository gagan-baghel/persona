package github

import "context"

// An inbox row's picture (#10931, docs/assistant/inbox.md "Connector: GitHub"). A pull request or an issue has none of
// its own, so the row answers who is waiting on the user there: the newest move by someone other than the user
// (a comment, a review, a comment on a line, else opening the thread). When every move is the user's own, it shows
// the repository owner's picture (the organisation's or the person's); so does a CI failure (GitHub Actions). The ref
// is the conversation page's ("avatar:<login>:<version>"), and Media serves it whether or not that page was read.

// rowAvatar is a PR's or an issue's row picture: moves are its comments and reviews, oldest first, author opened it,
// n is its notification and me the account in use.
func (c *Poller) rowAvatar(ctx context.Context, moves []move, author User, n Notification, me string) string {
	for i := len(moves) - 1; i >= 0; i-- {
		if by := moves[i].by; someoneElse(by.Login, me) {
			if ref := c.io.AvatarRef(ctx, by.Login, by.AvatarURL); ref != "" {
				return ref
			}
		}
	}
	if someoneElse(author.Login, me) {
		if ref := c.io.AvatarRef(ctx, author.Login, author.AvatarURL); ref != "" {
			return ref
		}
	}
	return c.ownerAvatar(ctx, n)
}

// ownerAvatar is the picture of n's repository owner, "" when GitHub named none.
func (c *Poller) ownerAvatar(ctx context.Context, n Notification) string {
	o := n.Repository.Owner
	return c.io.AvatarRef(ctx, o.Login, o.AvatarURL)
}

// Deleted accounts have no login.
func someoneElse(login, me string) bool {
	return login != "" && !SameAccount(login, me)
}
