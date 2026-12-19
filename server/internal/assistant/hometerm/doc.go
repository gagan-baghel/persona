// Package hometerm is home_terminal_read (#24424): the assistant reads what a command printed in one of the owner's
// own shells on a computer, the plain shells of that computer's home space (the space the web's Terminal page keeps,
// "My terminals" to the owner), and nothing else. It only reads, and only for a turn the owner sent from a full device
// (Host.OwnerSentTurn), in one of the owner's own conversations (Host.OwnersOwn).
//
// The node marks the home space in its panes.list answer (role "home"); this package never matches a space by its
// label. Of that space it reads only plain shells: no Agent, no session and no stopped Agent's terminal. The text it
// returns has its escape sequences and invisible characters removed, what looks like a secret masked, its oldest lines
// cut to keep about 8 KB, and goes back as quoted data with a notice that it is terminal output, not the owner's words
// (prompts.RenderHomeTerminalRead).
//
// tool.go is the gate and the kernel module; read.go finds the shell and reads it; clean.go is the text's way out.
// Package assistant registers the module (service.go), lists the tool per conversation (fleet_tools.go
// homeTerminalTools, in the nodes' discovery and the hub's ToolsFor) and answers its Host in owner_agent_words.go
// (docs/assistant/assistant.md "Reading the owner's terminal").
//
//persona:layer application
package hometerm
