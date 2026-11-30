package main

import (
	"fmt"
	"os"
)

// retired.go holds the verbs that left the CLI (the hooks keep a session's fleet
// row on their own, and the close-out ceremony has no archive step): a
// deprecated alias and three stubs. Hook
// configurations and command copies installed by an older director still call
// them, so each keeps answering instead of failing as an unknown command.
// The stubs read no argument, no environment, no hub and no working directory,
// and write nothing. The alias reads and writes exactly what brief does, since
// it hands its arguments to brief. All four are removed one release later.

// runStatusAlias is `director status`: it says it is deprecated on stderr, then
// behaves exactly as `director brief` with the same arguments. It prints brief's
// view, not the old status lines, and exits with brief's exit code, so a script
// that parsed the old output or relied on its exit code must read brief's.
func runStatusAlias(args []string) int {
	fmt.Fprintln(os.Stderr, "director status is deprecated and now runs director brief (per project: director render)")
	return runBrief(args)
}

// runRetiredPresence is `director register` and `director heartbeat`: the verb
// is accepted, says so, and does nothing, with exit 0.
func runRetiredPresence(verb string) int {
	fmt.Fprintf(os.Stderr, "director %s is retired: session presence is automatic now; nothing to do\n", verb)
	return 0
}

// runRetiredDone is `director done`: accepted with any arguments (an older
// /director:complete copy passes --workstream), says where closing out went, and
// does nothing, with exit 0.
func runRetiredDone() int {
	fmt.Fprintln(os.Stderr, "director done is retired: close out a finished workstream with the director close-out command, naming the workstream; the command's spelling depends on the harness")
	return 0
}
