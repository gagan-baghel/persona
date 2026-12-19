package outboundscan

import "testing"

func TestOutboundPrivacyNumericPIIRefinement(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		// Plain engineering/platform/Snowflake/task/chat IDs must NOT trigger false positives.
		{name: "19-digit snowflake chat ID", text: "Please review MR !42 in group thread 7001234567890123456.", want: false},
		{name: "17-digit task ID", text: "Pipeline run 19000012345678901 finished green.", want: false},
		{name: "16-digit non-card platform ID", text: "Cluster job 8800123456789012 is healthy.", want: false},
		{name: "14-digit timestamp", text: "Snapshot 20261201143000 uploaded.", want: false},
		{name: "approval card wording with snowflake ID", text: "Approval card ix_123 for thread 7001234567890123456 and token usage 19000012345678901.", want: false},
		{name: "18-digit invalid province ID", text: "Record 779999999999999999 synced.", want: false},
		{name: "18-digit invalid Resident ID checksum", text: "Build ID 110101199001010016 succeeded.", want: false},
		{name: "18-digit invalid calendar date", text: "Build ID 11010119900230001X succeeded.", want: false},
		{name: "16-digit non-Luhn Visa prefix without context", text: "Trace 4111111111111112 completed.", want: false},
		{name: "engineering ID after blank line does not inherit prior paragraph context", text: "Bank account summary complete.\n\nCluster job 8800123456789012 is healthy.", want: false},
		{name: "engineering service account ID stays clear", text: "Service account 8800123456789012 synced cleanly.", want: false},

		// Genuine Luhn-valid payment cards MUST trigger even without keywords.
		{name: "Visa 16-digit Luhn valid", text: "Card 4111111111111111", want: true},
		{name: "Visa hyphenated Luhn valid", text: "4111-1111-1111-1111", want: true},
		{name: "Mastercard 51-55 Luhn valid", text: "5500 0000 0000 0004", want: true},
		{name: "Mastercard 2221-2720 Luhn valid", text: "2221000000000009", want: true},
		{name: "UnionPay 16-digit Luhn valid", text: "6200000000000005", want: true},
		{name: "UnionPay 19-digit Luhn valid", text: "6222020000000000000", want: true},
		{name: "UnionPay 19-digit hyphenated Luhn valid", text: "622202-020000123456-2", want: true},
		{name: "UnionPay 19-digit space-grouped Luhn valid", text: "6222 0202 0000 1234 56 2", want: true},
		{name: "Amex 15-digit Luhn valid", text: "378282246310005", want: true},
		{name: "Discover 16-digit Luhn valid", text: "6011000990139424", want: true},
		{name: "JCB 16-digit Luhn valid", text: "3528000000000007", want: true},

		// Genuine 18-digit Resident IDs MUST trigger even without keywords.
		{name: "Resident ID valid numeric check digit", text: "110101199001010015", want: true},
		{name: "Resident ID valid uppercase X", text: "11010519491231002X", want: true},
		{name: "Resident ID valid lowercase x", text: "11010519491231002x", want: true},
		{name: "Resident ID grouped with spaces", text: "110105 19491231 002X", want: true},

		// Contextual financial/identity/credential signals MUST still trigger even for non-Luhn numbers or across single newlines.
		{name: "non-Luhn with credit card context", text: "My credit card is 4111111111111112.", want: true},
		{name: "non-Luhn with bank account context", text: "Bank account number 8800123456789012.", want: true},
		{name: "non-Luhn with Chinese bank context", text: "请转到银行卡 6200000000000001", want: true},    // i18n-ignore: test fixture
		{name: "multiline Chinese savings card context", text: "储蓄卡：\n6200000000000001", want: true}, // i18n-ignore: test fixture
		{name: "multiline English bank account context", text: "Bank account:\n8800123456789012", want: true},
		{name: "corporate account variant character", text: "对公帐号 8800123456789012", want: true}, // i18n-ignore: test fixture
		{name: "Account # label", text: "Account # 8800123456789012", want: true},
		{name: "Acct. label", text: "Acct. 8800123456789012", want: true},
		{name: "compact labeled IBAN", text: "IBAN: DE89370400440532013000", want: true},
		{name: "standalone canonical IBAN", text: "DE89370400440532013000", want: true},
		{name: "grouped canonical IBAN", text: "DE89 3704 0044 0532 0130 00", want: true},
		{name: "high-confidence API secret token", text: "Token sk-proj-synthetic0123456789abcdef leaked", want: true},
		{name: "PEM private key header", text: "-----BEGIN OPENSSH PRIVATE KEY-----", want: true},
		{name: "explicit api_key assignment", text: "api_key=synthetic_secret_987654", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasSignal(tc.text); got != tc.want {
				t.Fatalf("HasSignal(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}
