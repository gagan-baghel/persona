// Command persona-ext-traex is the standalone TRAE CLI external driver
// plugin. It connects to the Persona node's runtime.sock, discovers TRAE
// sessions from TRAE_HOME and bridges start/send/interrupt/close to the
// Codex-family "traex app-server --stdio" subprocess.
//
// Configuration comes from flags and environment; every value has a safe
// default so the process works under the node's relay socket injection.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nwverse/persona/integrations/traex/internal/driver"
)

// version is the plugin build version; overridden by -ldflags in releases.
var version = "0.1.0"

func main() {
	fs := flag.NewFlagSet("persona-ext-traex", flag.ContinueOnError)
	socket := fs.String("socket", os.Getenv("PERSONA_RUNTIME_SOCKET"), "runtime.sock path (default: PERSONA_RUNTIME_SOCKET or ~/.persona/runtime.sock)")
	home := fs.String("home", os.Getenv("TRAE_HOME"), "TRAE CLI home (default: TRAE_HOME or ~/.trae/cli)")
	bin := fs.String("bin", firstEnv("TRAEX_BIN", "TRAE_BIN"), "TRAE executable path or name")
	appArgs := fs.String("app-args", "", "comma-separated extra args before app-server --stdio")
	poll := fs.Duration("poll-interval", 2*time.Second, "on-disk rescan interval")
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *showVersion {
		log.Printf("persona-ext-traex %s", version)
		return
	}

	args := splitArgs(*appArgs)
	d, err := driver.New(driver.Config{
		SocketPath:   *socket,
		Home:         *home,
		Bin:          *bin,
		AppArgs:      args,
		Version:      version,
		PollInterval: *poll,
	})
	if err != nil {
		log.Fatalf("persona-ext-traex: %v", err)
	}
	// The standalone process has no in-process owner callback: bridge every
	// app-server approval to the node/owner over interaction.create, failing
	// closed when the node cannot decide.
	d.UseNodeApproval()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := d.Start(ctx); err != nil {
		log.Fatalf("persona-ext-traex: start: %v", err)
	}
	log.Printf("persona-ext-traex %s started (home=%s)", version, d.Home())

	// Publish an initial descriptor; the SDK already sent it in hello, but
	// probing the CLI lets the descriptor carry its observed version. Wait for
	// the first hello first: Start only launches the async connect loop, so a
	// probe that publishes before readiness would be dropped and never retried
	// while the connection stays up.
	go func() {
		readyCtx, cancelReady := context.WithTimeout(context.Background(), 15*time.Second)
		if _, err := d.WaitReady(readyCtx); err != nil {
			cancelReady()
			log.Printf("persona-ext-traex: CLI probe skipped: node not ready: %v", err)
			return
		}
		cancelReady()
		probeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if changed, err := d.ProbeAndPublish(probeCtx); err != nil {
			log.Printf("persona-ext-traex: CLI probe skipped: %v", err)
		} else if changed {
			log.Printf("persona-ext-traex: descriptor updated with CLI version")
		}
	}()

	<-ctx.Done()
	log.Printf("persona-ext-traex: shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = shutdownCtx
	if err := d.Close(); err != nil {
		log.Printf("persona-ext-traex: close: %v", err)
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

func splitArgs(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
