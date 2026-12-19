package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Ownership reads the actual checkout and the node's signed-in GitHub identity,
// not an agent's report or the PR URL it happened to mention.
func (n *Node) gitPROwnership(ctx context.Context, cwd string, requested string) (map[string]any, error) {
	explicit := requested != ""
	selector := ""
	if explicit {
		_, link, err := parseGitPROwnershipURL(requested)
		if err != nil {
			return nil, err
		}
		selector = link.CanonicalURL
	}
	dir, err := n.gitDir(cwd)
	if err != nil {
		return nil, err
	}
	branch, err := gitPRBranch(ctx, dir)
	if err != nil {
		return nil, err
	}
	head, err := git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	if !explicit {
		selector = branch
	}
	var raw []byte
	if explicit {
		raw, err = ghRun(ctx, dir, 15*time.Second, "pr", "view", selector, "--json", "url,author,headRefName,headRefOid,headRepository,headRepositoryOwner")
	} else {
		raw, err = ghBranchPR(ctx, dir, selector, "url,author,headRefName,headRefOid,headRepository,headRepositoryOwner")
	}
	if err != nil {
		return nil, err
	}

	var pr struct {
		URL    string `json:"url"`
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
		Head           string `json:"headRefName"`
		OID            string `json:"headRefOid"`
		HeadRepository struct {
			Name string `json:"name"`
		} `json:"headRepository"`
		HeadRepositoryOwner struct {
			Login string `json:"login"`
		} `json:"headRepositoryOwner"`
	}
	if err := json.Unmarshal(raw, &pr); err != nil {
		return nil, err
	}
	address, err := url.Parse(pr.URL)
	if err != nil || address.Hostname() == "" {
		return nil, fmt.Errorf("GitHub did not return a valid PR URL")
	}
	if explicit && !strings.EqualFold(pr.URL, selector) {
		return nil, fmt.Errorf("GitHub returned a different pull request")
	}
	if explicit || pr.HeadRepository.Name != "" {
		names, e := git(ctx, dir, "remote")
		if e != nil {
			return nil, e
		}
		matches := false
		for _, name := range strings.Fields(names) {
			remote, e := git(ctx, dir, "remote", "get-url", name)
			if e != nil {
				continue
			}
			id, e := repositorywire.Parse(strings.TrimSpace(remote), "github")
			if e == nil && strings.EqualFold(id.InstanceURL, "https://"+address.Host) && strings.EqualFold(id.Path, pr.HeadRepositoryOwner.Login+"/"+pr.HeadRepository.Name) {
				matches = true
			}
		}
		if !matches {
			return nil, fmt.Errorf("pull request head repository does not match a checkout remote")
		}
	}
	viewer, err := ghRun(ctx, dir, 15*time.Second, "api", "user", "--hostname", address.Hostname(), "--jq", ".login")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"branch": branch, "head_oid": strings.TrimSpace(head), "viewer": strings.TrimSpace(string(viewer)),
		"pr": map[string]string{"url": pr.URL, "author": pr.Author.Login, "head": pr.Head, "head_oid": pr.OID},
	}, nil
}

func parseGitPROwnershipURL(raw string) (repositorywire.Identity, repositorywire.TaskLink, error) {
	id, link, err := repositorywire.ParseTaskLink(raw)
	if err != nil || id.Provider != "github" || link.Kind != "pull_request" {
		return repositorywire.Identity{}, repositorywire.TaskLink{}, &rpc.Error{Code: "git_invalid_pr_url", Message: "invalid GitHub pull request URL"}
	}
	return id, link, nil
}

// Explicit delivery names a review, not the Agent's current checkout. Only the
// authenticated author's review is proven here; automatic discovery still uses
// gitPROwnership and its checkout/push guards.
func (n *Node) gitPRURLIdentity(ctx context.Context, requested string) (map[string]any, error) {
	id, link, err := parseGitPROwnershipURL(requested)
	if err != nil {
		return nil, err
	}
	instance, err := url.Parse(id.InstanceURL)
	if err != nil || instance.Hostname() == "" {
		return nil, fmt.Errorf("invalid GitHub instance URL")
	}
	raw, err := ghRun(ctx, n.home, 15*time.Second, "pr", "view", link.CanonicalURL, "--json", "url,author,headRefName,headRefOid,headRepository,headRepositoryOwner")
	if err != nil {
		return nil, err
	}
	var pr struct {
		URL    string `json:"url"`
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
		Head       string `json:"headRefName"`
		OID        string `json:"headRefOid"`
		Repository struct {
			Name string `json:"name"`
		} `json:"headRepository"`
		Owner struct {
			Login string `json:"login"`
		} `json:"headRepositoryOwner"`
	}
	if err := json.Unmarshal(raw, &pr); err != nil {
		return nil, err
	}
	if !strings.EqualFold(pr.URL, link.CanonicalURL) || pr.Head == "" || pr.OID == "" || pr.Repository.Name == "" || pr.Owner.Login == "" {
		return nil, fmt.Errorf("GitHub did not return the requested pull request's complete identity")
	}
	viewer, err := ghRun(ctx, n.home, 15*time.Second, "api", "user", "--hostname", instance.Hostname(), "--jq", ".login")
	if err != nil {
		return nil, err
	}
	login := strings.TrimSpace(string(viewer))
	if login == "" || !strings.EqualFold(pr.Author.Login, login) {
		return nil, fmt.Errorf("pull request was not authored by the signed-in user")
	}
	return map[string]any{"url_verified": true, "viewer": login, "pr": map[string]string{"url": pr.URL, "author": pr.Author.Login, "head": pr.Head, "head_oid": pr.OID}}, nil
}
