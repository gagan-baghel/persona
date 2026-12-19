package node

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/compat"
)

func TestGuestTranscriptPathParity(t *testing.T) {
	n, home := testNode(t)
	dataDirs := []string{
		filepath.Join(strings.ToLower(home), "lower"),
		filepath.Join(home, "MixedDisk"),
		filepath.Join(home, "with space.and.dot"),
		filepath.Join(home, "café-İſK"),
		filepath.Join(home, ".persona", "guest", "custom"),
	}
	const uuid = "abcdef01-2345-6789-abcd-ef0123456789"

	for _, fold := range []bool{false, true} {
		t.Run(fmt.Sprintf("fold=%t", fold), func(t *testing.T) {
			pass := newCodexListPass()
			persona := ownPersonaWithHome(home, "", pass, fold, dataDirs...)
			pass.persona = &persona
			check := func(t *testing.T, name, src string) {
				t.Run(name, func(t *testing.T) {
					wantGuest := legacyIsGuestTranscriptPathIn(n, src, pass, fold)
					wantMeeting := legacyIsMeetingRoomTranscriptPathIn(n, src, pass, fold)
					lookups := 0
					guest, meeting := guestTranscriptPath(src, fold, func() ownPersona {
						lookups++
						return pass.ownPersona(n)
					})
					if guest != wantGuest || meeting != wantMeeting {
						t.Errorf("path %q: got (guest=%t, meeting=%t), want (guest=%t, meeting=%t)",
							src, guest, meeting, wantGuest, wantMeeting)
					}
					base := filepath.Base(filepath.Dir(src))
					wantLookups := 1
					if src == "" || legacyIsMeetingRoomProject(base) || (fold && legacyIsMeetingRoomProject(strings.ToLower(base))) {
						wantLookups = 0
					}
					if lookups != wantLookups {
						t.Errorf("path %q: got %d ownPersona lookups, want %d", src, lookups, wantLookups)
					}
					if fold == guestPathCaseFold() {
						if got := n.isGuestTranscriptPathIn(src, pass); got != wantGuest {
							t.Errorf("isGuestTranscriptPathIn(%q) = %t, want %t", src, got, wantGuest)
						}
						if got := n.isMeetingRoomTranscriptPathIn(src, pass); got != wantMeeting {
							t.Errorf("isMeetingRoomTranscriptPathIn(%q) = %t, want %t", src, got, wantMeeting)
						}
					}
				})
			}
			checkBase := func(t *testing.T, name, base string) {
				check(t, name, filepath.Join("projects", base, "session.jsonl"))
			}
			for _, dir := range dataDirs {
				t.Run(filepath.Base(dir), func(t *testing.T) {
					guest := projectName(filepath.Join(dir, "guest"))
					meeting := projectName(filepath.Join(dir, "guest-meeting")) + "-"
					checkBase(t, "guest", guest)
					checkBase(t, "guest_nested", guest+"-sub")
					checkBase(t, "guest_one_char_off", guest[:len(guest)-1]+"x")
					checkBase(t, "guest_without_delimiter", guest+"x")
					checkBase(t, "guest_lowercase", strings.ToLower(guest))
					checkBase(t, "meeting", meeting+uuid)
					checkBase(t, "meeting_uppercase_uuid", meeting+strings.ToUpper(uuid))
					checkBase(t, "meeting_truncated_uuid", meeting+uuid[:35])
					checkBase(t, "meeting_nested", meeting+uuid+"-nested")
					checkBase(t, "meeting_without_delimiter", meeting+uuid+"nested")
					checkBase(t, "meeting_uppercase_nested", strings.ToUpper(meeting+uuid)+"-nested")
				})
			}
			for _, state := range []string{".persona", compat.StateDir} {
				t.Run(state, func(t *testing.T) {
					guest := projectName(filepath.Join("foreign", state, "guest"))
					meeting := guest + "-meeting-"
					checkBase(t, "guest_suffix", guest)
					checkBase(t, "guest_in_middle", guest+"-sub")
					checkBase(t, "guest_suffix_uppercase", strings.ToUpper(guest))
					checkBase(t, "guest_in_middle_uppercase", strings.ToUpper(guest)+"-sub")
					checkBase(t, "guest_without_delimiter", guest+"x")
					checkBase(t, "meeting_raw", meeting+uuid)
					checkBase(t, "meeting_folded", strings.ToUpper(meeting+uuid))
					checkBase(t, "meeting_nested_outside_own_roots", meeting+uuid+"-nested")
				})
			}
			for _, name := range []string{"MixedDİsk", "MixedDiſk", "MixedDisK"} {
				base := projectName(home) + "-" + name
				checkBase(t, name+"_guest", base+"-guest")
				checkBase(t, name+"_meeting_nested", base+"-guest-meeting-"+uuid+"-nested")
			}
			check(t, "empty_path", "")
			checkBase(t, "missing_project_component", "")
			check(t, "bare_filename", "session.jsonl")
			checkBase(t, "unrelated", "Ordinary-MixedCase-Project")
		})
	}
}

func TestGuestTranscriptPathAllocations(t *testing.T) {
	n, home := testNode(t)
	pass := newCodexListPass()
	persona := ownPersonaWithHome(home, "", pass, true)
	pass.persona = &persona
	// Exercise the case-folding path on every platform with an already populated pass.
	src := filepath.Join("projects", "Ordinary-MixedCase-Project", "session.jsonl")
	allocs := testing.AllocsPerRun(100, func() {
		guest, meeting := guestTranscriptPath(src, true, func() ownPersona { return pass.ownPersona(n) })
		if guest || meeting {
			t.Fatalf("ordinary path classified as guest=%t, meeting=%t", guest, meeting)
		}
	})
	if allocs > 1 {
		t.Errorf("guest transcript classification allocates %.1f times per call, want at most 1", allocs)
	}
}

// These classifiers preserve the pre-optimization bodies. Only the fold mode and calls to the reference copies
// are wired explicitly so the same logic can run on Linux and stay independent of the cached markers.
func legacyIsMeetingRoomTranscriptPathIn(n *Node, src string, pass *codexListPass, fold bool) bool {
	if src == "" {
		return false
	}
	base := filepath.Base(filepath.Dir(src))
	matchBase := base
	if fold {
		matchBase = strings.ToLower(base)
	}
	if legacyIsMeetingRoomProject(base) || (fold && legacyIsMeetingRoomProject(matchBase)) {
		return true
	}
	matchMeetingRest := func(rest string) bool {
		if fold {
			rest = strings.ToLower(rest)
		}
		if uuidRe.MatchString(rest) {
			return true
		}
		// Nested subdirectories inside guest-meeting/<uuid>/<sub> encode as `<prefix><uuid>-<sub>`.
		return len(rest) > 36 && rest[36] == '-' && uuidRe.MatchString(rest[:36])
	}
	for _, prefix := range pass.ownPersona(n).meetings {
		cmpPrefix := prefix
		if fold {
			cmpPrefix = strings.ToLower(prefix)
		}
		if rest, ok := strings.CutPrefix(matchBase, cmpPrefix); ok && matchMeetingRest(rest) {
			return true
		}
	}
	return false
}

func legacyIsGuestTranscriptPathIn(n *Node, src string, pass *codexListPass, fold bool) bool {
	if src == "" {
		return false
	}
	if legacyIsMeetingRoomTranscriptPathIn(n, src, pass, fold) {
		return true
	}
	base := filepath.Base(filepath.Dir(src))
	if fold {
		base = strings.ToLower(base)
	}
	former := "-" + nonAlnum.ReplaceAllString(compat.StateDir, "-")
	for _, suffix := range []string{"--persona-guest", former + "-guest"} {
		if fold {
			suffix = strings.ToLower(suffix)
		}
		if strings.HasSuffix(base, suffix) || strings.Contains(base, suffix+"-") {
			return true
		}
	}
	for _, dir := range pass.ownPersona(n).dirs {
		pfx := projectName(filepath.Join(dir, "guest"))
		if fold {
			pfx = strings.ToLower(pfx)
		}
		if base == pfx || strings.HasPrefix(base, pfx+"-") {
			return true
		}
	}
	return false
}

func legacyIsMeetingRoomProject(base string) bool {
	former := "-" + nonAlnum.ReplaceAllString(compat.StateDir, "-")
	for _, mark := range []string{"--persona-guest-meeting-", former + "-guest-meeting-"} {
		if i := strings.LastIndex(base, mark); i >= 0 && uuidRe.MatchString(base[i+len(mark):]) {
			return true
		}
	}
	return false
}
