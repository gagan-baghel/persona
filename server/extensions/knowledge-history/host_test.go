package kbhistory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

type testWireError struct{ Code, Message string }

func (e *testWireError) Error() string                        { return e.Message }
func (e *testWireError) WireError() (string, json.RawMessage) { return e.Code, nil }

// Expose the selected keys and arguments. The host tests the actual catalogs.
type testLanguage struct{}

func (testLanguage) Has(string) bool { return true }
func (testLanguage) T(key string, args ...Args) string {
	key = strings.TrimPrefix(key, "assistant-kb_history.")
	if len(args) == 0 {
		return key
	}
	return fmt.Sprint(key, " ", args[0])
}

type testHost struct {
	*fakeHistory
	ht *historyTest
}

func (h testHost) Language(context.Context) Language                  { return testLanguage{} }
func (h testHost) Assets(context.Context) (Assets, error)             { return h.ht.e, nil }
func (h testHost) HistorySettings(context.Context) *history.KBHistory { return h.ht.cfg }
func (h testHost) History(context.Context) *history.KBHistory         { return h.ht.cfg }
func (testHost) Location(context.Context) *time.Location              { return time.UTC }
func (testHost) Connected() bool                                      { return true }
func (testHost) Wake()                                                {}
func (h testHost) Stopped(_ context.Context, source string, why Reason) {
	h.ht.notices = append(h.ht.notices, source+": "+why.String())
}
func (h testHost) Logf(format string, args ...any)                           { h.ht.t.Logf(format, args...) }
func (testHost) RefreshNames(context.Context, string, []history.HistoryChat) {}
func (h testHost) EditHistory(_ context.Context, source string, edit history.KBHistoryEdit) error {
	if !edit.SetBackDays {
		h.ht.t.Fatal("missing back days change")
	}
	h.ht.selection(func(s *testSelection) { v := s.History[source]; v.BackDays = edit.BackDays; s.History[source] = v })
	return nil
}
