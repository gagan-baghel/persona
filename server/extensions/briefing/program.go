//persona:layer application
package briefing

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/nwverse/persona/sdk/go/ext"
)

//go:embed manifest.json
var Manifest []byte

//go:embed locales/en.json
var english []byte

//go:embed locales/zh-Hans.json
var chinese []byte

//go:embed locales/ja.json
var japanese []byte

var Locales = map[string][]byte{"en": english, "zh-Hans": chinese, "ja": japanese}

func Program() ext.Program {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /prepare", func(out http.ResponseWriter, req *http.Request) {
		var facts snapshot
		decoder := json.NewDecoder(http.MaxBytesReader(out, req.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&facts) != nil || decoder.Decode(new(any)) != io.EOF || facts.At.IsZero() {
			out.WriteHeader(http.StatusBadRequest)
			return
		}
		out.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(out).Encode(prepare(facts))
	})
	return ext.Program{ID: "briefing", Version: "1.0.0", Manifest: Manifest, HTTP: mux}
}

func Run(ctx context.Context, _ string) error {
	if len(os.Args) > 1 && os.Args[1] == "manifest" {
		_, err := os.Stdout.Write(Manifest)
		return err
	}
	program := Program()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	serveHTTP, err := ext.BindHTTP(ctx, ext.Env().Socket, program.HTTP)
	if err != nil {
		return err
	}
	httpDone := make(chan error, 1)
	go func() {
		httpDone <- serveHTTP()
		stop()
	}()
	rpcDone := make(chan error, 1)
	go func() { rpcDone <- ext.Serve(ctx, os.Stdin, os.Stdout, program) }()
	select {
	case <-ctx.Done():
	case err = <-rpcDone:
		if errors.Is(err, io.EOF) {
			err = nil
		}
	}
	stop()
	return errors.Join(err, <-httpDone)
}
