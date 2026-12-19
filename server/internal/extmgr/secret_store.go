package extmgr

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// secretStoreError maps an extension error code to a fixed constant SecretError without forwarding raw provider/op
// error text, which could carry a secret value from op's stderr.
func secretStoreError(err error) error {
	var re *rpc.Error
	if errors.As(err, &re) {
		switch re.Code {
		case opAuthorizeStoreCode:
			return &SecretError{
				Code:          re.Code,
				err:           errors.New("1Password CLI (op) needs authorization for this resident process; this store check did not open a desktop prompt. On that computer open Settings › Extensions › 1Password › Connection, click Check again and approve the prompt, then retry"),
				authorization: parseStoreAuthorizationRequired(re.Data),
			}
		case "locked", "not_signed_in":
			return &SecretError{Code: re.Code, err: errors.New("1Password on the resident computer is locked or not authorized; unlock 1Password and re-authorize op before retrying (no desktop prompt was triggered)")}
		case "op_missing":
			return &SecretError{Code: re.Code, err: errors.New("1Password CLI (op) is not installed on the configured resident computer")}
		case "offline":
			return &SecretError{Code: re.Code, err: errors.New("the configured 1Password computer is offline")}
		case "not_found":
			return &SecretError{Code: re.Code, err: errors.New("the target 1Password vault or item was not found")}
		case "rate_limited":
			return &SecretError{Code: re.Code, err: errors.New("1Password rate limit reached; wait before retrying")}
		case "refused":
			return &SecretError{Code: re.Code, err: errors.New("1Password refused this storage target (for example passkeys, attachments, unsupported section, or item changed)")}
		}
	}
	return &SecretError{Code: "failed", err: errors.New("secret storage failed; no secret values are included in this error")}
}

// StoreSecret relays metadata/ciphertext only. In particular a provider's error text is never forwarded:
// it could contain a value from op's stderr. expected pins the provider approved on the card.
func (h *Manager) StoreSecret(ctx context.Context, expected extension.SecretProvider, in wire.SecretStoreParams, approvedBy string) (wire.SecretStoreResult, error) {
	var out wire.SecretStoreResult
	fail := &SecretError{Code: "failed", err: errors.New("secret storage failed; no secret values are included in this error")}
	if !h.startedNow() || h.extensions == nil || in.Target.Validate() != nil || len(in.Sealed) > wire.SecretStoreSealedMost {
		return out, fail
	}
	ps := h.extensions
	prov, hp, err := ps.secretProvider("op://store/target/field")
	if err != nil || prov != expected || !ps.resolves.allow(prov.Extension) {
		return out, fail
	}
	in.Contribution = prov.Contribution
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err = buswire.Call(cctx, hp.proc, extwire.SecretStoreMethod, in)
	if in.Phase == "commit" {
		// An uncertain reply may still follow a successful write. Every kept launcher value of this provider, for
		// every spelling of its references (title-based ones too), is asked for again at its next use, and still
		// answers while the provider cannot be asked (secret_kept.go).
		ps.keptProviderStored(ctx, prov.Extension)
		ps.staleWords(ctx, prov.Extension)
		action := "secret_stored"
		if err != nil {
			action = "secret_store_failed"
		}
		ps.h.audit(ctx, prov.Extension, action, approvedBy, map[string]any{"target": in.Target, "machine": in.Machine, "session": in.Session})
	}
	if err != nil {
		return wire.SecretStoreResult{}, secretStoreError(err)
	}
	return out, nil
}
