package node

// deadPID is a process id no process can have, for fixtures that stand in for a process that exited. A small constant
// such as 999999 is a live process whenever the machine's pid counter passes it (Linux's pid_max is up to 4194304, so
// a long-running developer machine does), and the test then sees a process it expected not to exist. Linux caps pids
// at 2^22, macOS at 99999 and Windows ids are small multiples of four, so this is never live.
const deadPID = 2_000_000_000
