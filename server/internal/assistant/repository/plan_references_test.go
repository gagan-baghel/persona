package repository

import (
	"strings"
	"testing"
)

func TestTaskPlanRepositoryReferencesNormalizeIdentity(t *testing.T) {
	const canonical = "https://github.com/example/project/issues/17"
	for _, raw := range []string{
		canonical,
		"[issue](" + canonical + ").",
		"https://GITHUB.COM/Example/Project/issues/17#issuecomment-9",
		"http://github.com/example/project/issues/17/?utm_source=task",
	} {
		if got, err := PlanReferences(raw); err != nil || len(got) != 1 || !got[canonical] {
			t.Errorf("reference %q: %v, %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		"#17", "example/project#17", "https://github.com/example/project",
		"https://github.com/example/project/issues/017",
		"https://github.com/example/project/issues/17extra",
	} {
		if got, err := PlanReferences(raw); err != nil || len(got) != 0 {
			t.Errorf("not an exact issue/PR reference %q: %v, %v", raw, got, err)
		}
	}
}

func TestTaskPlanRepositoryReferencesRejectUnsafeURLs(t *testing.T) {
	links := []string{
		"https://github.com/example/project/issues/17",
		"https://github.com/example/project/pull/17",
		"https://gitlab.com/group/project/-/issues/17",
		"https://gitlab.example.com/group/project/-/merge_requests/17",
	}
	for _, link := range links {
		for _, key := range []string{"token", "access_token", "private_token", "auth", "authorization", "password", "api_key", "apikey", "signature", "PRIVATE_TOKEN", "private%5Ftoken"} {
			raw := link + "?utm_source=task&" + key + "=test-only"
			refs, err := PlanReferences(raw)
			if err == nil || !strings.Contains(err.Error(), "unsafe repository") || len(refs) != 0 ||
				strings.Contains(err.Error(), raw) || strings.Contains(err.Error(), "test-only") {
				t.Fatalf("credential-bearing %s reference was accepted or echoed: refs=%v, error=%v", key, refs, err)
			}
		}
	}
	for _, raw := range []string{
		"https://me@example.com/example/project/issues/17",
		links[0] + "?private_token=%zz",
		links[0] + "?tracking=one;private_token=test-only",
		links[0] + "?private_token=test-only#%zz",
		links[0] + "#%zz",
		"https://%zz:@github.com/example/project/issues/17",
		"https://github.com:invalid/example/project/issues/17",
		"https://github.com/example/proj%zz/issues/17",
		links[3] + "#%zz",
	} {
		if refs, err := PlanReferences(raw); err == nil || !strings.Contains(err.Error(), "unsafe repository") ||
			len(refs) != 0 || strings.Contains(err.Error(), raw) || strings.Contains(err.Error(), "test-only") {
			t.Fatalf("unsafe reference %q was accepted or echoed: refs=%v, error=%v", raw, refs, err)
		}
	}
	if refs, err := PlanReferences("https://example.com/docs#%zz"); err != nil || len(refs) != 0 {
		t.Fatalf("unrelated malformed URL was treated as a repository reference: refs=%v, error=%v", refs, err)
	}
}
