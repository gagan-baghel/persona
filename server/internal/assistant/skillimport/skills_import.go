package skillimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

type skillImportInput struct {
	assistantskills.ImportRequest
	Environment string `json:"environment,omitempty"`
}

type skillImportOutput struct {
	assistantskills.ImportResult
	Environment string `json:"environment"`
	Machine     string `json:"machine"`
}

type skillImportTarget struct {
	machine, name, dir, scope, environment string
}

func (c *Component) skillImportTarget(ctx context.Context) (skillImportTarget, error) {
	machine := c.host.AssistantMachine(ctx)
	d, ok := c.host.Device(ctx, machine)
	if !ok || machine == "" || d.Home == "" {
		return skillImportTarget{}, c.host.MissingAssistantMachine(ctx)
	}
	id := c.host.AssistantID()
	if id == "" {
		id = assistantwire.AssistantID
	}
	scope := id + "\x00" + machine
	sum := sha256.Sum256([]byte(scope + "\x00" + c.host.AssistantCwd(d)))
	return skillImportTarget{machine, d.Name, c.host.AssistantRel(), scope, hex.EncodeToString(sum[:])}, nil
}

// ImportSkill answers POST /api/v1/skills/import, which the root registers: a full-access caller's preview, install,
// cancel, undo or status of a skill ZIP on the assistant's computer, in the assistant's directory there.
func (c *Component) ImportSkill(w http.ResponseWriter, r *http.Request) {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, errors.New(http.StatusText(http.StatusForbidden)))
		return
	}
	before, err := c.skillImportTarget(r.Context())
	if err != nil {
		apierr.Call(w, err)
		return
	}
	var in skillImportInput
	// Base64 plus JSON framing fits below 6 MiB. Unknown fields reject browser-selected machines or paths.
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		status := http.StatusBadRequest
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			status = http.StatusRequestEntityTooLarge
		}
		apierr.WriteCode(w, status, "skill_import_request", errors.New("skill_import_request"))
		return
	}
	if decoder.Decode(new(any)) != io.EOF || len(in.Archive) > assistantskills.MaxImportZIP ||
		!validSkillImport(in) {
		apierr.WriteCode(w, http.StatusBadRequest, "skill_import_request", errors.New("skill_import_request"))
		return
	}
	out, err := c.runSkillImport(r.Context(), before, in)
	if err != nil {
		writeSkillImportError(w, err)
		return
	}
	apierr.WriteJSON(w, out)
}

func validSkillImport(in skillImportInput) bool {
	switch in.Op {
	case "preview", "install", "cancel", "undo", "status":
		return true
	}
	return false
}

// The HTTP and MCP entry points share target locking, node calls and error handling.
// The lock is never held while waiting for a person's confirmation.
func (c *Component) runSkillImport(ctx context.Context, before skillImportTarget, in skillImportInput) (skillImportOutput, error) {
	var empty skillImportOutput
	change := c.host.SettingsChange()
	change.Lock()
	defer change.Unlock()
	target, err := c.skillImportTarget(ctx)
	if err != nil {
		return empty, err
	}
	if target != before || (in.Op != "preview" && in.Environment != target.environment) {
		return empty, &rpc.Error{Code: "skill_environment_changed", Message: "skill_environment_changed"}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out assistantskills.ImportResult
	params := map[string]any{"dir": target.dir, "scope": target.scope, "op": in.Op, "archive": in.Archive, "reference": in.Reference}
	if err := c.host.Call(ctx, target.machine, "skills.import", params, &out); err != nil {
		return empty, cleanSkillImportError(err)
	}
	return skillImportOutput{out, target.environment, target.name}, nil
}

func cleanSkillImportError(err error) error {
	var coded *rpc.Error
	isRPC := errors.As(err, &coded)
	if err.Error() == "unknown method skills.import" || (isRPC && (coded.Code == "unknown_method" || coded.Message == "unknown method skills.import")) {
		return &rpc.Error{Code: "node_outdated", Message: "node_outdated"}
	}
	if isRPC && strings.HasPrefix(coded.Code, "skill_") {
		return &rpc.Error{Code: coded.Code, Message: coded.Code}
	}
	if errors.Is(err, apierr.ErrOffline) || isRPC && coded.Code != "" {
		return err
	}
	return &rpc.Error{Code: apierr.NodeCode(err), Message: apierr.NodeCode(err)}
}

func writeSkillImportError(w http.ResponseWriter, err error) {
	var coded *rpc.Error
	if errors.As(err, &coded) && coded.Code == "node_outdated" {
		apierr.WriteCode(w, http.StatusConflict, coded.Code, errors.New(coded.Code))
	} else if errors.As(err, &coded) && strings.HasPrefix(coded.Code, "skill_") {
		status := http.StatusUnprocessableEntity
		switch coded.Code {
		case "skill_conflict", "skill_import_expired", "skill_import_changed", "skill_environment_changed", "skill_undo_changed":
			status = http.StatusConflict
		case "skill_import_busy":
			status = http.StatusTooManyRequests
		case "skill_import_io":
			status = http.StatusInternalServerError
		case "skill_import_request":
			status = http.StatusBadRequest
		}
		apierr.WriteCode(w, status, coded.Code, errors.New(coded.Code))
	} else {
		apierr.Call(w, err)
	}
}
