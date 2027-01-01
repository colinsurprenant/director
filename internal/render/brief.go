package render

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
// never stores a STATE.md.
//
// The brief of one project (BriefProject) holds, in the order a human coming back
// needs them:
//
//   - the counts        — how much there is of each
//   - CHARTER outlook   — where we're headed (read from disk; graceful if absent)
//   - needs you         — the open items that wait on the human (risk:escalate)
//   - where we are      — the resume positions, per workstream, each WHOLE: a handoff
//     says what comes next after what was done, so a cut line would lose the one
//     thing it is read for. An age line closes the section, naming positions the
//     project has moved on from (StaleAfter or more behind its newest event)
//   - carried forward   — every other open item
//   - decisions         — what changed: the newest briefDecisions of those in force,
//     newest first, and when there are more, the command that lists them all
//
// Each entry is one line that carries its id, and all but the positions are capped to
// a headline, as in the digest: `director show` has the full text. No open item is
// ever left out, however many there are. The all-projects brief (BriefFleet) is a
// short board for choosing what to pick up, not the sum of the projects' briefs.
//
// The date tags mirror the digest's (see render.dateTag): the human weighing
// staleness deserves the same signal a rehydrating session gets, from the same
// deterministic source — the event's own stamped ts, never the clock.
//
// It is fully deterministic (no time.Now(); every map is sorted before output)
// so the human reads the *same* brief a fresh session reads, and §13 t4's
// byte-identical gate covers it alongside render.

// briefDecisions is how many decisions a project's brief lists.
const briefDecisions = 10

// The board's own caps, in runes: one line says which project this is and where each
// of its workstreams stands, no more.
const (
	boardGoalRunes     = 240
	boardPositionRunes = 240
)

// BriefProject composes the brief for a single project. repoKey names the project
// both for its CHARTER path (<hub>/projects/<repoKey>/CHARTER.md) and its LOG.
func BriefProject(hub, repoKey string) (string, error) {
	p, err := readBrief(hub, repoKey)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	p.heading(&b)
	b.WriteString("\n## outlook\n")
	b.WriteString(p.outlook)

	b.WriteString("\n## needs you\n")
	if len(p.needsYou) == 0 {
		b.WriteString("(nothing)\n")
	}
	writeOpenItems(&b, p.needsYou, openItemBodyRunes)

	b.WriteString("\n## where we are\n")
	if len(p.proj.ResumeHandoffs) == 0 {
		b.WriteString("(no handoffs yet)\n")
	}
	p.writePositions(&b, 0)

	b.WriteString("\n## carried forward\n")
	switch {
	case len(p.proj.OpenItems) == 0:
		b.WriteString("(none open)\n")
	case len(p.others) == 0:
		b.WriteString("(nothing else open)\n")
	}
	writeOpenItems(&b, p.others, openItemCompactRunes)

	b.WriteString("\n## decisions\n")
	all := p.proj.Decisions
	if len(all) == 0 {
		b.WriteString("(none)\n")
	}
	older := max(0, len(all)-briefDecisions)
	for i := len(all) - 1; i >= older; i-- {
		d := all[i]
		fmt.Fprintf(&b, "- %s %s%s%s\n", NoControl(d.ID), dateTag(d.TS), areaTag(d.Area), headline(d.Body, decisionHeadlineRunes))
	}
	if older > 0 {
		fmt.Fprintf(&b, "(%d older: `director search --project %s --kind decision --live --limit %d` lists all %d, newest first)\n",
			older, NoControl(repoKey), len(all), len(all))
	}

	if len(p.proj.OpenItems)+len(p.proj.ResumeHandoffs)+len(all) > 0 {
		fmt.Fprintf(&b, "\n`director show --project %s <ulid>` prints one in full.\n", NoControl(repoKey))
	}
	return b.String(), nil
}

// BriefFleet composes the all-projects brief, a short board: every project under
// <hub>/projects/, in sorted (deterministic) order, each with its counts, its goal,
// its resume positions and the open items that need the human, one short line each.
// The other open items and the decisions are only counted. A hub with no projects
// yields a stable "(no projects yet)" line. A link that does not resolve, to an
// unmounted disk for example, gets a section that says why, and the other projects
// still print. A project that resolves but whose log cannot be read still fails the
// whole brief.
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
	for _, entry := range projects {
		b.WriteString("\n")
		if entry.err != nil {
			fmt.Fprintf(&b, "# project: %s\n\n(cannot read this project: %s)\n", NoControl(entry.key), oneLine(entry.err.Error()))
			continue
		}
		p, err := readBrief(hub, entry.key)
		if err != nil {
			return "", err
		}
		p.heading(&b)
		if goal := goalOf(p.outlook); goal != "" {
			fmt.Fprintf(&b, "goal: %s\n", headline(goal, boardGoalRunes))
		} else if p.outlook == noCharter {
			b.WriteString(noCharter)
		} else {
			b.WriteString("(no `Goal:` line in the charter)\n")
		}
		p.writePositions(&b, boardPositionRunes)
		writeOpenItems(&b, p.needsYou, openItemCompactRunes)
	}
	b.WriteString("\n`director brief --project <repo-key>` prints one project, `director show --project <repo-key> <ulid>` one entry in full.\n")
	return b.String(), nil
}

// projectBrief is what both briefs say about one project, read once.
type projectBrief struct {
	repoKey  string
	outlook  string // the CHARTER, or noCharter
	proj     Projection
	events   []event.Event
	needsYou []event.Event // the open items with risk escalate, in ULID order
	others   []event.Event // the rest of them
}

// readBrief reads a project's CHARTER and folds its LOG. A missing LOG is an empty
// fold (the store maps missing-file to empty), not an error.
func readBrief(hub, repoKey string) (projectBrief, error) {
	// Before the CHARTER is read: the store checks the key only when it reads the log.
	if err := event.CheckKeySegment(repoKey); err != nil {
		return projectBrief{}, err
	}
	events, err := event.NewStore(hub, repoKey).ReadAll()
	if err != nil {
		return projectBrief{}, fmt.Errorf("read log for %s: %s", NoControl(repoKey), oneLine(err.Error()))
	}
	p := projectBrief{repoKey: repoKey, outlook: charterOutlook(hub, repoKey), proj: Fold(events), events: events}
	for _, o := range p.proj.OpenItems {
		if o.Risk == event.RiskEscalate {
			p.needsYou = append(p.needsYou, o)
		} else {
			p.others = append(p.others, o)
		}
	}
	return p, nil
}

// heading writes the project's name and its counts, which cover everything that is
// live, listed below or not.
func (p projectBrief) heading(b *strings.Builder) {
	positions := 0
	for _, stack := range p.proj.ResumeHandoffs {
		positions += len(stack)
	}
	// A folder name of the hub, so not always a canonical key.
	fmt.Fprintf(b, "# project: %s\n%d resume point(s) · %d open item(s), %d need(s) you · %d decision(s)\n",
		NoControl(p.repoKey), positions, len(p.proj.OpenItems), len(p.needsYou), len(p.proj.Decisions))
	b.WriteString(newerSchemaLine(p.proj))
}

// writePositions writes the live resume positions, one line each, capped at max runes
// of body, or whole when max is 0.
func (p projectBrief) writePositions(b *strings.Builder, max int) {
	for _, ws := range sortedKeys(p.proj.ResumeHandoffs) {
		stack := p.proj.ResumeHandoffs[ws]
		for _, h := range stack {
			body := oneLine(h.Body)
			if max > 0 {
				body = headline(body, max)
			}
			fmt.Fprintf(b, "- %s %s[%s] %s\n", NoControl(h.ID), dateTag(h.TS), NoControl(ws), body)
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
	b.WriteString(staleLine(p.proj, p.events))
}

// writeOpenItems writes one line per item, its body capped at max runes.
func writeOpenItems(b *strings.Builder, items []event.Event, max int) {
	for _, o := range items {
		fmt.Fprintf(b, "- %s %s%s%s\n", NoControl(o.ID), dateTag(o.TS), escalateTag(o.Risk), headline(o.Body, max))
	}
}

// goalLine is a CHARTER's goal as the stub `director adopt` writes it, once the bold is
// off.
var goalLine = regexp.MustCompile(`(?i)^(?:[-*+]\s+)?goal:(.*)$`)

// goalOf returns the goal a CHARTER states on its "Goal:" line, or "" when it has no such
// line with text on it. Only that line is read; a goal that goes on below it ends in "…".
// A CHARTER is free text and a goal can be written in many ways: this reads one and
// guesses at none, because a board that shows the wrong text as a project's goal is worse
// than one that shows none.
func goalOf(charter string) string {
	lines := strings.Split(strings.ReplaceAll(charter, "**", ""), "\n")
	for i, line := range lines {
		m := goalLine.FindStringSubmatch(line)
		if m == nil || strings.TrimSpace(m[1]) == "" {
			continue
		}
		goal := strings.TrimSpace(m[1])
		if i+1 < len(lines) {
			// An indented line goes on with the one above it.
			next := lines[i+1]
			if strings.TrimSpace(next) != "" && strings.TrimLeft(next, " \t") != next {
				goal += "…"
			}
		}
		return goal
	}
	return ""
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

// noCharter stands in for the CHARTER of a project that has none.
const noCharter = "(no charter yet — run `director adopt` to add one)\n"

// charterOutlook returns the project's CHARTER.md (trimmed, and with control
// characters neutralised by NoControlLines) so the human reads the destination as
// written, or the stable noCharter line when it is absent — `director adopt` writes a
// CHARTER stub, so absence is the pre-adoption state, a graceful degrade rather than
// an error (§5.4, §6).
func charterOutlook(hub, repoKey string) string {
	path := filepath.Join(hub, "projects", repoKey, "CHARTER.md")
	data, err := os.ReadFile(path)
	if err != nil {
		// Any read failure (missing file, unreadable) degrades to the same stable
		// line: the brief must never crash on a project without a charter.
		return noCharter
	}
	text := strings.TrimRight(NoControlLines(string(data)), "\n")
	if strings.TrimSpace(text) == "" {
		return noCharter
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
		// By the store's own rule, so a broken hub never reads as an empty one.
		if event.PathTrulyAbsent(dir, err) {
			return nil, nil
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
