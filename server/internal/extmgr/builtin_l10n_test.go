package extmgr

import (
	"testing"
	"unicode"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
)

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func checkFieldsNoHan(t *testing.T, extID string, fields []extension.Field) {
	t.Helper()
	for _, f := range fields {
		for label, val := range map[string]string{
			"title":       f.Title,
			"description": f.Description,
			"confirm":     f.Confirm,
		} {
			if containsHan(val) {
				t.Errorf("%s field %s %s contains Han characters in en: %q", extID, f.Name, label, val)
			}
		}
		for _, ch := range f.Enum {
			if containsHan(ch.Title) {
				t.Errorf("%s field %s choice %s title contains Han characters in en: %q", extID, f.Name, string(ch.Value), ch.Title)
			}
		}
		if f.Secret != nil {
			if containsHan(f.Secret.Title) {
				t.Errorf("%s field %s secret title contains Han characters in en: %q", extID, f.Name, f.Secret.Title)
			}
			if containsHan(f.Secret.Description) {
				t.Errorf("%s field %s secret description contains Han characters in en: %q", extID, f.Name, f.Secret.Description)
			}
		}
		if f.Items != nil {
			for _, ch := range f.Items.Enum {
				if containsHan(ch.Title) {
					t.Errorf("%s field %s item choice title contains Han characters in en: %q", extID, f.Name, ch.Title)
				}
			}
			checkFieldsNoHan(t, extID, f.Items.Fields)
		}
		checkFieldsNoHan(t, extID, f.Fields)
	}
}

func checkBuiltinEnglishLocalization(t *testing.T, h *Manager, id string) {
	t.Helper()
	p := h.extensions.reg.Get(id)
	if p == nil {
		t.Fatalf("builtin extension %q not registered", id)
	}
	enName := p.L10n.Name(i18n.En, p.Manifest.Name)
	enDesc := p.L10n.Description(i18n.En, p.Manifest.Description)
	if enName == "" || containsHan(enName) {
		t.Errorf("%s en name invalid: %q", id, enName)
	}
	if enDesc == "" || containsHan(enDesc) {
		t.Errorf("%s en description invalid: %q", id, enDesc)
	}
	if p.Schema != nil {
		enSchema := p.L10n.Schema(i18n.En, p.Schema)
		checkFieldsNoHan(t, id, enSchema.Fields)
	}
	for _, sec := range p.Manifest.Secrets {
		enSec := p.L10n.Secret(i18n.En, sec)
		if containsHan(enSec.Title) || containsHan(enSec.Description) {
			t.Errorf("%s secret %s contains Han characters in en: title=%q desc=%q", id, sec.Name, enSec.Title, enSec.Description)
		}
	}
	zhName := p.L10n.Name(i18n.ZhHans, p.Manifest.Name)
	if zhName == "" || !containsHan(zhName) {
		t.Errorf("%s zh-Hans name expected localized Chinese, got %q", id, zhName)
	}
	jaName := p.L10n.Name(i18n.Ja, p.Manifest.Name)
	if jaName == "" || jaName == enName {
		t.Errorf("%s ja name expected localized Japanese, got %q", id, jaName)
	}
}

func TestBuiltinExtensionsEnglishLocalization(t *testing.T) {
	h, _ := extensionTestHub(t)
	for _, id := range []string{cuaExtensionID, egoExtensionID} {
		t.Run(id, func(t *testing.T) {
			checkBuiltinEnglishLocalization(t, h, id)
		})
	}
	t.Run(imessageExtensionID, func(t *testing.T) {
		needsIMessageModule(t)
		checkBuiltinEnglishLocalization(t, h, imessageExtensionID)
	})
	t.Run(voiceExtensionID, func(t *testing.T) {
		needsVoiceModule(t)
		checkBuiltinEnglishLocalization(t, h, voiceExtensionID)
	})
}
