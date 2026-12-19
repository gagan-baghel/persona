package outboundtext_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
)

// These cases moved from the assistant root's message_send tests (outbound_message_send_card_test.go,
// outbound_sender_protocol_test.go): the ones that need no Service.

func TestMentionsDisplayAndProtectAtTags(t *testing.T) {
	t.Run("removing all mentions sends clean text with no at tags", func(t *testing.T) {
		prepared, err := outboundtext.Prepare(`<at user_id="ou_example_alice">Alice</at> Please check.`, nil)
		if err != nil {
			t.Fatal(err)
		}
		wire, changed, err := outboundtext.ApplyEdit(prepared, "No need to check anymore.")
		if err != nil || !changed || wire != "No need to check anymore." {
			t.Fatalf("wire=%q changed=%v err=%v", wire, changed, err)
		}
	})

	t.Run("boundaries, code blocks, links, and emails do not trigger mention replacement", func(t *testing.T) {
		prepared, err := outboundtext.Prepare(`<at user_id="ou_example_alice">Alice</at> hi`, nil)
		if err != nil {
			t.Fatal(err)
		}
		edited := "@AliceSmith `@Alice` [ping @Alice](https://example.com) user@Alice\n```\n@Alice\n```\nPing: @Alice!"
		wire, changed, err := outboundtext.ApplyEdit(prepared, edited)
		if err != nil || !changed {
			t.Fatalf("wire=%q changed=%v err=%v", wire, changed, err)
		}
		want := "@AliceSmith `@Alice` [ping @Alice](https://example.com) user@Alice\n```\n@Alice\n```\nPing: <at user_id=\"ou_example_alice\">Alice</at>!"
		if wire != want {
			t.Fatalf("wire = %q\nwant = %q", wire, want)
		}
	})

	t.Run("XML escaping prevents tag injection in mention names", func(t *testing.T) {
		prepared, err := outboundtext.Prepare(`@R&D <Core> please verify`, []outboundtext.Mention{
			{UserID: "ou_example_alice", Name: `R&D <Core>`},
		})
		if err != nil {
			t.Fatal(err)
		}
		want := `<at user_id="ou_example_alice">R&amp;D &lt;Core&gt;</at> please verify`
		if prepared.WireText != want {
			t.Fatalf("wireText = %q, want %q", prepared.WireText, want)
		}
		wire, changed, err := outboundtext.ApplyEdit(prepared, `@R&D <Core> confirmed`)
		if err != nil || !changed || wire != `<at user_id="ou_example_alice">R&amp;D &lt;Core&gt;</at> confirmed` {
			t.Fatalf("edited XML-escaped wire = %q, changed=%v, err=%v", wire, changed, err)
		}
	})

	t.Run("all mention spoofing is surfaced explicitly", func(t *testing.T) {
		prepared, err := outboundtext.Prepare(`<at user_id="all">Alice</at> Urgent notice`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(prepared.MentionLabels) != 1 || prepared.MentionLabels[0] != "@Alice (all)" {
			t.Fatalf("mentionLabels = %v, want [@Alice (all)]", prepared.MentionLabels)
		}
		if prepared.EditableText != "@Alice (all) Urgent notice" {
			t.Fatalf("editableText = %q", prepared.EditableText)
		}
		wire, changed, err := outboundtext.ApplyEdit(prepared, "@Alice (all) Updated notice")
		if err != nil || !changed || wire != `<at user_id="all">Alice</at> Updated notice` {
			t.Fatalf("wire = %q, changed=%v, err=%v", wire, changed, err)
		}
	})

	t.Run("duplicate names across distinct user_ids are disambiguated", func(t *testing.T) {
		prepared, err := outboundtext.Prepare(`<at user_id="ou_example_1">Alice</at> and <at user_id="ou_example_2">Alice</at> check`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if prepared.EditableText != "@Alice (ou_example_1) and @Alice (ou_example_2) check" {
			t.Fatalf("editableText = %q", prepared.EditableText)
		}
		wire, changed, err := outboundtext.ApplyEdit(prepared, "Only @Alice (ou_example_1) needs to check")
		if err != nil || !changed || wire != `Only <at user_id="ou_example_1">Alice</at> needs to check` {
			t.Fatalf("wire = %q, changed=%v, err=%v", wire, changed, err)
		}
	})

	t.Run("empty-name inline tag displays user_id token and restores cleanly", func(t *testing.T) {
		prepared, err := outboundtext.Prepare(`<at user_id="ou_example_alice"></at> ping`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if prepared.EditableText != "@ou_example_alice ping" {
			t.Fatalf("editableText = %q", prepared.EditableText)
		}
		wire, changed, err := outboundtext.ApplyEdit(prepared, "@ou_example_alice updated ping")
		if err != nil || !changed || wire != `<at user_id="ou_example_alice"></at> updated ping` {
			t.Fatalf("wire = %q, changed=%v, err=%v", wire, changed, err)
		}
	})

	t.Run("malformed or invalid inline at tags remain verbatim and transparent", func(t *testing.T) {
		raw := `<at user_id="usergroup:123">Team</at> <at user_id="bad id">X</at> hello`
		prepared, err := outboundtext.Prepare(raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(prepared.Bindings) != 0 || prepared.EditableText != raw || prepared.WireText != raw {
			t.Fatalf("invalid inline tags were altered: %+v", prepared)
		}
	})

	t.Run("restored mention XML pushing edited text past 16000 bytes fails closed", func(t *testing.T) {
		prepared, err := outboundtext.Prepare(`<at user_id="ou_example_alice">Alice</at> hi`, nil)
		if err != nil {
			t.Fatal(err)
		}
		// Editable text is <= 16000 bytes, but expanding @Alice -> <at user_id="ou_example_alice">Alice</at> exceeds 16000.
		nearLimit := "@Alice " + strings.Repeat("a", outboundtext.MaxMessageBytes-10)
		if len(nearLimit) > outboundtext.MaxMessageBytes {
			t.Fatalf("test setup error: len=%d", len(nearLimit))
		}
		if _, _, err := outboundtext.ApplyEdit(prepared, nearLimit); !errors.Is(err, outboundtext.ErrEditedLimit) {
			t.Fatalf("overflow after tag restoration = %v, want ErrEditedLimit", err)
		}
	})

	t.Run("conflicting duplicate inline at tags fail closed for WYSIWYG parity", func(t *testing.T) {
		for _, bad := range []string{
			`<at user_id="ou_example_1">Alice</at> confirmed <at user_id="ou_example_1">HIDDEN PAYLOAD</at>`,
			`<at user_id="ou_example_1"></at> and <at user_id="ou_example_1">Alice</at>`,
			`<at user_id="ou_example_1">Alice</at> and <at user_id="ou_example_1"></at>`,
		} {
			if _, err := outboundtext.Prepare(bad, nil); !errors.Is(err, outboundtext.ErrMentionBad) {
				t.Fatalf("conflicting inline %q: err = %v, want ErrMentionBad", bad, err)
			}
		}
		if _, err := outboundtext.Prepare(`<at user_id="ou_example_1"></at> hi`, []outboundtext.Mention{
			{UserID: "ou_example_1", Name: "Alice"},
		}); !errors.Is(err, outboundtext.ErrMentionBad) {
			t.Fatalf("empty inline + named structured: err = %v, want ErrMentionBad", err)
		}
		// Identical duplicate inline tags remain valid and emit matching wire text.
		okMsg, err := outboundtext.Prepare(`<at user_id="ou_example_1">Alice</at> and <at user_id="ou_example_1">Alice</at>`, nil)
		if err != nil {
			t.Fatalf("identical duplicate inline tags failed: %v", err)
		}
		if okMsg.EditableText != "@Alice and @Alice" || okMsg.WireText != `<at user_id="ou_example_1">Alice</at> and <at user_id="ou_example_1">Alice</at>` {
			t.Fatalf("identical duplicate inline = %+v", okMsg)
		}
	})

	t.Run("fixpoint disambiguation prevents @all and cross-user token collision hijack", func(t *testing.T) {
		// Adversarial @all collision: "all" collides with "all (all)" after one pass.
		rawAll := `<at user_id="all">all</at> <at user_id="ou_example_1">all (all)</at> <at user_id="ou_example_2">all</at> notice`
		preparedAll, err := outboundtext.Prepare(rawAll, nil)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, b := range preparedAll.Bindings {
			if seen[b.Token] {
				t.Fatalf("duplicate disambiguated token %q in %+v", b.Token, preparedAll.Bindings)
			}
			seen[b.Token] = true
		}
		// Owner deletes @all's token and edits the notice: ou_example_1 must NEVER hijack to user_id="all".
		allTok := "@" + preparedAll.Bindings[0].Token
		edited := strings.Replace(preparedAll.EditableText, allTok+" ", "", 1) + "!"
		wire, changed, err := outboundtext.ApplyEdit(preparedAll, edited)
		if err != nil || !changed {
			t.Fatalf("wire=%q changed=%v err=%v", wire, changed, err)
		}
		if strings.Contains(wire, `user_id="all"`) {
			t.Fatalf("@all hijack occurred after deletion: %q", wire)
		}
		wantAll := `<at user_id="ou_example_1">all (all)</at> <at user_id="ou_example_2">all</at> notice!`
		if wire != wantAll {
			t.Fatalf("wire = %q, want %q", wire, wantAll)
		}

		// Adversarial cross-user collision: ou_example_1 collides with ou_example_2's literal "Bob (ou_example_1)".
		rawCross := `<at user_id="ou_example_1">Bob</at> <at user_id="ou_example_2">Bob (ou_example_1)</at> <at user_id="ou_example_3">Bob</at> check`
		preparedCross, err := outboundtext.Prepare(rawCross, nil)
		if err != nil {
			t.Fatal(err)
		}
		seenCross := map[string]bool{}
		for _, b := range preparedCross.Bindings {
			if seenCross[b.Token] {
				t.Fatalf("duplicate cross-user token %q in %+v", b.Token, preparedCross.Bindings)
			}
			seenCross[b.Token] = true
		}
		u1Tok := "@" + preparedCross.Bindings[0].Token
		editedCross := strings.Replace(preparedCross.EditableText, u1Tok+" ", "", 1) + " now"
		wireCross, changedCross, err := outboundtext.ApplyEdit(preparedCross, editedCross)
		if err != nil || !changedCross {
			t.Fatalf("cross wire=%q changed=%v err=%v", wireCross, changedCross, err)
		}
		if strings.Contains(wireCross, `user_id="ou_example_1"`) {
			t.Fatalf("cross-user hijack occurred: %q", wireCross)
		}
		wantCross := `<at user_id="ou_example_2">Bob (ou_example_1)</at> <at user_id="ou_example_3">Bob</at> check now`
		if wireCross != wantCross {
			t.Fatalf("cross wire = %q, want %q", wireCross, wantCross)
		}
	})

	t.Run("single-pass structured mentions prevent prefix escalation, silent drops, and nested XML", func(t *testing.T) {
		// 1. Inline "Alice Smith" + structured @all "Alice" must not match inside Alice Smith or escalate on edit.
		p1, err := outboundtext.Prepare(`<at user_id="ou_example_1">Alice Smith</at> hello`, []outboundtext.Mention{
			{UserID: "all", Name: "Alice"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if p1.EditableText != "@Alice (all) @Alice Smith hello" {
			t.Fatalf("p1.editableText = %q", p1.EditableText)
		}
		if p1.WireText != `<at user_id="all">Alice</at> <at user_id="ou_example_1">Alice Smith</at> hello` {
			t.Fatalf("p1.wireText = %q", p1.WireText)
		}
		w1, changed1, err := outboundtext.ApplyEdit(p1, "@Alice Smith updated")
		if err != nil || !changed1 || w1 != `<at user_id="ou_example_1">Alice Smith</at> updated` {
			t.Fatalf("edit after dropping @all escalated: wire=%q changed=%v err=%v", w1, changed1, err)
		}

		// 2. Overlapping structured names ("Alice Smith" + "Alice") on "@Alice Smith" must not silently drop "Alice".
		p2, err := outboundtext.Prepare("@Alice Smith hello", []outboundtext.Mention{
			{UserID: "ou_example_1", Name: "Alice Smith"},
			{UserID: "ou_example_2", Name: "Alice"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if p2.EditableText != "@Alice @Alice Smith hello" {
			t.Fatalf("p2.editableText = %q", p2.EditableText)
		}
		if p2.WireText != `<at user_id="ou_example_2">Alice</at> <at user_id="ou_example_1">Alice Smith</at> hello` {
			t.Fatalf("p2.wireText = %q", p2.WireText)
		}

		// 3. Invalid inline <at> (single-line and multi-line) must never receive nested <at> tags.
		for _, rawInvalid := range []string{
			`<at user_id="bad id">@Alice</at> hi`,
			"<at user_id=\"bad id\">\n@Alice\n</at> hi",
		} {
			p3, err := outboundtext.Prepare(rawInvalid, []outboundtext.Mention{
				{UserID: "ou_example_1", Name: "Alice"},
			})
			if err != nil {
				t.Fatal(err)
			}
			wantWire := `<at user_id="ou_example_1">Alice</at> ` + rawInvalid
			if p3.WireText != wantWire {
				t.Fatalf("invalid at nested XML: got %q, want %q", p3.WireText, wantWire)
			}
			edited3, changed3, err := outboundtext.ApplyEdit(p3, p3.EditableText+"!")
			if err != nil || !changed3 || edited3 != wantWire+"!" {
				t.Fatalf("edited invalid at nested XML: got %q (changed=%v err=%v), want %q", edited3, changed3, err, wantWire+"!")
			}
		}
	})

	t.Run("bare HTTP(S) URLs, leading email-local chars, adjacent tags, and bare CR fences are preserved", func(t *testing.T) {
		// Bare HTTP(S) URL with /@Name must never be corrupted during prepare or edit.
		pURL, err := outboundtext.Prepare("Check https://medium.com/@Alice/post and @Alice", []outboundtext.Mention{
			{UserID: "ou_example_alice", Name: "Alice"},
		})
		if err != nil {
			t.Fatal(err)
		}
		wantURL := `Check https://medium.com/@Alice/post and <at user_id="ou_example_alice">Alice</at>`
		if pURL.WireText != wantURL {
			t.Fatalf("bare URL wire = %q, want %q", pURL.WireText, wantURL)
		}
		editedURL, changedURL, err := outboundtext.ApplyEdit(pURL, "Read https://medium.com/@Alice/post and @Alicehttps://example.com then @Alice!")
		if err != nil || !changedURL {
			t.Fatalf("edited bare URL = %q changed=%v err=%v", editedURL, changedURL, err)
		}
		wantEditedURL := `Read https://medium.com/@Alice/post and @Alicehttps://example.com then <at user_id="ou_example_alice">Alice</at>!`
		if editedURL != wantEditedURL {
			t.Fatalf("edited bare URL = %q\nwant = %q", editedURL, wantEditedURL)
		}

		// Leading email-local char (e.g. "1.") and adjacent inline tags keep valid EditableText boundaries.
		pLead, err := outboundtext.Prepare(`1.<at user_id="ou_example_alice">Alice</at><at user_id="ou_example_bob">Bob</at> check`, nil)
		if err != nil {
			t.Fatal(err)
		}
		if pLead.EditableText != "1. @Alice @Bob check" {
			t.Fatalf("leading/adjacent editableText = %q, want %q", pLead.EditableText, "1. @Alice @Bob check")
		}
		wLead, changedLead, err := outboundtext.ApplyEdit(pLead, "1. @Alice @Bob confirmed")
		if err != nil || !changedLead || wLead != `1. <at user_id="ou_example_alice">Alice</at> <at user_id="ou_example_bob">Bob</at> confirmed` {
			t.Fatalf("leading/adjacent edited wire = %q (changed=%v err=%v)", wLead, changedLead, err)
		}

		// Bare \r and \r\n fenced code blocks skip mentions consistently while preserving original line endings.
		pCR, err := outboundtext.Prepare("```\r@Alice\r```\rPing @Alice\r\n```\r\n@Alice\r\n```\r\nDone @Alice", []outboundtext.Mention{
			{UserID: "ou_example_alice", Name: "Alice"},
		})
		if err != nil {
			t.Fatal(err)
		}
		wantCR := "```\r@Alice\r```\rPing <at user_id=\"ou_example_alice\">Alice</at>\r\n```\r\n@Alice\r\n```\r\nDone <at user_id=\"ou_example_alice\">Alice</at>"
		if pCR.WireText != wantCR {
			t.Fatalf("bare CR fence wire = %q\nwant = %q", pCR.WireText, wantCR)
		}
	})
}

func TestNumericUserIDAndBoundaryParity(t *testing.T) {
	t.Run("numeric user_id validation bounds", func(t *testing.T) {
		for _, valid := range []string{
			"1",
			"7000000000000000001",
			"12345678901234567890123456789012", // 32 digits (max)
			"ou_synthetic_1",
			"all",
			"ALL",
		} {
			if _, _, ok := outboundtext.NormalizeMentionUserID(valid); !ok {
				t.Fatalf("NormalizeMentionUserID(%q) = false, want true", valid)
			}
		}
		for _, invalid := range []string{
			"",
			"   ",
			"0",
			"0000",
			" 7000000000000000001 ",
			" ou_synthetic_1 ",
			" all ",
			"123456789012345678901234567890123", // 33 digits
			"+7000000000000000001",
			"-1",
			"700000000000000000a",
			"ou_",
			"on_synthetic_1",
		} {
			if _, _, ok := outboundtext.NormalizeMentionUserID(invalid); ok {
				t.Fatalf("NormalizeMentionUserID(%q) = true, want false", invalid)
			}
		}
		// lark-cli strict XML check rejects numeric user_id.
		if _, _, ok := outboundtext.NormalizeLarkCLIAtUserID("7000000000000000001"); ok {
			t.Fatal("NormalizeLarkCLIAtUserID must reject numeric user_id")
		}
		if _, err := outboundtext.FormatAtTag("7000000000000000001", "Alice Chen"); err == nil {
			t.Fatal("FormatAtTag must refuse numeric user_id")
		}
	})

	t.Run("unified leading boundary rejects cc@Name, emails, URLs, non-CJK prefixes and accepts CJK punctuation", func(t *testing.T) {
		for _, badText := range []string{
			"cc@Alice please check",
			"user@Alice.example.com",
			"1.@Alice check",
			"café@Alice check",
			"cafe\u0301@Alice check",
			"https://u@Alice/path",
			"https://example.com/@Alice",
			"See `@Alice` in code",
			"```@Alice```",
			"```\n@Alice\n```",
			"~~~\n@Alice\n~~~",
			"[ping @Alice](https://example.com/a)",
			"[见 [1] @Alice](https://example.com)",
			"[ping @Alice](https://en.wikipedia.org/wiki/Foo_(bar))",
		} {
			prep, err := outboundtext.Prepare(badText, []outboundtext.Mention{{UserID: "ou_synthetic_1", Name: "Alice"}})
			if err != nil {
				t.Fatalf("Prepare(%q) err = %v", badText, err)
			}
			// Must NEVER rewrite the invalid token in place: badText stays verbatim after the clean prepend.
			if prep.EditableText != "@Alice "+badText {
				t.Fatalf("Prepare(%q) editableText = %q, want clean prepend without rewriting invalid token", badText, prep.EditableText)
			}
			if prep.WireText != `<at user_id="ou_synthetic_1">Alice</at> `+badText {
				t.Fatalf("Prepare(%q) wireText = %q, want clean prepend without rewriting invalid token", badText, prep.WireText)
			}
			if got := outboundtext.SurvivingMentions(badText, prep.Bindings); len(got) != 0 {
				t.Fatalf("SurvivingMentions(%q) = %+v, want 0", badText, got)
			}
			if wire, _, err := outboundtext.ApplyEdit(prep, badText); err != nil || wire != badText {
				t.Fatalf("ApplyEdit(%q) = (%q, %v), want verbatim %q", badText, wire, err, badText)
			}
		}

		prepared, err := outboundtext.Prepare("请@Alice今天看下", []outboundtext.Mention{
			{UserID: "ou_synthetic_1", Name: "Alice"},
		})
		if err != nil {
			t.Fatalf("CJK prose prepare failed: %v", err)
		}
		if prepared.WireText != `请<at user_id="ou_synthetic_1">Alice</at>今天看下` {
			t.Fatalf("CJK prose wire = %q", prepared.WireText)
		}

		edited := "cc@Alice café@Alice cafe\u0301@Alice user@Alice.example.com https://u@Alice/x [见 [1] @Alice](https://example.com) [ping @Alice](https://en.wikipedia.org/wiki/Foo_(bar)) （@Alice） ：@Alice 、@Alice ①@Alice 文档看 https://example.com/doc，@Alice看下 https://example.com/doc,@Alice <at-foo> @Alice </at-foo>\n```@Alice```\n@Alice"
		wire, changed, err := outboundtext.ApplyEdit(prepared, edited)
		if err != nil || !changed {
			t.Fatalf("ApplyEdit = (%q, %v, %v)", wire, changed, err)
		}
		want := "cc@Alice café@Alice cafe\u0301@Alice user@Alice.example.com https://u@Alice/x [见 [1] @Alice](https://example.com) [ping @Alice](https://en.wikipedia.org/wiki/Foo_(bar)) （<at user_id=\"ou_synthetic_1\">Alice</at>） ：<at user_id=\"ou_synthetic_1\">Alice</at> 、<at user_id=\"ou_synthetic_1\">Alice</at> ①<at user_id=\"ou_synthetic_1\">Alice</at> 文档看 https://example.com/doc，<at user_id=\"ou_synthetic_1\">Alice</at>看下 https://example.com/doc,<at user_id=\"ou_synthetic_1\">Alice</at> <at-foo> <at user_id=\"ou_synthetic_1\">Alice</at> </at-foo>\n```@Alice```\n<at user_id=\"ou_synthetic_1\">Alice</at>"
		if wire != want {
			t.Fatalf("edited boundary wire = %q\nwant = %q", wire, want)
		}
	})
}

func TestSurvivingMentionsRespectsProtectedSpans(t *testing.T) {
	prepared, err := outboundtext.Prepare(
		`<at user_id="ou_example_alice">Alice</at> and <at user_id="ou_example_bob">Bob</at> and <at user_id="all">all</at>`,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	// @Alice remains in prose; @Bob is moved inside inline code; @all is removed.
	got := outboundtext.SurvivingMentions("Hi @Alice check `@Bob` and user@Alice.example.com", prepared.Bindings)
	if len(got) != 1 || got[0].Ref != "ou_example_alice" || got[0].Name != "Alice" {
		t.Fatalf("SurvivingMentions = %+v, want only Alice", got)
	}
	// None survive if all moved into fenced code block.
	none := outboundtext.SurvivingMentions("```\n@Alice @Bob @all\n```", prepared.Bindings)
	if len(none) != 0 {
		t.Fatalf("expected 0 surviving mentions inside code fence, got %+v", none)
	}
}
