package render

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
)

// StaleAfter is how far behind its project's newest event a position must sit
// before the brief says it has not moved. The age is read off the ULIDs, not the
// clock, so the brief stays a pure function of the log.
const StaleAfter = 30 * 24 * time.Hour

// Brief is the human re-orientation view (§16): the moving project-level
// narrative between the stable CHARTER (destination) and the per-session handoff
// (this step). It PROJECTS the bigger picture from artifacts already kept — it
// never stores a STATE.md — by composing, per project:
//
//   - CHARTER outlook   — where we're headed (read from disk; graceful if absent)
//   - resume stack      — where we are + what's next (per workstream, date-tagged),
//     closed by an age line naming positions the project has moved on from
//     (StaleAfter or more behind its newest event)
//   - open-set          — what's stuck / carried forward (date-tagged; risk:escalate = needs-you)
//   - active decisions  — what changed
//
// The date tags mirror the digest's (see render.dateTag): the human weighing
// staleness deserves the same signal a rehydrating session gets, from the same
// deterministic source — the event's own stamped ts, never the clock.
//
// It is fully deterministic (no time.Now(); every map is sorted before output)
// so the human reads the *same* brief a fresh session reads, and §13 t4's
// byte-identical gate covers it alongside render.
//
// v1 simplification: "decisions since last review" (§16) is rendered as the
// active (un-superseded) decisions — there is no persisted review watermark yet,
// so "since last review" collapses to "currently in force." The watermark is a
// fast-follow; the section header stays "decisions" to avoid implying otherwise.

// BriefProject composes the brief for a single project. repoKey names the project
// both for its CHARTER path (<hub>/projects/<repoKey>/CHARTER.md) and its LOG.
func BriefProject(hub, repoKey string) (string, error) {
	var b strings.Builder
	if err := writeProjectBrief(&b, hub, repoKey); err != nil {
		return "", err
	}
	return b.String(), nil
}

// BriefFleet composes the all-projects brief: every project under
// <hub>/projects/, in sorted (deterministic) order, each rendered as its own
// section. A hub with no projects yields a stable "(no projects yet)" line. A link
// that does not resolve, to an unmounted disk for example, gets a section that
// says why, and the other projects still print. A project that resolves but whose
// log cannot be read still fails the whole brief.
func BriefFleet(hub string) (string, error) {
	projects, err := listProjects(hub)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# director brief — all projects\n")
	if len(projects) == 0 {
		b.WriteString("\n(no projects yet)\n")
		return b.String(), nil
	}
	for _, p := range projects {
		b.WriteString("\n")
		if p.err != nil {
			fmt.Fprintf(&b, "# project: %s\n\n(cannot read this project: %s)\n", NoControl(p.key), oneLine(p.err.Error()))
			continue
		}
		if err := writeProjectBrief(&b, hub, p.key); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

// writeProjectBrief renders one project's section into b. It folds the project's
// LOG once and joins the CHARTER outlook with the folded narrative. A missing LOG
// is an empty fold (the store maps missing-file to empty), not an error.
func writeProjectBrief(b *strings.Builder, hub, repoKey string) error {
	// Before the CHARTER is read: the store checks the key only when it reads the log.
	if err := event.CheckKeySegment(repoKey); err != nil {
		return err
	}
	// A folder name of the hub, so not always a canonical key.
	fmt.Fprintf(b, "# project: %s\n", NoControl(repoKey))

	b.WriteString("\n## outlook\n")
	b.WriteString(charterOutlook(hub, repoKey))

	store := event.NewStore(hub, repoKey)
	events, err := store.ReadAll()
	if err != nil {
		return fmt.Errorf("read log for %s: %s", NoControl(repoKey), oneLine(err.Error()))
	}
	proj := Fold(events)

	b.WriteString("\n## where we are\n")
	if len(proj.ResumeHandoffs) == 0 {
		b.WriteString("(no handoffs yet)\n")
	} else {
		for _, ws := range sortedKeys(proj.ResumeHandoffs) {
			stack := proj.ResumeHandoffs[ws]
			for _, h := range stack {
				fmt.Fprintf(b, "- %s[%s] %s\n", dateTag(h.TS), NoControl(ws), oneLine(h.Body))
			}
			// A stack deeper than one means several positions of this
			// workstream are live at once; the human reading the brief should
			// know they are parallel positions, not a duplicate render. The
			// marker reports the state and prescribes nothing. Identical
			// wording to the digest's marker (see render.go's handoffs
			// section).
			if len(stack) > 1 {
				fmt.Fprintf(b, "(%d parallel positions on this workstream)\n", len(stack))
			}
		}
		if line := staleLine(proj, events); line != "" {
			b.WriteString(line)
		}
	}

	b.WriteString("\n## carried forward\n")
	if len(proj.OpenItems) == 0 {
		b.WriteString("(none open)\n")
	} else {
		for _, o := range proj.OpenItems {
			fmt.Fprintf(b, "- %s%s%s\n", dateTag(o.TS), escalateTag(o.Risk), oneLine(o.Body))
		}
	}

	b.WriteString("\n## decisions\n")
	if len(proj.Decisions) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, d := range proj.Decisions {
			fmt.Fprintf(b, "- %s\n", oneLine(d.Body))
		}
	}

	return nil
}

// staleLine is the age line that closes a project's "where we are" section: the
// positions of the project that sit StaleAfter or more behind its newest event,
// named by workstream. It returns "" when no position does, and also when the
// newest id does not parse (reads never validate ids, and there is then nothing
// to measure from). A position whose own id does not parse is skipped without a
// warning. Each workstream is named once, in ascending byte order, whatever the
// number of its stale positions; K counts positions. A pure function of the
// log, like the rest of the brief.
func staleLine(proj Projection, events []event.Event) string {
	newest, err := id.Time(LastID(events))
	if err != nil {
		return ""
	}
	k := 0
	var names []string
	for _, ws := range sortedKeys(proj.ResumeHandoffs) {
		stale := false
		for _, h := range proj.ResumeHandoffs[ws] {
			t, err := id.Time(h.ID)
			if err != nil || newest.Sub(t) < StaleAfter {
				continue
			}
			k++
			stale = true
		}
		if stale {
			names = append(names, "["+NoControl(ws)+"]")
		}
	}
	if k == 0 {
		return ""
	}
	return fmt.Sprintf("(%d position(s) on %s have not moved for %d+ days while this project kept working; if finished, close each with the director close-out command, naming the workstream; the command's spelling depends on the harness)\n",
		k, strings.Join(names, ", "), int(StaleAfter/(24*time.Hour)))
}

// charterOutlook returns the project's CHARTER.md (trimmed, and with control
// characters neutralised by NoControlLines) so the human reads the destination as
// written, or a stable "no charter yet" line when it is
// absent — `director adopt` writes a CHARTER stub, so absence is the pre-adoption
// state, a graceful degrade rather than an error (§5.4, §6).
func charterOutlook(hub, repoKey string) string {
	path := filepath.Join(hub, "projects", repoKey, "CHARTER.md")
	data, err := os.ReadFile(path)
	if err != nil {
		// Any read failure (missing file, unreadable) degrades to the same stable
		// line: the brief must never crash on a project without a charter.
		return "(no charter yet — run `director adopt` to add one)\n"
	}
	text := strings.TrimRight(NoControlLines(string(data)), "\n")
	if strings.TrimSpace(text) == "" {
		return "(no charter yet — run `director adopt` to add one)\n"
	}
	return text + "\n"
}

// projectEntry is one project of the hub. err is set when the entry is not a
// directory and cannot be statted, usually a link that leads nowhere, so nothing
// can say whether a project is behind it.
type projectEntry struct {
	key string
	err error
}

// listProjects lists the project directories under <hub>/projects/, links to
// directories included, sorted by key for deterministic all-projects ordering. A
// missing projects dir is an empty list, not an error: a fresh hub simply has no
// projects yet.
func listProjects(hub string) ([]projectEntry, error) {
	dir := filepath.Join(hub, "projects")
	entries, err := os.ReadDir(dir)
	if err != nil {
		// Not-exist on the ReadDir error is only a precondition, and the Lstat
		// re-check is what decides: on Windows, ReadDir on a path that exists as
		// a regular file also classifies as not-exist, which would silently read
		// a broken hub as an empty one — and Lstat (not Stat) keeps a dangling
		// symlink classified as broken. Same rationale as fleet.dirTrulyAbsent.
		if os.IsNotExist(err) {
			if _, statErr := os.Lstat(dir); os.IsNotExist(statErr) {
				return nil, nil
			}
		}
		return nil, fmt.Errorf("read projects dir: %w", err)
	}
	var projects []projectEntry
	for _, e := range entries {
		// DirEntry.IsDir is false for a link, even one to a directory. Stat follows
		// it, as doctor's hub scan and the event store do. The entry's type cannot
		// stand in for that: Go calls a Windows junction irregular, not a symlink.
		if !e.IsDir() {
			fi, err := os.Stat(filepath.Join(dir, e.Name()))
			if err != nil {
				// The error names the link, which is there for anyone who looks. What
				// is missing is its target.
				if target, lerr := os.Readlink(filepath.Join(dir, e.Name())); lerr == nil {
					err = fmt.Errorf("link to %s: %w", target, err)
				}
				projects = append(projects, projectEntry{key: e.Name(), err: err})
				continue
			}
			if !fi.IsDir() {
				continue // not a project: a stray file, or a link to one
			}
		}
		projects = append(projects, projectEntry{key: e.Name()})
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].key < projects[j].key })
	return projects, nil
}
