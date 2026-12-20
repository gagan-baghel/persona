package localext

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/identity"
)

// SkillImportMaxBytes is the maximum accepted skill import archive/request size.
const SkillImportMaxBytes = 6 << 20

// SkillImportReject is a request validation rejection whose Code is the stable
// node RPC error code the root returns. It carries no exported fields so the
// library package keeps zero app-exported-record counts.
type SkillImportReject struct{ code string }

func (e *SkillImportReject) Error() string { return e.code }

// Code is the stable RPC error code.
func (e *SkillImportReject) Code() string { return e.code }

func skillImportReject(code string) error { return &SkillImportReject{code: code} }

// ParseSkillImport decodes a manager-to-node skill import request and validates
// that its scope and directory agree. The scope is "<assistant id>\x00<machine
// id>"; the directory must be the assistant state directory. It is the pure
// request half of importSkill; the node root owns directory preparation and the
// import service.
func ParseSkillImport(raw json.RawMessage) (req assistantskills.ImportRequest, dir, scope string, err error) {
	var in struct {
		assistantskills.ImportRequest
		Dir   string `json:"dir"`
		Scope string `json:"scope"`
	}
	if len(raw) > SkillImportMaxBytes {
		return req, "", "", skillImportReject("skill_zip_limits")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil || d.Decode(new(any)) != io.EOF {
		return req, "", "", skillImportReject("skill_import_request")
	}
	// This is a manager-to-node RPC, not an assistant-facing tool. Its scope and directory must agree.
	id, machine, ok := strings.Cut(in.Scope, "\x00")
	if !ok || id == "" || machine == "" || strings.ContainsRune(machine, '\x00') || strings.ContainsAny(id, `/\.`) ||
		in.Dir != path.Join(compat.StateDir, identity.AssistantDirName(id)) {
		return req, "", "", skillImportReject("skill_environment_changed")
	}
	return in.ImportRequest, in.Dir, in.Scope, nil
}

// SkillImportErrorCode returns the stable code of a ParseSkillImport rejection,
// or "" for a non-validation error.
func SkillImportErrorCode(err error) string {
	var reject *SkillImportReject
	if errors.As(err, &reject) {
		return reject.Code()
	}
	return ""
}
