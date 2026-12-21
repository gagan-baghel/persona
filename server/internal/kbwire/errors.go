package kbwire

import "errors"

// ErrKBOff is the knowledge base's off state: its engine is disabled in the
// manager configuration (kb.enabled) or the owner switched it off. Core and
// modules classify it with errors.Is without importing the knowledge package.
var ErrKBOff = errors.New("the knowledge base is off (manager.json kb.enabled)")
