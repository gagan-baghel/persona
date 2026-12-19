// Package workspace is the Task Workspace's board projection and read views (docs/assistant/todos.md "Board read
// contract"; the task-workspace module of #19908). The projection is the To-dos board's status groups with goal
// folding, its direction groups, sidebar tree and counts, its project groups, a to-do's effective direction, and the
// projected-view predicates they share: it reads the listed to-dos through Row and DirectionRow, which the root
// package's listed rows answer (todo_board_rows.go), and holds no state. The read views are a to-do's causal trace and
// journey with the adaptive visual's route (todo/journey, todo/visual), and the merge train's queue view
// (todo/mergetrain): a Component on a Host that reads the to-do book, the started plans and the asks
// (taskworkspace_wire.go), holding no state either. Both moved out of the root package (docs/server/architecture.md
// "The assistant root package"; step 2 of the plan on #19908).
//
//persona:layer application
package workspace
