package attachments

// The attachments' test hooks (#7891): what only the root's tests take of the component, because those tests still
// hand attachments through the whole Service (the fake hub's file.chunk and file.upload answers). Each goes when the
// last root test that uses it moves into this package (docs/server/architecture.md "The assistant root package"). The
// component's own code and tests keep its unexported names; a hook production code could name by accident can never
// be deleted.

// MostBytes is the package's constant attachmentMostBytes, the most one attachment may weigh, which the root's
// TestAttachmentsAreCopiedToAnotherComputer goes one past.
const MostBytes = attachmentMostBytes
