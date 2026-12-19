//persona:layer application
package webpublishing

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

//go:embed manifest.json
var Manifest []byte

//go:embed locales
var resources embed.FS

func resource(name string) []byte {
	data, err := resources.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return data
}

var Locales = map[string][]byte{
	"en": resource("locales/en.json"), "zh-Hans": resource("locales/zh-Hans.json"), "ja": resource("locales/ja.json"),
}

type publishArgs struct {
	Action     string `json:"action,omitempty"`
	Title      string `json:"title,omitempty"`
	Summary    string `json:"summary,omitempty"`
	HTML       string `json:"html,omitempty"`
	SourcePath string `json:"source_path,omitempty"`
	Machine    string `json:"machine,omitempty"`
	FromView   *struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	} `json:"from_view,omitempty"`
	TargetArtifactID    string          `json:"target_artifact_id,omitempty"`
	DraftID             string          `json:"draft_id,omitempty"`
	NetworkLevel        string          `json:"network_level,omitempty"`
	DownloadsPolicy     string          `json:"downloads_policy,omitempty"`
	SuggestedExpiryDays *int            `json:"suggested_expiry_days,omitempty"`
	Note                string          `json:"note,omitempty"`
	Scope               string          `json:"scope,omitempty"`
	Key                 string          `json:"key,omitempty"`
	Value               json.RawMessage `json:"value,omitempty"`
	IfMatch             *int64          `json:"if_match,omitempty"`
	Prefix              string          `json:"prefix,omitempty"`
	Limit               int             `json:"limit,omitempty"`
	Cursor              string          `json:"cursor,omitempty"`
	IncludeValues       bool            `json:"include_values,omitempty"`
	Enabled             *bool           `json:"enabled,omitempty"`
}

const (
	publish  = "webpublishing_publish"
	shares   = "webpublishing_shares_list"
	comments = "webpublishing_comments_get"
)

type publishPlan struct {
	Action      string `json:"action"`
	GuestAppend string `json:"guest_append,omitempty"`
}

func decode(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected data after the arguments object")
	}
	return nil
}

func prepare(call wire.MCPToolCallParams) (any, error) {
	switch call.Contribution {
	case publish:
		var args publishArgs
		if err := decode(call.Args, &args); err != nil {
			return nil, err
		}
		plan := publishPlan{Action: args.Action}
		if plan.Action == "" {
			plan.Action = "publish"
		}
		if args.Enabled != nil {
			plan.GuestAppend = "off"
			if *args.Enabled {
				plan.GuestAppend = "on"
			}
		}
		if plan.Action == "publish" {
			sources := 0
			for _, present := range []bool{strings.TrimSpace(args.HTML) != "", strings.TrimSpace(args.SourcePath) != "", args.FromView != nil} {
				if present {
					sources++
				}
			}
			if sources != 1 {
				return nil, errors.New("web_publish: specify exactly one of html, source_path, or from_view")
			}
			if args.SuggestedExpiryDays != nil {
				switch *args.SuggestedExpiryDays {
				case 0, 1, 7, 30:
				default:
					return nil, errors.New("web_publish: suggested_expiry_days must be 1, 7, 30, or 0 (long-term)")
				}
			}
		}
		return plan, nil
	case shares:
		var query struct {
			SourceMachine  string `json:"source_machine"`
			SourceSession  string `json:"source_session"`
			IncludeRevoked bool   `json:"include_revoked"`
		}
		if err := decode(call.Args, &query); err != nil {
			return nil, err
		}
		query.SourceMachine = strings.TrimSpace(query.SourceMachine)
		query.SourceSession = strings.TrimSpace(query.SourceSession)
		return query, nil
	case comments:
		var query struct {
			ID              string `json:"id"`
			SectionKey      string `json:"section_key"`
			IncludeComments bool   `json:"include_comments"`
		}
		query.IncludeComments = true
		if err := decode(call.Args, &query); err != nil {
			return nil, err
		}
		query.ID = strings.TrimSpace(query.ID)
		query.SectionKey = strings.TrimSpace(query.SectionKey)
		if query.ID == "" {
			return nil, errors.New("id is required")
		}
		return query, nil
	}
	return nil, errors.New("unknown contribution")
}

func call(_ context.Context, params wire.MCPToolCallParams) (wire.MCPToolCallResult, error) {
	if len(params.Args) == 0 {
		params.Args = wire.MCPToolArguments(`{}`)
	}
	plan, err := prepare(params)
	if err != nil {
		return wire.MCPToolCallResult{}, &ext.Error{Code: "invalid_params", Message: err.Error()}
	}
	raw, err := json.Marshal(plan)
	return wire.MCPToolCallResult{Text: string(raw)}, err
}

func render(out http.ResponseWriter, req *http.Request) {
	var text string
	switch req.URL.Path {
	case "/shares":
		var result reviewsListResult
		if json.NewDecoder(req.Body).Decode(&result) != nil {
			out.WriteHeader(http.StatusBadRequest)
			return
		}
		text = formatReviewSharesList(result)
	case "/comments", "/summary":
		var result reviewsGetResult
		if json.NewDecoder(req.Body).Decode(&result) != nil {
			out.WriteHeader(http.StatusBadRequest)
			return
		}
		text = formatReviewCommentsGet(result, req.URL.Path == "/comments")
	default:
		out.WriteHeader(http.StatusNotFound)
		return
	}
	out.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(out).Encode(text)
}

func Program() ext.Program {
	return ext.Program{ID: "web-publishing", Version: "1.0.0", Manifest: Manifest, HTTP: http.HandlerFunc(render),
		Namespaces: map[string]ext.Handler{ext.MCPToolsNamespace: ext.Methods{"call": ext.Method(call)}.For(publish, shares, comments)}}
}

func Run(ctx context.Context, _ string) error {
	if len(os.Args) > 1 && os.Args[1] == "manifest" {
		_, err := os.Stdout.Write(Manifest)
		return err
	}
	socket := ext.Env().Socket
	if socket == "" {
		return errors.New("missing extension HTTP socket")
	}
	program := Program()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	serveHTTP, err := ext.BindHTTP(ctx, socket, program.HTTP)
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
