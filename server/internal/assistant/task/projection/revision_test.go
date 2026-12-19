package projection

import (
	"strings"
	"testing"
)

func TestRevisionDigestCoversLabelsAndViewOrder(t *testing.T) {
	metaA := []byte(`{"Instance":"i","Writes":1,"Labels":{"d1":"Old"}}`)
	metaB := []byte(`{"Instance":"i","Writes":1,"Labels":{"d1":"New"}}`)
	views := [][32]byte{{1}, {2}}
	base := RevisionDigest(metaA, views)
	if !strings.HasPrefix(base, `W/"tr-task-v1-`) {
		t.Fatalf("token prefix = %q", base)
	}
	if changed := RevisionDigest(metaB, views); changed == base {
		t.Fatal("a direction label rename must change the revision digest")
	}
	reversed := RevisionDigest(metaA, [][32]byte{{2}, {1}})
	if reversed != base {
		t.Fatal("view order must not change the digest")
	}
	if RevisionDigest(metaA, nil) == RevisionDigest(metaA, views) {
		t.Fatal("row fingerprints must contribute to the digest")
	}
}
