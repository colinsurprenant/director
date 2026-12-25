package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/render"
)

const resolveUsage = "usage: director resolve [--to <where>] <ulid> -   (why it ended, on stdin; a plain argument works too)\n"

// resolveHelp says what the two inputs are for. It follows the usage line in -h and
// in the refusal of a close without a reason.
const resolveHelp = `The reason says how the item ended: done, and where (a PR, a commit), or no longer
wanted, and who decided. --to names where the work went when it moved, was replaced or
was dropped: the ULID of a decision or of an open open-item, a URL, or a repo path.
`

// refile is what both answers ask for. The workstream is in it because an emit
// without one lands on the checkout's own, where the item's close-out does not look.
const refile = "emit each point that is not finished as its own open-item, with the area, risk and --workstream shown here"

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
	if toFlag.set && strings.TrimSpace(to) == "" {
		failf("resolve: --to is empty; name where the work went, or leave the flag out\n")
		return 2
	}
	// A close cannot be undone, so the two shapes in which an argument would be
	// stored as a reason nobody wrote are refused: a second id with something after
	// it (promote takes several ids; event.Resolve refuses one that is alone), and a
	// "-" that is not alone, which would leave stdin unread.
	if len(rest) > 1 {
		if _, err := id.Parse(strings.TrimSpace(rest[0])); err == nil {
			failf("resolve: %s is a second ULID, not a reason: resolve closes one item at a time. To say what replaced the item, use --to.\n", rest[0])
			return 2
		}
	}
	if len(rest) > 1 && slices.Contains(rest, "-") {
		failf("resolve: `-` reads the reason from stdin, so nothing can stand beside it\n")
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
		failf("resolve: %v; nothing was written. This is the item in full. A close ends every point in it and there is no reopen, so first %s.\n%s\n%s%s", err, refile, itemInFull(item), resolveUsage, resolveHelp)
		return 2
	default:
		failf("resolve: %v\n", err)
		// A rejected target, reason or destination is the user's mistake (exit 2), not
		// a system fault.
		if errors.Is(err, event.ErrTargetNotFound) || errors.Is(err, event.ErrAlreadyResolved) ||
			errors.Is(err, event.ErrInvalidReason) || errors.Is(err, event.ErrInvalidDestination) {
			return 2
		}
		return 1
	}
	fmt.Println(marker.ID)
	fmt.Fprintf(os.Stderr, "closes %s\nThat is every point in it, and there is no reopen: now %s.\n", itemInFull(item), refile)
	return 0
}

// itemInFull is an open-item on one line with nothing cut. Its tags are there
// because a point that is emitted again needs the same ones (refile), an escalate
// above all.
func itemInFull(item event.Event) string {
	tags := ""
	if item.Risk != "" {
		tags += " [risk:" + string(item.Risk) + "]"
	}
	if item.Area != "" {
		tags += " [" + item.Area + "]"
	}
	return render.NoControl(fmt.Sprintf("%s%s on %s: %s", item.ID, tags, item.Workstream, item.Body))
}
