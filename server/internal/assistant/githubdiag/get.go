package githubdiag

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// connectorNotFound: the connector's error for a 404 or 422 ("GitHub GET <path>: 404 …").
var connectorNotFound = lazyre.New(`: (404|422)\b`)

// Get reads through the connector or an authenticated GitHub transport.
func Get(ctx context.Context, base string, client *http.Client, via func(context.Context, string, any) (bool, error), path string, out any) error {
	if via != nil {
		if ok, err := via(ctx, path, out); ok {
			if err != nil {
				if m := connectorNotFound.FindStringSubmatch(err.Error()); m != nil {
					if m[1] == "422" {
						return ErrUnprocessable
					}
					return ErrNotFound
				}
			}
			return err
		}
	}
	token := ""
	if base == "https://api.github.com" {
		cli, err := HasCLI(ctx)
		if err != nil {
			return fmt.Errorf("GitHub CLI identification interrupted: %w", err)
		}
		if cli {
			return CLIGet(ctx, path, out)
		}
		token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
		if token == "" {
			token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
		}
		if token == "" {
			return fmt.Errorf("%w: authenticated GitHub CLI unavailable and no environment authorization (no anonymous fallback)", ErrUnconfigured)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "persona-hub")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		// Environment authorization is only for this host, never a redirected request.
		authenticated := *client
		authenticated.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &authenticated
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub network error: %s", Diagnostic(err.Error()))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		// Preserve diagnostics while keeping the compare endpoint's missing-commit semantics.
		return fmt.Errorf("%w: %w", ErrNotFound, ResponseError(resp))
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %w", ErrUnprocessable, ResponseError(resp))
	case resp.StatusCode != http.StatusOK:
		return ResponseError(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}
