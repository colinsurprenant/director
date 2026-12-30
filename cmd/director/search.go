package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

const searchUsage = `usage: director search [--kind <kind>[,<kind>]] [--area <area>] [--workstream <name>] [--live]
                       [--limit <n>] [--json] [--project <repo-key>] [<word>...]
Finds events containing any of the words, best match first; without words, lists what the
filters select, newest first. Put -- before a word that starts with a dash.
`

// searchHelp says what each flag selects. It follows the usage line in -h and after a
// flag error.
const searchHelp = `  --kind         decision, open-item, handoff or note; several with commas
  --area         the whole tag, not a part of it
  --workstream   the whole name
  --live         leave out what is closed, superseded, concluded or promoted
  --limit        how many hits to print (default 10)
  --json         the hits in the versioned JSON envelope
  --project      the project to search (default: this checkout's)
`

// runSearch finds events across a project's whole log by word and by filter, each
// with its folded lifecycle. It is the pull path for what the digest leaves out:
// decision bodies past the index, notes, and everything closed or superseded.
// Read-only, like show.
func runSearch(args []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), searchUsage, searchHelp) }
	q := render.SearchQuery{}
	var project string
	var jsonOutput bool
	fs.Func("project", "", func(v string) error {
		project = v
		return validProjectKey(v)
	})
	fs.Func("kind", "", func(v string) error {
		kinds, err := parseKinds(v)
		q.Kinds = append(q.Kinds, kinds...)
		return err
	})
	fs.Func("area", "", nonEmpty(&q.Area))
	fs.Func("workstream", "", nonEmpty(&q.Workstream))
	fs.BoolVar(&q.Live, "live", false, "")
	fs.IntVar(&q.Limit, "limit", render.SearchDefaultLimit, "")
	fs.BoolVar(&jsonOutput, "json", false, "")

	words, err := parseInterspersed(fs, args)
	if err != nil {
		var misuse *flagValueError
		if errors.As(err, &misuse) { // the flag package has printed its own errors
			fmt.Fprintf(os.Stderr, "search: %v\n", err)
		}
		return 2
	}
	if q.Limit < 1 {
		fmt.Fprintln(os.Stderr, "search: --limit must be at least 1")
		return 2
	}
	for _, word := range words {
		if strings.TrimSpace(word) == "" {
			fmt.Fprintln(os.Stderr, "search: a search word cannot be blank")
			return 2
		}
	}
	q.Terms = render.SearchTerms(words)
	if len(q.Terms) == 0 && len(q.Kinds) == 0 && q.Area == "" && q.Workstream == "" && !q.Live {
		fmt.Fprint(os.Stderr, "search: give at least one word or filter\n"+searchUsage)
		return 2
	}

	hub, repoKey, err := projectTarget(project)
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return 1
	}
	events, err := event.NewStore(hub, repoKey).ReadAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return 1
	}
	if len(events) == 0 {
		// Zero hits here is about the project looked in, not about the words.
		fmt.Fprintf(os.Stderr, "search: %s has no recorded events (--project <repo-key> looks in another project)\n", repoKey)
	}
	res := render.Search(render.Fold(events), events, q)
	if !jsonOutput {
		fmt.Print(render.SearchText(res))
		return 0
	}
	out, err := render.SearchJSON(res, repoKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %v\n", err)
		return 1
	}
	fmt.Print(string(out))
	return 0
}

// flagValueError is a flag given another flag as its value (see flagAsValue).
type flagValueError struct{ error }

// parseInterspersed parses args with fs and returns the positional words, taking
// flags wherever they stand. The flag package stops at the first word, so
// `search merge --area ci` would otherwise look for the word "--area" and answer
// with confidence. Everything after a bare -- is a word.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if err := flagAsValue(fs, args); err != nil {
			return nil, &flagValueError{err}
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return words, nil
		}
		if parsed := len(args) - len(rest); parsed > 0 && args[parsed-1] == "--" {
			return append(words, rest...), nil
		}
		words = append(words, rest[0])
		args = rest[1:]
	}
}

// nonEmpty sets a string flag and refuses an empty value, which an unset shell
// variable produces and which would silently drop the filter.
func nonEmpty(dst *string) func(string) error {
	return func(v string) error {
		if *dst = strings.TrimSpace(v); *dst == "" {
			return errors.New("empty value")
		}
		return nil
	}
}

// parseKinds reads a comma-separated list of event kinds.
func parseKinds(list string) ([]event.Kind, error) {
	var kinds []event.Kind
	for _, name := range strings.Split(list, ",") {
		kind := event.Kind(strings.ToLower(strings.TrimSpace(name)))
		if render.Vocabulary(kind) == nil {
			return nil, fmt.Errorf("unknown kind %q (decision, open-item, handoff or note)", name)
		}
		kinds = append(kinds, kind)
	}
	return kinds, nil
}
