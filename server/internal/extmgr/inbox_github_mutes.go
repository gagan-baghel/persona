package extmgr

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// GitHub options project Inbox mutes for display. Only older clients replace the list.
const githubMutedRepos = "muted_repos"

type repoMuteChange struct {
	Repo  string `json:"repo"`
	Muted *bool  `json:"muted"`
}

// A settings row has the repository name, not an Inbox item or mute ID.
// Resolve only that row, so edits to other repositories cannot be lost.
func (h *Manager) changeGitHubMute(ctx context.Context, repo string, muted bool) error {
	if muted {
		if err := checkGitHubMute(repo); err != nil {
			return invalidConnectorPreference{err}
		}
		return h.setGitHubMutes(ctx, []string{repo}, true)
	}
	inbox := builtinSources{h}
	mutes, err := inbox.Mutes(ctx, "github")
	if err != nil {
		return err
	}
	for _, m := range mutes {
		if m.Tag == connector.TagRepo && strings.EqualFold(m.Name, repo) {
			return inbox.Unmute(ctx, m.ID)
		}
	}
	return nil
}

func checkGitHubMute(repo string) error {
	if !githubwire.ValidRepo(repo) {
		return i18n.ErrEnglish("inbox-errors.muted_repository", i18n.Args{"repo": strconv.Quote(repo)})
	}
	return nil
}

func (h *Manager) githubMutes(ctx context.Context) {
	if _, ok := connector.As[connector.Options](h.connectorOf("github")); !ok {
		return
	}
	if err := h.changeConnectorSettings(ctx, "github", connectorPatch{migrateMutes: true}); err != nil {
		h.logf("inbox: github's muted repositories: %v", err)
	}
}

// withGitHubMutes is GitHub's options as listed: the muted repositories are the inbox's mutes. While the manager
// can't say there are none (nil: the apps draw no inbox section for GitHub): options without the mutes would show
// nothing muted, and saving them (another setting changed) would unmute every repository.
func (h *Manager) withGitHubMutes(ctx context.Context, raw json.RawMessage) json.RawMessage {
	var opts map[string]json.RawMessage
	if json.Unmarshal(raw, &opts) != nil {
		return raw
	}
	res, err := buswire.Call(ctx, assistantCaller(h.callAssistant), assistantwire.InboxRepoMutesMethod,
		assistantwire.InboxRepoMutes{Source: "github"})
	if err != nil {
		h.logf("inbox: github's muted repositories: %v", err)
		return nil
	}
	if res.Repos == nil {
		res.Repos = []string{}
	}
	opts[githubMutedRepos], _ = json.Marshal(res.Repos)
	out, _ := json.Marshal(opts)
	return out
}

// splitGitHubMutes separates a legacy replacement from the connector options without
// touching Inbox. An empty list clears mutes. Omission and null preserve both Inbox
// mutes and any connector entries still awaiting migration.
func splitGitHubMutes(raw, before json.RawMessage) (json.RawMessage, []string, error) {
	var opts map[string]json.RawMessage
	if json.Unmarshal(raw, &opts) != nil || opts == nil {
		return raw, nil, nil
	}
	var repos []string
	if json.Unmarshal(opts[githubMutedRepos], &repos) == nil && repos != nil {
		for _, repo := range repos {
			if err := checkGitHubMute(repo); err != nil {
				return nil, nil, err
			}
		}
		opts[githubMutedRepos] = json.RawMessage(`[]`)
	} else {
		repos = nil
		delete(opts, githubMutedRepos)
		var cur map[string]json.RawMessage
		if json.Unmarshal(before, &cur) == nil && cur[githubMutedRepos] != nil {
			opts[githubMutedRepos] = cur[githubMutedRepos]
		}
	}
	out, _ := json.Marshal(opts)
	return out, repos, nil
}

func (h *Manager) setGitHubMutes(ctx context.Context, repos []string, add bool) error {
	params := assistantwire.InboxRepoMutes{Source: "github", Set: true, Add: add, Repos: repos}
	_, err := buswire.Call(ctx, assistantCaller(h.callAssistant), assistantwire.InboxRepoMutesMethod, params)
	return err
}
