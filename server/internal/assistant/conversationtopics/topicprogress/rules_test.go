package topicprogress_test

import "testing"

import "github.com/nwverse/persona/server/internal/archguard/domainrules"

func TestDomainRules(t *testing.T) { domainrules.Check(t) }
