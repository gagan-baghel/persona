package larkcli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/nwverse/persona/server/internal/cliwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

// ReleaseCardRule is the module contract for an opt-in provider mapping.
type ReleaseCardRule = cliwire.ReleaseCardRule

func releaseRulePathRE(r ReleaseCardRule) (*regexp.Regexp, error) {
	if r.BotID == "" || (r.BotIDType != "app_id" && r.BotIDType != "open_id") || r.Host == "" || strings.ToLower(r.Host) != r.Host || strings.ContainsAny(r.Host, "/:@?#") || !strings.HasPrefix(r.Path, "/") || strings.Count(r.Path, "{scope}") != 1 || strings.Count(r.Path, "{id}") != 1 {
		return nil, fmt.Errorf("invalid release card rule")
	}
	if (&connectorwire.ReleaseEntity{Platform: r.Platform, Site: r.Site, Scope: "scope", ID: "id"}).Key() == "" {
		return nil, fmt.Errorf("invalid release identity")
	}
	pattern := regexp.QuoteMeta(r.Path)
	pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta("{scope}"), `(?P<scope>[^/]+)`)
	pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta("{id}"), `(?P<id>[^/]+)`)
	return regexp.Compile("^" + pattern + "$")
}

var releaseLinks = lazyre.New(`https://[^\s<>\[\]()"']+`)

func releaseFromMessage(m adapter.Message, rules []ReleaseCardRule) *connectorwire.ReleaseEntity {
	if m.Deleted || m.ChatType != "p2p" || m.MsgType != "interactive" || (!senderIsBot(m.Sender) || m.Sender.SenderType != "app") {
		return nil
	}
	var entity *connectorwire.ReleaseEntity
	for _, rule := range rules {
		if m.Sender.ID != string(rule.BotID) || m.Sender.IDType != string(rule.BotIDType) {
			continue
		}
		re, err := releaseRulePathRE(rule)
		if err != nil {
			continue
		}
		for _, link := range releaseLinks.FindAllString(messageText(m), -1) {
			u, err := url.Parse(link)
			if err != nil || u.Scheme != "https" || u.User != nil || u.Host != rule.Host || u.Fragment != "" || strings.Contains(u.EscapedPath(), "%") {
				continue
			}
			queryOK := true
			for key, value := range rule.Query {
				if values := u.Query()[key]; len(values) != 1 || values[0] != value {
					queryOK = false
				}
			}
			if !queryOK {
				continue
			}
			match := re.FindStringSubmatch(u.Path)
			if match == nil {
				continue
			}
			e := &connectorwire.ReleaseEntity{Platform: rule.Platform, Site: rule.Site, Scope: match[re.SubexpIndex("scope")], ID: connectorwire.ReleaseID(match[re.SubexpIndex("id")])}
			if e.Key() == "" {
				continue
			}
			if entity != nil && entity.Key() != e.Key() {
				return nil
			}
			entity = e
		}
	}
	return entity
}

func (c *Connector) messageRelease(m adapter.Message) *connectorwire.ReleaseEntity {
	c.inboxMu.Lock()
	rules := c.releaseCardRules
	c.inboxMu.Unlock()
	return releaseFromMessage(m, rules)
}

func releaseSuffix(e *connectorwire.ReleaseEntity) string {
	sum := sha256.Sum256([]byte(e.Key()))
	return hex.EncodeToString(sum[:])
}

func (c *Connector) releaseMessageKey(m adapter.Message) string {
	key := messageKey(m)
	if e := c.messageRelease(m); e != nil {
		key += ":release:" + releaseSuffix(e)
	}
	return key
}

// releaseSeenKey keeps card edits distinct while retaining the original message as the reply target.
func releaseSeenKey(m adapter.Message, rules []ReleaseCardRule) string {
	if releaseFromMessage(m, rules) == nil {
		return m.MessageID
	}
	sum := sha256.Sum256([]byte(messageText(m)))
	return m.MessageID + ":release:" + hex.EncodeToString(sum[:])
}

// releaseMessageID recovers the original opaque source message ID at the reply boundary.
func releaseMessageID(last string) string {
	id, digest, ok := strings.Cut(last, ":release:")
	if ok && len(digest) == 64 {
		if _, err := hex.DecodeString(digest); err == nil {
			return id
		}
	}
	return last
}
