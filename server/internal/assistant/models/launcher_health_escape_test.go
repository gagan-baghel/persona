package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A check answered by a node from before the cleanup is cleaned before the hub hands it on.
func TestCleanCheck(t *testing.T) {
	c := proto.LauncherCheck{
		Error:  "\x1b[31mAPI Error: 401 invalid key\x1b[0m",
		Answer: "\x1b]1337;CurrentDir=/Users/dev\x07OK",
	}
	CleanCheck(&c)
	if c.Error != "API Error: 401 invalid key" || c.Answer != "OK" {
		t.Fatalf("check = %+v", c)
	}
	blank := proto.LauncherCheck{OK: true}
	CleanCheck(&blank)
	if blank.Error != "" || blank.Answer != "" {
		t.Fatalf("blank check changed: %+v", blank)
	}
}
