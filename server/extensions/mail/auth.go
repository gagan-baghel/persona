package mail

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/emersion/go-sasl"
)

// XOAUTH2Payload is the SASL XOAUTH2 initial response: "user=<email>^Aauth=Bearer <token>^A^A".
func XOAUTH2Payload(user, token string) []byte {
	return []byte("user=" + user + "\x01auth=Bearer " + token + "\x01\x01")
}

// xoauth2Client implements SASL XOAUTH2 for IMAP AUTHENTICATE and SMTP AUTH.
type xoauth2Client struct {
	user, token string
	done        bool
}

func (c *xoauth2Client) Start() (string, []byte, error) {
	return "XOAUTH2", XOAUTH2Payload(c.user, c.token), nil
}

// Next answers the server's error challenge (a JSON status) with an empty response, which makes
// the server finish with a normal NO / 535 carrying the reason.
func (c *xoauth2Client) Next(challenge []byte) ([]byte, error) {
	if c.done {
		return nil, errors.New("mail: XOAUTH2 server sent too many challenges")
	}
	c.done = true
	return []byte{}, nil
}

func NewXOAUTH2Client(user, token string) sasl.Client {
	return &xoauth2Client{user: user, token: token}
}

// Guard the actual handoff, even if a caller prepared AUTH before deletion.
type SMTPClient struct {
	client  sasl.Client
	check   func() error
	account *MailAccount
	token   string
}

func (c *SMTPClient) Start() (string, []byte, error) {
	if err := c.check(); err != nil {
		return "", nil, err
	}
	return c.client.Start()
}

func (c *SMTPClient) Next(challenge []byte) ([]byte, error) {
	return c.client.Next(challenge)
}

func SMTPAuth(a *MailAccount, token string, check func() error) (*SMTPClient, error) {
	var client sasl.Client
	switch a.Auth {
	case AuthOAuth2:
		client = NewXOAUTH2Client(a.Username, token)
	case "", AuthPassword:
		client = sasl.NewPlainClient("", a.Username, a.Password)
	default:
		return nil, fmt.Errorf("mail: unsupported auth %q", a.Auth)
	}
	return &SMTPClient{client, check, a, token}, nil
}

// LoginError strips reflected credentials (including a whole SASL initial
// response) before an upstream error reaches a log or the account list.
func LoginError(a *MailAccount, token string, err error) error {
	if err == nil {
		return nil
	}
	secret := a.Password
	payload := []byte("\x00" + a.Username + "\x00" + secret)
	if a.Auth == AuthOAuth2 {
		secret = token
		payload = XOAUTH2Payload(a.Username, token)
	}
	msg := err.Error()
	echo := func(value string) bool { return value != "" && strings.Contains(msg, value) }
	if echo(secret) || echo(base64.StdEncoding.EncodeToString(payload)) || a.OAuth != nil && echo(a.OAuth.RefreshToken) {
		return userErr("mail: authentication failed")
	}
	return err
}

func (c *SMTPClient) LoginError(err error) error { return LoginError(c.account, c.token, err) }
