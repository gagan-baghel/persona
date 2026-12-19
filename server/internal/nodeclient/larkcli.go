package nodeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

const LarkCLIReadonlyKind = "lark_cli.readonly_check"

// RunLarkCLI asks the node before executing. Missing/denied approvals execute nothing.
// This PATH shim does not isolate CLI credentials or prevent direct binary execution.
func RunLarkCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "--" {
		fmt.Fprintln(stderr, "lark-cli: Expected -- before arguments.")
		return 2
	}
	gate := os.Getenv("PERSONA_LARK_CLI_GATE")
	if gate == "" {
		return runLarkCLIReadonly(ctx, args[1:], stdin, stdout, stderr)
	}
	base, err := url.Parse(gate)
	if err != nil || base.Scheme != "http" || (base.Hostname() != "127.0.0.1" && base.Hostname() != "::1") || base.Port() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		fmt.Fprintln(stderr, "lark-cli: The Persona wrapper needs an active Persona-managed session."+
			" In a standalone script or unmanaged terminal, run the original lark-cli binary directly.")
		return 1
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "lark-cli: Could not read the current directory.")
		return 1
	}
	body, _ := json.Marshal(nodeproto.CLIInvocation{Args: args[1:], Cwd: cwd})
	approvalCtx, cancel := context.WithTimeout(ctx, HookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(approvalCtx, http.MethodPost, base.String(), bytes.NewReader(body))
	if err != nil {
		return 1
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	res, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "lark-cli: Could not reach the local Persona node approval service."+
			" Check that personad is running. No command was run.")
		return 1
	}
	defer res.Body.Close()
	var approval nodeproto.CLIApproval
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&approval) != nil || (approval.Allow && !filepath.IsAbs(approval.Bin)) {
		fmt.Fprintln(stderr, "lark-cli: The local Persona node returned an invalid approval response."+
			" No command was run. Try again from your Persona session.")
		return 1
	}
	if !approval.Allow {
		reason := approval.Reason
		if reason == "" {
			reason = "Check your session and any pending approval in Persona before retrying."
		}
		fmt.Fprintln(stderr, "lark-cli: Persona did not approve this command.", reason)
		return 1
	}
	return execLarkCLI(ctx, approval, args[1:], stdin, stdout, stderr)
}

func runLarkCLIReadonly(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	lang := i18n.From(ctx)
	for _, key := range []string{"PERSONA_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		tag, _, _ := strings.Cut(os.Getenv(key), ".")
		lang = lang.Or(i18n.Match(tag))
	}
	lang = lang.Or(i18n.En)
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "lark-cli: Could not read the current directory.")
		return 1
	}
	input, _ := json.Marshal(nodeproto.CLIInvocation{Args: args, Cwd: cwd})
	check, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	raw, err := DialInterruptible(check, Request{Kind: LarkCLIReadonlyKind, Input: input, Locale: string(lang)})
	var reply struct {
		nodeproto.CLIApproval
		Error string `json:"error"`
	}
	if err != nil || json.Unmarshal(raw, &reply) != nil || reply.Error != "" ||
		(reply.Allow && !filepath.IsAbs(reply.Bin)) || (!reply.Allow && strings.TrimSpace(reply.Reason) == "") {
		fmt.Fprintln(stderr, "lark-cli:", i18n.T(lang, "node-larkgate.readonly_offline"))
		return 1
	}
	approval := reply.CLIApproval
	if !approval.Allow {
		fmt.Fprintln(stderr, "lark-cli:", approval.Reason, i18n.T(lang, "node-larkgate.readonly_hint"))
		return 1
	}
	return execLarkCLI(ctx, approval, args, stdin, stdout, stderr)
}

func execLarkCLI(ctx context.Context, approval nodeproto.CLIApproval, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.CommandContext(ctx, approval.Bin, append(approval.Prefix, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.Env = LarkCLIEnv(approval.Bin, approval.Prefix)
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode()
		}
		fmt.Fprintln(stderr, "lark-cli: Could not start the approved command.")
		return 1
	}
	return 0
}

// LarkCLIEnv pins both risk probes and execution to the configured account.
func LarkCLIEnv(bin string, prefix []string) []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(strings.ToUpper(entry), "=")
		for _, namespace := range []string{"LARKSUITE_CLI_", "LARK_CLI_", "FEISHU_CLI_", "LARKSUITE_", "LARK_"} {
			if suffix, ok := strings.CutPrefix(key, namespace); ok {
				return strings.HasPrefix(suffix, "PROFILE") || strings.HasPrefix(suffix, "CONFIG") || suffix == "HOME"
			}
		}
		return key == "PATH"
	})
	if i := slices.Index(prefix, "--profile"); i >= 0 && i+1 < len(prefix) && prefix[i+1] != "" {
		env = append(env, "LARKSUITE_CLI_PROFILE="+prefix[i+1])
	}
	return append(env, "PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
}
