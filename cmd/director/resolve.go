package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

const resolveUsage = "usage: director resolve [--to <where>] <ulid> -   (why it ended, on stdin; a plain argument works too)\n"

// resolveHelp says what the two inputs are for. It follows the usage line in -h and
// in the refusal of a close without a reason.
const resolveHelp = `The reason says how the item ended: done, and where (a PR, a commit), or no longer
wanted, and who decided. --to names where the work went when it moved, was replaced or
was dropped: the ULID of a decision or of an open open-item, a URL, or a repo path.
`

// runResolve closes an open-item by appending a close-marker that says how it ended
// (§5.3, §17, docs/adr/0007). The target must be a ULID the CLI previously surfaced:
// Resolve rejects invented, non-open-item, and already-closed targets (§15.6). It
// prints the marker's ULID on success.
//
// Either way the item is shown in full on stderr: with the refusal when the reason
// is missing, and as the echo of a close. An item often holds several points and the
// digest shows only its headline, so this is where a session meets the points it did
// not have in mind, while it can still re-file them.
func runResolve(args []string) int {
	fs := flag.NewFlagSet("resolve", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), resolveUsage, resolveHelp) }
	var to string
	toFlag := &onceValue{name: "to", dst: &to}
	fs.Var(toFlag, "to", "where the work went")

	// Flag parsing stops at the first argument that is not a flag, so a --to written
	// between the id and the reason needs a second pass. One written after the
	// reason would be stored as part of it, so it is refused, as emit does.
	var target string
	rest := args
	for _, afterID := range []bool{false, true} {
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if err := flagAsValue(fs, rest); err != nil {
			failf("resolve: %v\n", err)
			return 2
		}
		rest = fs.Args()
		if afterID {
			break
		}
		if len(rest) == 0 {
			failf("%s", resolveUsage)
			return 2
		}
		target, rest = rest[0], rest[1:]
	}
	for _, tok := range rest {
		if name := misplacedFlag(fs, tok); name != "" {
			failf("resolve: flag %s comes after the reason; flags must come before it (or before the stdin `-`)\n", name)
			return 2
		}
	}
	if toFlag.set && to == "" {
		failf("resolve: --to is empty; name where the work went, or leave the flag out\n")
		return 2
	}
	reason, code := bodyArg("resolve", rest)
	if code != 0 {
		return code
	}

	hub, ws, err := resolveContext()
	if err != nil {
		failf("resolve: %v\n", err)
		return 1
	}
	// The marker carries the checkout default, so a default that is not a valid
	// name stops the write here, before the log is read, with the remedy.
	if !event.ValidWorkstreamName(ws.ID) {
		failf("resolve: %s\n", invalidDefaultMessage("resolve", ws.ID))
		return 1
	}
	store := event.NewStore(hub, ws.RepoKey)
	marker, item, err := event.Resolve(store, ws.ID, target, event.ResolveParams{Reason: reason, To: to})
	switch n, newer := newerSchemaN(err); {
	case err == nil:
	case newer:
		failf("resolve: %s\n", newerSchemaRefusal(n))
		return 1
	case errors.Is(err, event.ErrReasonRequired):
		failf("resolve: %v; nothing was written. Read the item, then close it with one:\n%s\n%s%s", err, itemInFull(item), resolveUsage, resolveHelp)
		return 2
	default:
		failf("resolve: %v\n", err)
		// A rejected target or destination is the user's mistake (exit 2), not a
		// system fault.
		if errors.Is(err, event.ErrTargetNotFound) || errors.Is(err, event.ErrAlreadyResolved) || errors.Is(err, event.ErrInvalidDestination) {
			return 2
		}
		return 1
	}
	fmt.Println(marker.ID)
	fmt.Fprintf(os.Stderr, "closes %s\nThat is every point in it, and there is no reopen: if one is not finished, emit it now as its own open-item.\n", itemInFull(item))
	return 0
}

// itemInFull is an open-item on one line with nothing cut: its id, kind, date and
// whole body.
func itemInFull(item event.Event) string {
	return render.EventLine(item, len(item.Body))
}
