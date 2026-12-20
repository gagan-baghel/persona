// Package recordingext is the standalone recording standard extension.
//
// Wave B state (Tracking #34719): the extension owns the manifest, the stdio
// program entry point, the domain-neutral kbport.Store and sessionport.Port
// contracts, and the pure algorithm packages (echo, livealgo, materialalgo,
// minutesalgo, recapalgo). The Core side binds the store through
// server/internal/kb/kbdocadapt and the session port through
// server/internal/meetingsession/meetingsessionapp.PortAdapter. The runtime
// writers, the write-path cutover, the HTTP routes and the audio WebSocket
// still run in server/internal/modules/recording; moving them behind these
// ports is the Wave C runtime cutover. The extension remains registered
// default-off as a transitional builtin_standard until that migration lands.
//
// The package is the extension composition root and its built-in subcommand
// entry. Run owns the stdio lifecycle (the manifest probe plus a
// signal-cancelable serve loop), so it is an application-layer package; the
// protocol loop lives in the SDK and the kb locking/recovery in Core.
//
//persona:layer application
package recordingext

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/nwverse/persona/sdk/go/ext"
)

const (
	extensionID      = "recording"
	extensionVersion = "0.1.0"
)

// Manifest is the embedded extension manifest, shared by the standalone binary
// (cmd/recording), the built-in subcommand (personad recording) and the
// composition root's builtinext.RegisterStandard descriptor.
//
//go:embed manifest.json
var Manifest []byte

// Program builds the recording extension program. Wave B ships the stdio
// handshake and the kbport/sessionport contracts plus the pure algorithm
// packages; it declares no RPC namespace or tool yet, so it adds no public
// contract ID. The manifest's single events/kb.changed subscription reuses
// the frozen "events" point and kb.read scope; the platform rejects a manifest
// with zero contributions (extension "contributes: nothing"), and the event
// handler and the runtime writers arrive with the Wave C cutover. The
// kbport.Store is bound host-side by server/internal/kb/kbdocadapt and the
// sessionport.Port by meetingsessionapp.PortAdapter.
func Program() ext.Program {
	return ext.Program{
		ID:       extensionID,
		Version:  extensionVersion,
		Manifest: Manifest,
	}
}

// Run is the built-in subcommand entry (personad recording). It serves the same
// program as the standalone binary; ext.Main also answers the manifest probe the
// host sends before spawning the process.
func Run(ctx context.Context, _ string) error {
	if len(os.Args) > 1 && os.Args[1] == "manifest" {
		_, err := os.Stdout.Write(Manifest)
		return err
	}
	// The built-in subcommand is a process entry: cancel the serve loop on the
	// hub's interrupt/terminate signals, matching sdk/go/ext.Main.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := ext.Serve(ctx, os.Stdin, os.Stdout, Program()); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
