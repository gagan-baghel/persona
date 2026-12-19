package savedplaces

// The saved places' test hooks (#7891): what only the root's tests take of the component, because those tests still
// run the tools through the whole Service (tools.go's dispatch). Each goes when the last root test that uses it moves
// into this package (docs/server/architecture.md "The assistant root package"). The component's own code and tests
// keep its unexported names; a hook production code could name by accident can never be deleted.

// MaxPlacesForTest is how many places the user may keep, for the root's test that fills them and then has save_place
// refuse one more.
const MaxPlacesForTest = placesMax

// BookForTest is the book this use of the saved places changes them under, for the root's test that every use takes
// the Service's one book.
func (c *Component) BookForTest() *Book { return c.book }
