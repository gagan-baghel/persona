package dictationsocket

import "time"

// The dictation socket's test hooks (#7891): what only the root's tests take of the component, because those tests
// still run it through the whole Service (the root's fake transcription contributions and the settings' routes). Each
// goes when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code and tests keep its unexported names; a hook production code could name by
// accident can never be deleted.

// StopWait is the package's wait, shared by every Component: how long a stop waits for the job's last text, which a
// root test shortens.
func (s *Component) StopWait() *time.Duration { return &dictationStopWait }
