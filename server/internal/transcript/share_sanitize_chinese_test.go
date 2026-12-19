package transcript

import (
	"strings"
	"testing"
)

// A credential written the way people write it in Chinese is masked; the words around it, and Chinese prose after a
// credential word, are left as written. Every value here is made up.
func TestCredentialsWrittenInChineseAreMasked(t *testing.T) {
	masked := []struct{ in, want string }{
		{"看下 root@host 密码 Zx9-made-up-42 能不能连上", "看下 root@host 密码 [REDACTED] 能不能连上"},
		{"口令是 abc12345", "口令是 [REDACTED]"},
		{"密钥：sk_made_up_1234", "密钥：[REDACTED]"},
		{"密钥: sk_made_up_1234", "密钥: [REDACTED]"},
		{"验证码 482913，五分钟内有效", "验证码 [REDACTED]，五分钟内有效"},
		{"校验码为8819", "校验码为[REDACTED]"},
		{"令牌＝tok-made-up-77", "令牌＝[REDACTED]"},
		{"私钥　Made.Up/Key+9=", "私钥　[REDACTED]"},
		{"新密码就是 Passw0rd-made-up", "新密码就是 [REDACTED]"},
		{"token 是 made-up-token-xyz", "token 是 [REDACTED]"},
		{"API key 为 mk_made_up_123", "API key 为 [REDACTED]"},
	}
	for _, c := range masked {
		if got := MaskSecrets(c.in); got != c.want {
			t.Errorf("MaskSecrets(%q) = %q, want %q", c.in, got, c.want)
		}
		got, err := SanitizeShareText(c.in)
		if err != nil || strings.Contains(got, "made-up") || strings.Contains(got, "made_up") || !strings.Contains(got, "[REDACTED]") {
			t.Errorf("SanitizeShareText(%q) = %q, %v", c.in, got, err)
		}
	}
	kept := []string{
		"验证码发到手机了，等一下",
		"密码 忘了，帮我重置",
		"把密码改一下",
		"token 用完了",
		"密码 is ok",
	}
	for _, in := range kept {
		if got := MaskSecrets(in); got != in {
			t.Errorf("MaskSecrets(%q) = %q, want it unchanged", in, got)
		}
	}
}
