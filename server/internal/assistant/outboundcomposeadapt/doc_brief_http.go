package outboundcomposeadapt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

const (
	docBriefHTTPMaxBytes       = 1 << 20
	docBriefHTTPMaxBodyRunes   = 100000
	docBriefHTTPMaxAskRunes    = 100000
	docBriefHTTPMaxHeaderRunes = 512
	docBriefHTTPMaxDocKeyBytes = 512
	docBriefHTTPInvalidCode    = "doc_brief_invalid_request"
)

type docBriefHTTPRequest struct {
	Title            string `json:"title"`
	RawBody          string `json:"raw_body"`
	Purpose          string `json:"purpose"`
	Operation        string `json:"operation"`
	AudienceRegister string `json:"audience_register"`
	DocKey           string `json:"doc_key"`
	ChatTitle        string `json:"chat_title"`
	Ask              string `json:"ask"`
}

type docBriefHTTPResponse struct {
	FinalDoc         string `json:"final_doc"`
	Applied          bool   `json:"applied"`
	Mode             string `json:"mode"`
	RawBodySHA256    string `json:"raw_body_sha256"`
	FinalDocSHA256   string `json:"final_doc_sha256"`
	AudienceRegister string `json:"audience_register"`
	Reason           string `json:"reason"`
	Outcome          string `json:"outcome"`
}

// RegisterDocBriefRoute binds POST /api/v1/assistant/outbound/doc-brief lazily onto handle without
// widening outboundcomposeadapt.Host.
func RegisterDocBriefRoute(handle func(string, http.HandlerFunc), get func() *Component) {
	if handle == nil {
		return
	}
	handle(assistantwire.RouteOutboundDocBrief, func(w http.ResponseWriter, r *http.Request) {
		var comp *Component
		if get != nil {
			comp = get()
		}
		comp.HandleDocBriefPrepare(w, r)
	})
}

// HandleDocBriefPrepare serves POST /api/v1/assistant/outbound/doc-brief as a strictly read-only
// preparation endpoint (zero external writes, zero approval cards, zero credential changes).
func (c *Component) HandleDocBriefPrepare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		apierr.Write(w, http.StatusMethodNotAllowed, errors.New(http.StatusText(http.StatusMethodNotAllowed)))
		return
	}
	if !requestrole.OwnFullDevice(r) || r.Header.Get(assistantwire.ExtensionHeader) != "" {
		apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
		return
	}
	if r.Body == nil {
		writeDocBriefBadRequest(w)
		return
	}
	var in docBriefHTTPRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, docBriefHTTPMaxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeDocBriefDecodeError(w, err)
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			writeDocBriefDecodeError(w, err)
			return
		}
		writeDocBriefBadRequest(w)
		return
	}
	req, ok := buildDocBriefRequestFromHTTP(in)
	if !ok {
		writeDocBriefBadRequest(w)
		return
	}
	res := c.RunProposalDecisionBrief(r.Context(), req)
	mode := outboundcompose.NormalizeMode(res.Outcome().Mode())
	reason := res.Outcome().FallbackReason().String()
	if mode == outboundcompose.ModeOff {
		reason = "mode_off"
	}
	finalDoc := res.FinalDoc()
	apierr.WriteJSON(w, docBriefHTTPResponse{
		FinalDoc:         finalDoc,
		Applied:          res.Inserted(),
		Mode:             mode.String(),
		RawBodySHA256:    sha256HexString(in.RawBody),
		FinalDocSHA256:   sha256HexString(finalDoc),
		AudienceRegister: req.AudienceRegister().String(),
		Reason:           reason,
		Outcome:          res.Outcome().Kind().String(),
	})
}

func buildDocBriefRequestFromHTTP(in docBriefHTTPRequest) (DocBriefRequest, bool) {
	if !isSafeDocBodyText(in.RawBody) || strings.TrimSpace(in.RawBody) == "" ||
		utf8.RuneCountInString(in.RawBody) > docBriefHTTPMaxBodyRunes ||
		!isSafeDocBodyText(in.Ask) || utf8.RuneCountInString(in.Ask) > docBriefHTTPMaxAskRunes ||
		!isSafeDocRefHeader(in.Title) || utf8.RuneCountInString(in.Title) > docBriefHTTPMaxHeaderRunes ||
		!isSafeDocRefHeader(in.ChatTitle) || utf8.RuneCountInString(in.ChatTitle) > docBriefHTTPMaxHeaderRunes ||
		!isSafeDocRefHeader(in.DocKey) || len(in.DocKey) > docBriefHTTPMaxDocKeyBytes {
		return DocBriefRequest{}, false
	}
	purpose := visiblewrite.PurposeProposalReview
	if raw := strings.TrimSpace(in.Purpose); raw != "" {
		parsed, ok := visiblewrite.ParseIntentPurpose(raw)
		if !ok {
			return DocBriefRequest{}, false
		}
		purpose = parsed
	}
	op := outboundcompose.DocOpNew
	if raw := strings.TrimSpace(in.Operation); raw != "" {
		parsed, ok := outboundcompose.ParseDocOperation(raw)
		if !ok {
			return DocBriefRequest{}, false
		}
		op = parsed
	}
	reg := visiblewrite.RegisterExecutive
	if raw := strings.TrimSpace(in.AudienceRegister); raw != "" {
		parsed, ok := visiblewrite.ParseAudienceRegister(raw)
		if !ok {
			return DocBriefRequest{}, false
		}
		reg = parsed
	}
	opts := []DocBriefRequestOption{
		WithDocBriefAudienceRegister(reg),
		WithDocBriefSkipLedgerRecord(true),
	}
	if in.Title != "" {
		opts = append(opts, WithDocBriefDocTitle(in.Title))
	}
	if in.DocKey != "" {
		opts = append(opts, WithDocBriefDocKey(in.DocKey))
	}
	if in.ChatTitle != "" {
		opts = append(opts, WithDocBriefChatTarget("", "", in.ChatTitle))
	}
	if in.Ask != "" {
		opts = append(opts, WithDocBriefAsk(in.Ask))
	}
	return NewDocBriefRequest("", "", purpose, op, in.RawBody, opts...), true
}

func isSafeDocBodyText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\n' && r != '\r' && r != '\t' && unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func isSafeDocRefHeader(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func writeDocBriefBadRequest(w http.ResponseWriter) {
	apierr.WriteCode(w, http.StatusBadRequest, docBriefHTTPInvalidCode, errors.New(http.StatusText(http.StatusBadRequest)))
}

func writeDocBriefDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		apierr.Write(w, http.StatusRequestEntityTooLarge, errors.New(http.StatusText(http.StatusRequestEntityTooLarge)))
		return
	}
	writeDocBriefBadRequest(w)
}

func sha256HexString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
