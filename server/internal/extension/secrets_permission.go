package extension

import (
	"errors"
	"slices"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type SecretsPermission wire.SecretsPermission

func (grant *SecretsPermission) validate() error {
	if grant == nil {
		return nil
	}
	if len(grant.Keys) == 0 || len(grant.Keys) > 32 {
		return errors.New("permissions.secrets: declare 1 to 32 keys")
	}
	for index, key := range grant.Keys {
		if !ValidStorageKey(key) || slices.Contains(grant.Keys[:index], key) {
			return errors.New("permissions.secrets: keys must be distinct logical names")
		}
	}
	return nil
}

func (grant *SecretsPermission) Allows(key string) bool {
	return grant != nil && ValidStorageKey(key) && slices.Contains(grant.Keys, key)
}

func (grant *SecretsPermission) addedSince(old *SecretsPermission) []string {
	var added []string
	if grant != nil {
		for _, key := range grant.Keys {
			if !old.Allows(key) {
				added = append(added, key)
			}
		}
	}
	return added
}

func managedSecretsLine(lang i18n.Lang, keys []string) PermissionLine {
	return PermissionLine{Key: "managed_secrets", Title: permissionText(lang, "managed_secrets_title"),
		Detail: permissionText(lang, "managed_secrets_detail", i18n.Args{"keys": strings.Join(keys, permissionText(lang, "list_separator"))})}
}
