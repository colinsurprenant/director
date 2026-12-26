package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
)

const promoteUsage = "usage: director promote <ulid>... --to <doc>\n"

// promoteHelp follows the usage line in -h.
const promoteHelp = `Records that the rationale of these decisions now lives in <doc>: they leave the digest, and
one line pointing at the doc stays. Write the doc first, and give each ULID whole.
`

// runPromote folds aged-but-durable decision rationale into a slow-layer doc by
// appending one promote-marker (decision + status promoted + refs + promoted_to).
// The targets must be ULIDs the CLI previously surfaced — Promote rejects
// invented, non-decision, already-promoted, and superseded targets. It prints
// the marker's ULID on success.
//
// The documented shape is `director promote <ulid>... --to <doc>`, flag after
// the positionals, which stdlib flag parsing can't see — so the args are
// scanned by hand (one flag, accepted as --to/-to with a separate or =-joined
// value, any position).
func runPromote(args []string) int {
	usageErr := func(msg string) int {
		if msg != "" {
			failf("promote: %s\n", msg)
		}
		failf("%s", promoteUsage)
		return 2
	}

	// The flag package answers -h for the other verbs; this one scans its own args.
	if slices.ContainsFunc(args, isHelpFlag) {
		failf("%s%s", promoteUsage, promoteHelp)
		return 2
	}
	targets, doc, errMsg := parsePromoteArgs(args)
	if errMsg != "" {
		return usageErr(errMsg)
	}

	hub, ws, err := resolveContext()
	if err != nil {
		failf("promote: %v\n", err)
		return 1
	}
	// The marker carries the checkout default, so a default that is not a valid
	// name stops the write here, before the log is read, with the remedy.
	if !event.ValidWorkstreamName(ws.ID) {
		failf("promote: %s\n", invalidDefaultMessage("promote", ws.ID))
		return 1
	}
	store := event.NewStore(hub, ws.RepoKey)
	marker, err := event.Promote(store, ws.ID, targets, doc)
	if err != nil {
		if n, ok := newerSchemaN(err); ok {
			failf("promote: %s\n", newerSchemaRefusal(n))
			return 1
		}
		failf("%v\n", err) // the error already starts with "promote: "
		// A rejected target or destination is the user's mistake (exit 2), not a
		// system fault.
		if errors.Is(err, event.ErrPromoteTargetNotFound) ||
			errors.Is(err, event.ErrAlreadyPromoted) ||
			errors.Is(err, event.ErrTargetSuperseded) ||
			errors.Is(err, event.ErrInvalidTarget) ||
			errors.Is(err, event.ErrInvalidDoc) {
			return 2
		}
		return 1
	}
	fmt.Println(marker.ID)
	return 0
}

func isHelpFlag(arg string) bool {
	return arg == "-h" || arg == "-help" || arg == "--help" || arg == "--h"
}

// parsePromoteArgs is the pure argument scan behind runPromote, split out so
// the accepted forms are unit-testable without context/store wiring. It
// returns the target ids and the trimmed doc, or a non-empty errMsg for the
// caller to render as a usage error.
func parsePromoteArgs(args []string) (targets []string, doc string, errMsg string) {
	docSet := false
	setDoc := func(v string) string {
		if docSet {
			return "duplicate --to"
		}
		docSet = true
		doc = v
		return ""
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--to" || arg == "-to":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, "", "--to requires a doc path"
			}
			i++
			if msg := setDoc(args[i]); msg != "" {
				return nil, "", msg
			}
		case strings.HasPrefix(arg, "--to="):
			if msg := setDoc(strings.TrimPrefix(arg, "--to=")); msg != "" {
				return nil, "", msg
			}
		case strings.HasPrefix(arg, "-to="):
			if msg := setDoc(strings.TrimPrefix(arg, "-to=")); msg != "" {
				return nil, "", msg
			}
		case strings.HasPrefix(arg, "-"):
			return nil, "", fmt.Sprintf("unknown flag %q", arg)
		default:
			targets = append(targets, arg)
		}
	}
	doc = strings.TrimSpace(doc)
	if len(targets) == 0 {
		return nil, "", "at least one target ULID is required"
	}
	if doc == "" {
		return nil, "", "--to <doc> is required"
	}
	return targets, doc, ""
}
