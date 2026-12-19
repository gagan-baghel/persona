package svc

import "strings"

func kbDays(days []string) string { return strings.Join(days, ",") }

// kbCount keeps its receiver's name: c is taken.
func (s *Service) kbCount() int {
	c := len(s.kb.notes)
	return c
}
