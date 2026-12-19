package questionreads

// The read marks' test hooks (#7891): what only the root's tests take of the component, because those tests still
// drive the routes through the whole Service (the fleet's machines and the store of the root's fleet fake). Each goes
// when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code and tests keep its unexported names; a hook production code could name by
// accident can never be deleted.

// MarksPerPost is how many marks one POST may carry, which a root test goes one past.
func (c *Component) MarksPerPost() int { return questionReadsPerPost }

// MarkMaxLen is how long one mark may be, which a root test goes one past.
func (c *Component) MarkMaxLen() int { return questionReadMaxLen }
