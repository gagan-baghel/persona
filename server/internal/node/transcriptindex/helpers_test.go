package transcriptindex

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/transcript/diskindex"
)

func diskindexMetaForTest(tb testing.TB, ino uint64, size int64, at time.Time) diskindex.Meta {
	tb.Helper()
	return diskindex.NewMeta(ino, size, at, at.Add(time.Second), 42, []byte{1})
}
