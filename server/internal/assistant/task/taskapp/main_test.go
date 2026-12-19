package taskapp_test

import (
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/testhome"
)

func TestMain(m *testing.M) { os.Exit(testhome.Main(func() int { return dbtest.Main(m) })) }
