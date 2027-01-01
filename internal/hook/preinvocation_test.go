package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/identity"
)

// preinvocation_test.go covers the Antigravity dialect and its delivery rule. The
// rule is tested on conversations: agySession writes the transcript agy writes (the
// record order and the fields are those of agy 1.6.4) and runs the hook before each
// model call, so a case counts what a whole session would be sent.

// --- the conversation harness ---------------------------------------------------

type agySession struct {
	t    *testing.T
	path string
	now  time.Time
	ws   identity.Workstream // the checkout the session is in
	logs string              // the hub it uses
	sent []string            // one "<source>@<turn>.<call>" per block sent
	n    int                 // turns so far
	step int                 // the step_index of the next record

	// hook answers a call with the Source it delivers for and the text it injects,
	// "" for nothing. The default is the rule alone.
	hook func(invocation *int) (source, text string)

	// Faults a release of agy could bring.
	unrecorded bool              // injected text leaves no record
	number     func(n int) *int  // the invocationNum sent for call n
	rename     *strings.Replacer // applied to every record written
	fixedStep  bool              // every record has the same step_index
}

func newAgySession(t *testing.T) *agySession {
	t.Helper()
	s := &agySession{
		t:      t,
		path:   filepath.Join(t.TempDir(), "transcript_full.jsonl"),
		now:    time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC),
		ws:     identity.Workstream{ID: "widget-main-0a1b2c3d", RepoKey: "github.com-o-widget"},
		logs:   "/home/u/.director",
		number: func(n int) *int { return &n },
		rename: strings.NewReplacer(),
	}
	s.hook = func(invocation *int) (string, string) {
		opening := invocation != nil && *invocation < deliveryCalls
		d, _ := lastDelivery(s.path, groundTruthMarker(s.logs, s.ws), opening)
		return d.due(opening), groundTruthMarker(s.logs, s.ws) + "\nThis is your authoritative current state"
	}
	return s
}

// raw appends text to the transcript as it is.
func (s *agySession) raw(text string) {
	s.t.Helper()
	f, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		s.t.Fatal(err)
	}
}

// record appends one record, a second after the one before it.
func (s *agySession) record(kind, source, content string) {
	s.t.Helper()
	s.now = s.now.Add(time.Second)
	if s.step++; s.fixedStep {
		s.step = 1
	}
	s.raw(s.rename.Replace(fmt.Sprintf(`{"step_index":%d,`, s.step-1)+`"source":`+jsonString(source)+`,"type":`+jsonString(kind)+
		`,"status":"DONE","created_at":"`+s.now.Format(time.RFC3339)+`","content":`) + jsonString(content) + "}\n")
}

func (s *agySession) block(text string) {
	s.record("SYSTEM_MESSAGE", "SYSTEM_SDK", "The following is a <SYSTEM_MESSAGE> not actually sent by the user.\n\n<SYSTEM_MESSAGE>\nThe following system message was injected by a PreInvocation hook:\n"+text+"\n</SYSTEM_MESSAGE>")
}

func (s *agySession) compaction() { s.record("CHECKPOINT", "SYSTEM", "a summary") }

// turnOpts bend one turn. Calls are counted from 0.
type turnOpts struct {
	lose    []int                     // calls whose hook is killed: nothing sent, nothing recorded
	compact []int                     // calls agy compacts before, which is after their hook ran
	before  map[int]func(*agySession) // run before that call's hook
}

func (s *agySession) turn(calls int, o turnOpts) {
	s.t.Helper()
	s.n++
	s.record("USER_INPUT", "USER_EXPLICIT", "go on")
	for call := range calls {
		if f := o.before[call]; f != nil {
			f(s)
		}
		if !slices.Contains(o.lose, call) {
			if source, text := s.hook(s.number(call)); source != "" {
				s.sent = append(s.sent, fmt.Sprintf("%s@%d.%d", source, s.n, call))
				if !s.unrecorded {
					s.block(text)
				}
			}
		}
		if slices.Contains(o.compact, call) {
			s.compaction()
		}
		s.record("PLANNER_RESPONSE", "MODEL", "")
		if call < calls-1 {
			s.record("GENERIC", "MODEL", "a tool result")
		}
	}
}

// slashCompact is `/compact` between two turns. With a message, agy answers it from
// the summary with no hook in between.
func (s *agySession) slashCompact(message bool) {
	s.record("USER_INPUT", "USER_EXPLICIT", "/compact")
	s.record("SYSTEM_MESSAGE", "SYSTEM", "Compacting the conversation")
	s.compaction()
	if message {
		s.record("PLANNER_RESPONSE", "MODEL", "an answer from the summary")
	}
}

// rewind is `/rewind` to the message at step: agy removes nothing from the file and
// numbers on from there.
func (s *agySession) rewind(step int) { s.step = step }

func (s *agySession) pause(d time.Duration) { s.now = s.now.Add(d) }

func pauseFor(d time.Duration) func(*agySession) { return func(s *agySession) { s.pause(d) } }

func (s *agySession) want(want ...string) {
	s.t.Helper()
	if !slices.Equal(s.sent, want) {
		s.t.Errorf("sent %v, want %v", s.sent, want)
	}
}

// --- the rule -------------------------------------------------------------------

func TestAntigravityDelivery(t *testing.T) {
	elsewhere := identity.Workstream{ID: "widget-topic-11112222", RepoKey: "github.com-o-widget"}
	moveTo := func(ws identity.Workstream) func(*agySession) { return func(s *agySession) { s.ws = ws } }
	const long = 5 * time.Hour

	for _, c := range []struct {
		name string
		run  func(s *agySession)
		want []string
	}{
		{"a fresh conversation gets one block", func(s *agySession) {
			s.turn(20, turnOpts{})
			s.turn(20, turnOpts{})
		}, []string{"startup@1.0"}},
		{"a lost send is retried on the next call", func(s *agySession) {
			s.turn(10, turnOpts{lose: []int{0}})
		}, []string{"startup@1.1"}},
		{"two lost sends are repaired at the next turn", func(s *agySession) {
			s.turn(10, turnOpts{lose: []int{0, 1}})
			s.turn(5, turnOpts{})
		}, []string{"startup@2.0"}},
		{"a compaction in the middle of a turn", func(s *agySession) {
			s.turn(10, turnOpts{compact: []int{5}})
		}, []string{"startup@1.0", "compact@1.6"}},
		{"the send after a compaction is lost", func(s *agySession) {
			s.turn(10, turnOpts{compact: []int{5}, lose: []int{6}})
		}, []string{"startup@1.0", "compact@1.7"}},
		{"both sends after a compaction are lost", func(s *agySession) {
			s.turn(10, turnOpts{compact: []int{5}, lose: []int{6, 7}})
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "compact@2.0"}},
		{"a compaction before the last call of a turn", func(s *agySession) {
			s.turn(6, turnOpts{compact: []int{5}})
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "compact@2.0"}},
		{"a compaction before the first call of a turn", func(s *agySession) {
			s.turn(3, turnOpts{})
			s.turn(5, turnOpts{compact: []int{0}})
		}, []string{"startup@1.0", "compact@2.1"}},
		{"/compact between turns", func(s *agySession) {
			s.turn(3, turnOpts{})
			s.slashCompact(false)
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "compact@2.0"}},
		{"/compact with a message", func(s *agySession) {
			s.turn(3, turnOpts{})
			s.slashCompact(true)
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "compact@2.0"}},
		{"three compactions in one turn", func(s *agySession) {
			s.turn(12, turnOpts{compact: []int{3, 7, 10}})
		}, []string{"startup@1.0", "compact@1.4", "compact@1.8", "compact@1.11"}},
		{"two compactions in a row", func(s *agySession) {
			s.turn(12, turnOpts{compact: []int{3, 4}})
		}, []string{"startup@1.0", "compact@1.4", "compact@1.5"}},
		{"six long pauses, each answered", func(s *agySession) {
			s.turn(2, turnOpts{})
			for range 6 {
				s.pause(long)
				s.turn(1, turnOpts{})
			}
		}, []string{"startup@1.0", "resume@2.0", "resume@3.0", "resume@4.0", "resume@5.0", "resume@6.0", "resume@7.0"}},
		{"pauses of exactly 4 hours are not long", func(s *agySession) {
			s.turn(2, turnOpts{})
			s.pause(4*time.Hour - time.Second)
			s.turn(1, turnOpts{})
		}, []string{"startup@1.0"}},
		{"killed right after the block, back in three days", func(s *agySession) {
			s.record("USER_INPUT", "USER_EXPLICIT", "go")
			s.block(groundTruthMarker(s.logs, s.ws))
			s.pause(72 * time.Hour)
			s.turn(3, turnOpts{})
		}, []string{"resume@1.0"}},
		{"a long pause at the third call waits for the next turn", func(s *agySession) {
			s.turn(6, turnOpts{before: map[int]func(*agySession){2: pauseFor(long)}})
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "resume@2.0"}},
		{"a move at the third call waits for the next turn", func(s *agySession) {
			s.turn(6, turnOpts{before: map[int]func(*agySession){2: moveTo(elsewhere)}})
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "resume@2.0"}},
		{"a move to another worktree and back", func(s *agySession) {
			home := s.ws
			s.turn(3, turnOpts{})
			s.ws = elsewhere
			s.turn(3, turnOpts{})
			s.turn(3, turnOpts{})
			s.ws = home
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "resume@2.0", "resume@4.0"}},
		{"the same names in another hub", func(s *agySession) {
			s.turn(3, turnOpts{})
			s.logs += "/" // the same directory, spelled another way
			s.turn(3, turnOpts{})
			s.logs = "/repo/b/hub"
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "resume@3.0"}},
		{"the first send after a move is lost", func(s *agySession) {
			s.turn(3, turnOpts{})
			s.ws = elsewhere
			s.turn(4, turnOpts{lose: []int{0}})
		}, []string{"startup@1.0", "resume@2.1"}},
		{"two names that differ only in a control character", func(s *agySession) {
			s.ws.ID = "line\x01one"
			s.turn(3, turnOpts{})
			s.ws.ID = "line\x02one"
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "resume@2.0"}},
		{"a name with a quote, a bracket and a line break is found again", func(s *agySession) {
			s.ws.ID = "a\" @ \"b]\nc"
			s.turn(3, turnOpts{})
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0"}},
		{"a conversation that began, and compacted, before the install", func(s *agySession) {
			for range 3 {
				s.record("USER_INPUT", "USER_EXPLICIT", "go")
				s.compaction()
				s.record("PLANNER_RESPONSE", "MODEL", "")
			}
			s.turn(5, turnOpts{})
		}, []string{"compact@1.0"}},
		{"a rewind to the first question after /compact", func(s *agySession) {
			s.turn(3, turnOpts{})
			s.slashCompact(false)
			question := s.step
			s.turn(3, turnOpts{})
			s.rewind(question)
			s.turn(3, turnOpts{})
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "compact@2.0", "compact@3.0"}},
		{"a rewind to before a compaction", func(s *agySession) {
			s.turn(3, turnOpts{})
			question := s.step
			s.turn(6, turnOpts{compact: []int{2}})
			s.rewind(question)
			s.turn(6, turnOpts{})
		}, []string{"startup@1.0", "compact@2.3"}},
		{"a rewind past the only block", func(s *agySession) {
			s.turn(3, turnOpts{lose: []int{0, 1}})
			question := s.step
			s.turn(3, turnOpts{})
			s.rewind(question)
			s.turn(3, turnOpts{})
		}, []string{"startup@2.0", "startup@3.0"}},
		{"a rewind that leaves the block in place", func(s *agySession) {
			s.turn(3, turnOpts{})
			question := s.step
			s.turn(3, turnOpts{})
			s.rewind(question)
			s.turn(3, turnOpts{})
			s.rewind(question + 1)
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0"}},
		{"what a rewind undid is no pause and no response", func(s *agySession) {
			s.turn(3, turnOpts{})
			question := s.step
			s.pause(long)
			s.turn(3, turnOpts{lose: []int{0, 1}})
			s.rewind(question)
			s.now = s.now.Add(-long)
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0"}},
		{"a fork starts a transcript of its own", func(s *agySession) {
			s.turn(3, turnOpts{})
			s.path = filepath.Join(s.t.TempDir(), "fork.jsonl")
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "startup@2.0"}},
		{"the marker quoted in a prompt, a tool result and another harness message", func(s *agySession) {
			s.record("USER_INPUT", "USER_EXPLICIT", "what is "+groundTruthMarker(s.logs, s.ws)+"?")
			s.record("GENERIC", "MODEL", groundTruthMarker(s.logs, s.ws))
			s.record("SYSTEM_MESSAGE", "SYSTEM", groundTruthMarker(s.logs, s.ws))
			s.turn(3, turnOpts{})
			s.record("GENERIC", "MODEL", groundTruthMarker(s.logs, elsewhere))
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0"}},
		{"another plugin's injected text is no block", func(s *agySession) {
			s.block("some other hook's words")
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0"}},
		{"a block whose body quotes another marker", func(s *agySession) {
			s.block(groundTruthMarker(s.logs, s.ws) + "\n- an open item about " + groundTruthMarker(s.logs, elsewhere))
			s.turn(3, turnOpts{})
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newAgySession(t)
			c.run(s)
			s.want(c.want...)
		})
	}
}

// TestAntigravityFormatChanges pins what the spec's table (section 5) says each
// change to a format agy does not document would cost. The bound is the point: no
// change may put a block in front of every model call.
func TestAntigravityFormatChanges(t *testing.T) {
	absent := func(int) *int { return nil }
	rename := func(pairs ...string) func(*agySession) {
		return func(s *agySession) { s.rename = strings.NewReplacer(pairs...) }
	}
	unreadable := func(s *agySession) {
		dir := s.t.TempDir()
		inner := s.hook
		s.hook = func(n *int) (string, string) {
			real := s.path
			s.path = filepath.Join(dir, "gone.jsonl")
			defer func() { s.path = real }()
			return inner(n)
		}
	}
	// Two turns of 30 calls, each with a compaction in the middle, then /compact and a
	// third turn.
	session := func(s *agySession) {
		s.turn(30, turnOpts{compact: []int{10}})
		s.turn(30, turnOpts{compact: []int{10}})
		s.slashCompact(false)
		s.turn(30, turnOpts{})
	}
	flood := []string{
		"startup@1.0", "startup@1.1", "compact@1.11", "compact@1.12",
		"compact@2.0", "compact@2.1", "compact@2.11", "compact@2.12",
		"compact@3.0", "compact@3.1",
	}

	for _, c := range []struct {
		name  string
		fault func(*agySession)
		run   func(*agySession)
		want  []string
	}{
		{"none", func(*agySession) {}, session,
			[]string{"startup@1.0", "compact@1.11", "compact@2.11", "compact@3.0"}},
		{"invocationNum is gone", func(s *agySession) { s.number = absent }, session,
			[]string{"compact@1.11", "compact@2.11"}},
		{"only a 0 is left out", func(s *agySession) {
			s.number = func(n int) *int {
				if n == 0 {
					return nil
				}
				return &n
			}
		}, session, []string{"startup@1.1", "compact@1.11", "compact@2.11", "compact@3.1"}},
		{"the transcript cannot be read", unreadable, session,
			[]string{"startup@1.0", "startup@1.1", "startup@2.0", "startup@2.1", "startup@3.0", "startup@3.1"}},
		{"invocationNum is gone and the transcript cannot be read", func(s *agySession) {
			s.number = absent
			unreadable(s)
		}, session, nil},
		{"injected text is not recorded", func(s *agySession) { s.unrecorded = true }, session, flood},
		{"SYSTEM_MESSAGE is renamed", rename("SYSTEM_MESSAGE", "HOOK_MESSAGE"), session, flood},
		{"SYSTEM_SDK is renamed", rename("SYSTEM_SDK", "HOOK"), session, flood},
		{"content is renamed", rename(`"content"`, `"text"`), session, flood},
		{"CHECKPOINT is renamed", rename("CHECKPOINT", "SUMMARY"), session, []string{"startup@1.0"}},
		{"PLANNER_RESPONSE is renamed", rename("PLANNER_RESPONSE", "MODEL_RESPONSE"), session,
			[]string{"startup@1.0", "compact@2.0", "compact@3.0"}},
		{"nothing is recorded and PLANNER_RESPONSE is renamed", func(s *agySession) {
			s.unrecorded = true
			s.rename = strings.NewReplacer("PLANNER_RESPONSE", "MODEL_RESPONSE")
		}, session, []string{"startup@1.0", "startup@1.1", "compact@2.0", "compact@2.1", "compact@3.0", "compact@3.1"}},
		{"USER_INPUT is renamed", rename("USER_INPUT", "PROMPT"), session,
			[]string{"startup@1.0", "compact@1.11", "compact@2.11", "compact@3.0"}},
		{"USER_INPUT is renamed: one more retry after /compact", rename("USER_INPUT", "PROMPT"), func(s *agySession) {
			s.turn(3, turnOpts{})
			s.slashCompact(false)
			s.turn(9, turnOpts{lose: []int{0, 1}})
		}, []string{"startup@1.0", "compact@2.2"}},
		{"step_index is gone", rename(`"step_index"`, `"index"`), func(s *agySession) {
			session(s)
			question := s.step
			s.turn(3, turnOpts{})
			s.rewind(question)
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0", "compact@1.11", "compact@2.11", "compact@3.0"}},
		{"step_index no longer counts", func(s *agySession) { s.fixedStep = true }, session,
			[]string{"startup@1.0", "startup@1.1", "startup@2.0", "startup@2.1", "startup@3.0", "startup@3.1"}},
		{"created_at is gone", rename(`"created_at"`, `"at"`), func(s *agySession) {
			s.turn(3, turnOpts{})
			s.pause(72 * time.Hour)
			s.turn(3, turnOpts{})
		}, []string{"startup@1.0"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newAgySession(t)
			c.fault(s)
			c.run(s)
			s.want(c.want...)
		})
	}

	// Lines that stop parsing after a compaction must close the window, not hold it
	// open, even while nothing sent is recorded.
	t.Run("lines stop parsing after a compaction", func(t *testing.T) {
		s := newAgySession(t)
		s.unrecorded = true
		garble := func(s *agySession) { s.raw("{not json\n") }
		before := map[int]func(*agySession){}
		for call := 11; call < 60; call++ {
			before[call] = garble
		}
		s.rename = strings.NewReplacer("PLANNER_RESPONSE", "MODEL_RESPONSE")
		s.turn(60, turnOpts{compact: []int{10}, before: before})
		s.want("startup@1.0", "startup@1.1", "compact@1.11", "compact@1.12")
	})
}

// TestLastDeliveryReading covers the reading itself: what a line does to the
// answer when it is cut, very long, or too far back.
func TestLastDeliveryReading(t *testing.T) {
	read := func(t *testing.T, s *agySession, opening bool) delivery {
		t.Helper()
		d, err := lastDelivery(s.path, groundTruthMarker(s.logs, s.ws), opening)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	t.Run("a half-written last line is no obstacle", func(t *testing.T) {
		s := newAgySession(t)
		s.block(groundTruthMarker(s.logs, s.ws))
		s.raw(`{"type":"USER_INP`)
		if d := read(t, s, true); !d.block || !d.current {
			t.Errorf("the block before it must be found: %+v", d)
		}
	})
	t.Run("after a compaction it counts as a response", func(t *testing.T) {
		s := newAgySession(t)
		s.compaction()
		s.raw(`{"type":"PLANNER_RESP`)
		if d := read(t, s, false); d.responses != 1 || d.due(false) != sourceCompact {
			t.Errorf("got %+v, due %q", d, d.due(false))
		}
	})
	t.Run("a line without a valid time is skipped by the 4-hour rule", func(t *testing.T) {
		s := newAgySession(t)
		s.block(groundTruthMarker(s.logs, s.ws))
		s.raw(`{"type":"GENERIC","created_at":"yesterday"}` + "\n" + `{"type":"GENERIC","created_at":7}` + "\n")
		s.pause(5 * time.Hour)
		s.record("USER_INPUT", "USER_EXPLICIT", "back")
		if d := read(t, s, true); !d.paused || d.responses != 0 {
			t.Errorf("the pause spans the two lines, and neither is an unparsable one: %+v", d)
		}
	})
	t.Run("a late call stops once nothing can be due", func(t *testing.T) {
		for name, add := range map[string]func(*agySession){
			"responses":              func(s *agySession) { s.record("PLANNER_RESPONSE", "MODEL", "") },
			"lines that don't parse": func(s *agySession) { s.raw("{not json\n") },
		} {
			s := newAgySession(t)
			s.compaction()
			for range 5 {
				add(s)
			}
			if d := read(t, s, false); d.responses != deliveryCalls+1 || d.compaction {
				t.Errorf("%s: read on to %+v, past the %d that settle it", name, d, deliveryCalls)
			}
			if d := read(t, s, true); !d.compaction {
				t.Errorf("%s: an opening call must read on to the compaction: %+v", name, d)
			}
		}
	})
	t.Run("a very long line", func(t *testing.T) {
		s := newAgySession(t)
		s.block(groundTruthMarker(s.logs, s.ws))
		s.record("GENERIC", "MODEL", strings.Repeat("x", 3<<20))
		if d := read(t, s, true); !d.current {
			t.Errorf("the block before a 3 MB record must be found: %+v", d)
		}
	})
	t.Run("nothing within the read limit", func(t *testing.T) {
		s := newAgySession(t)
		s.block(groundTruthMarker(s.logs, s.ws))
		fi, err := os.Stat(s.path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(s.path, fi.Size()+maxTranscriptBack); err != nil { // one sparse line of zero bytes
			t.Fatal(err)
		}
		s.raw("\n")
		s.record("USER_INPUT", "USER_EXPLICIT", "go")
		if d := read(t, s, true); d.block || d.due(true) != sourceStartup {
			t.Errorf("a block out of reach counts as none: %+v", d)
		}
	})
	t.Run("a path that is no regular file", func(t *testing.T) {
		if _, err := lastDelivery(t.TempDir(), "m", true); err == nil {
			t.Error("a directory must be refused")
		}
		if _, err := lastDelivery("", "m", true); err == nil {
			t.Error("an empty path must be an error")
		}
	})
}

// TestReadLinesBackward compares the backward reader with a plain split, on lines
// whose lengths fall on every side of a piece boundary.
func TestReadLinesBackward(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, final := range []string{"\n", ""} {
		var lines []string
		for _, n := range []int{transcriptPiece, transcriptPiece - 1, transcriptPiece + 1, 3*transcriptPiece + 7, 1, 40} {
			long := make([]byte, n)
			for i := range long {
				long[i] = byte('a' + rng.Intn(26))
			}
			lines = append(lines, string(long))
		}
		for range 3000 {
			lines = append(lines, fmt.Sprintf("%d-%s", len(lines), strings.Repeat("b", rng.Intn(400))))
		}
		path := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+final), 0o644); err != nil {
			t.Fatal(err)
		}
		var got []string
		if err := readLinesBackward(path, func(line []byte) bool {
			got = append(got, string(line))
			return true
		}); err != nil {
			t.Fatal(err)
		}
		slices.Reverse(got)
		if !slices.Equal(got, lines) {
			t.Errorf("final %q: read %d lines, want %d, or their text differs", final, len(got), len(lines))
		}
	}
}

// --- the payload ----------------------------------------------------------------

// agyPayload is a hook payload as agy 1.6.4 sends it, scrubbed. An empty root omits
// rootConversationId; each extra is one raw `"key":value` member.
func agyPayload(hookEvent, root, conversation, cwd, transcript string, extra ...string) string {
	parts := []string{
		`"conversationId":` + jsonString(conversation),
		`"workspacePaths":[` + jsonString(cwd) + `]`,
		`"transcriptPath":` + jsonString(transcript),
		`"artifactDirectoryPath":"/nowhere/artifacts"`,
		`"modelName":"gemini-4-neon-high"`,
		`"lastUserInput":"words only the user typed"`,
		`"hookEventName":` + jsonString(hookEvent),
		`"cwd":` + jsonString(cwd),
	}
	if root != "" {
		parts = append(parts, `"rootConversationId":`+jsonString(root))
	}
	return "{" + strings.Join(append(parts, extra...), ",") + "}"
}

func TestAntigravityPayloadMapping(t *testing.T) {
	t.Setenv(hookAgentEnv, " antigravity ")
	n := func(v int) *int { return &v }
	base := Input{SessionID: "root", TranscriptPath: "/t.jsonl", CWD: "/repo", Agent: "antigravity"}
	with := func(event string, f func(*Input)) Input {
		in := base
		in.HookEventName = event
		f(&in)
		return in
	}
	for _, c := range []struct {
		name, payload string
		want          Input
	}{
		{"PreInvocation", agyPayload("PreInvocation", "root", "root", "/repo", "/t.jsonl", `"invocationNum":0`, `"initialNumSteps":1`),
			with("PreInvocation", func(in *Input) { in.Invocation = n(0) })},
		{"PostToolUse", agyPayload("PostToolUse", "root", "root", "/repo", "/t.jsonl", `"stepIdx":5`, `"toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"ls"}}`),
			with("PostToolUse", func(in *Input) { in.ToolName = "run_command" })},
		{"Stop", agyPayload("Stop", "root", "root", "/repo", "/t.jsonl", `"executionNum":1`, `"terminationReason":"NO_TOOL_CALL"`, `"fullyIdle":true`, `"continuationActive":true`),
			with("Stop", func(in *Input) { in.StopHookActive = true })},
		{"a subagent", agyPayload("PreInvocation", "root", "child", "/repo", "/t.jsonl", `"invocationNum":3`),
			with("PreInvocation", func(in *Input) { in.AgentID, in.Invocation = "child", n(3) })},
		{"no root id", agyPayload("PreInvocation", "", "only", "/repo", "/t.jsonl", `"invocationNum":1`),
			with("PreInvocation", func(in *Input) { in.SessionID, in.Invocation = "only", n(1) })},
		{"no invocationNum", agyPayload("PreInvocation", "root", "root", "/repo", "/t.jsonl"), with("PreInvocation", func(*Input) {})},
		{"invocationNum null", agyPayload("PreInvocation", "root", "root", "/repo", "/t.jsonl", `"invocationNum":null`), with("PreInvocation", func(*Input) {})},
		{"invocationNum of another type", agyPayload("PreInvocation", "root", "root", "/repo", "/t.jsonl", `"invocationNum":"0"`), with("PreInvocation", func(*Input) {})},
		{"invocationNum below 0", agyPayload("PreInvocation", "root", "root", "/repo", "/t.jsonl", `"invocationNum":-1`), with("PreInvocation", func(*Input) {})},
	} {
		got, err := parseInput(strings.NewReader(c.payload))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}

	// Without the prefix the same bytes are read in Claude Code's names, which is why
	// the prefix has to be there before the parse.
	t.Setenv(hookAgentEnv, "")
	if got, err := parseInput(strings.NewReader(agyPayload("Stop", "root", "root", "/repo", "/t.jsonl"))); err != nil || got.SessionID != "" {
		t.Errorf("without DIRECTOR_HOOK_AGENT: %+v, %v", got, err)
	}
}

// --- through Dispatch -----------------------------------------------------------

// agyFixture is an adopted repo and one conversation in it whose hook is the real
// one, run through Dispatch.
type agyFixture struct {
	*agySession
	hub, repo string
}

func newAgyFixture(t *testing.T) *agyFixture {
	t.Helper()
	t.Setenv(hookAgentEnv, "antigravity")
	f := &agyFixture{agySession: newAgySession(t), hub: t.TempDir(), repo: gitRepo(t, "widget", "main")}
	f.ws = mustResolve(t, f.repo)
	adoptRepo(t, f.hub, f.ws.RepoKey)
	f.hook = func(n *int) (string, string) {
		if text := f.call(n); text != "" {
			return "sent", text
		}
		return "", ""
	}
	return f
}

func (f *agyFixture) dispatch(event, payload string) string {
	f.t.Helper()
	var out bytes.Buffer
	if code := Dispatch(event, strings.NewReader(payload), &out, f.hub); code != 0 {
		f.t.Fatalf("%s: exit %d, want 0", event, code)
	}
	return out.String()
}

// call runs the PreInvocation hook of the top-level session and returns the text it
// injects. The answer is checked as an exact shape: agy discards one that has an
// unknown key.
func (f *agyFixture) call(n *int) string {
	f.t.Helper()
	var extra []string
	if n != nil {
		extra = append(extra, fmt.Sprintf(`"invocationNum":%d`, *n))
	}
	return agyInjected(f.t, f.dispatch(EventPreInvocation, agyPayload("PreInvocation", "conv-1", "conv-1", f.repo, f.path, extra...)))
}

func (f *agyFixture) callN(n int) string { f.t.Helper(); return f.call(&n) }

func agyInjected(t *testing.T, raw string) string {
	t.Helper()
	if raw == "" {
		return ""
	}
	var out struct {
		InjectSteps []struct {
			SystemMessage struct {
				SystemMessage string `json:"systemMessage"`
			} `json:"systemMessage"`
		} `json:"injectSteps"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil || len(out.InjectSteps) != 1 {
		t.Fatalf("not one injected step and nothing else (%v): %.300s", err, raw)
	}
	text := out.InjectSteps[0].SystemMessage.SystemMessage
	want, err := json.Marshal(map[string]any{"injectSteps": []any{map[string]any{"systemMessage": map[string]any{"systemMessage": text}}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(raw) != string(want) {
		t.Fatalf("the answer is not the exact shape:\n%.300s", raw)
	}
	return text
}

// health returns the lines the health log gained since the last call of it.
func (f *agyFixture) health(seen *int) []string {
	f.t.Helper()
	lines := strings.Split(strings.TrimSpace(readHealth(f.t, f.hub)), "\n")
	if lines[0] == "" {
		lines = nil
	}
	fresh := lines[*seen:]
	*seen = len(lines)
	return fresh
}

// wantLine fails unless lines is exactly one line, for event, holding each part.
func wantLine(t *testing.T, what string, lines []string, event string, parts ...string) {
	t.Helper()
	if len(lines) != 1 {
		t.Errorf("%s: %d health lines, want 1: %q", what, len(lines), lines)
		return
	}
	for _, p := range append(parts, "\t"+event+"\t") {
		if !strings.Contains(lines[0], p) {
			t.Errorf("%s: health line lacks %q: %q", what, p, lines[0])
		}
	}
}

// TestPreInvocationInjectsTheSessionStartBlock: the block is the one a Claude Code
// session gets, with the marker line in front of it, and the user's words are in
// neither the block nor the health log.
func TestPreInvocationInjectsTheSessionStartBlock(t *testing.T) {
	f := newAgyFixture(t)
	var seen int
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	got := f.callN(0)
	wantLine(t, "a send", f.health(&seen), EventPreInvocation, "ok=true", "session=conv-1", "injected ground truth", "source=startup", "invocation=0")
	if !fleetRowExists(t, f.hub, f.ws.ID) {
		t.Error("the first call must register the session's row")
	}

	marker := `[Director ground truth: "` + f.ws.ID + `" @ "` + f.ws.RepoKey + `" in ` + strconv.Quote(f.hub) + "]\n"
	block, ok := strings.CutPrefix(got, marker)
	if !ok {
		t.Fatalf("the block must open with %q:\n%.300s", marker, got)
	}
	t.Setenv(hookAgentEnv, "")
	if want := injectedContext(t, f.dispatch(EventSessionStart, startJSON("conv-1", f.repo, "startup"))); block != want {
		t.Errorf("after the marker the block must be Claude Code's:\n--- antigravity ---\n%s\n--- claude ---\n%s", block, want)
	}
	for path, content := range hubSnapshot(t, f.hub) {
		if strings.Contains(content, "words only the user typed") {
			t.Errorf("%s holds what the user typed", path)
		}
	}
}

// TestPreInvocationSession runs whole turns through the real hook: one block at the
// start, one after each compaction, and no output or health line in between.
func TestPreInvocationSession(t *testing.T) {
	f := newAgyFixture(t)
	f.turn(6, turnOpts{lose: []int{0}, compact: []int{3}})
	f.turn(4, turnOpts{})
	f.slashCompact(false)
	f.turn(4, turnOpts{})
	f.pause(5 * time.Hour)
	f.turn(4, turnOpts{})
	f.want("sent@1.1", "sent@1.4", "sent@3.0", "sent@4.0")
	var seen int
	lines := f.health(&seen)
	var sources []string
	for _, l := range lines {
		_, after, _ := strings.Cut(l, "source=")
		source, _, _ := strings.Cut(after, ",")
		sources = append(sources, source)
	}
	if want := []string{"startup", "compact", "compact", "resume"}; !slices.Equal(sources, want) {
		t.Errorf("health lines report %v, want one per send, %v:\n%s", sources, want, strings.Join(lines, "\n"))
	}
}

// TestPreInvocationCompactSteps: after a compaction a block over budget gets the
// after-compaction steps, and the marker stays in front and inside the count.
func TestPreInvocationCompactSteps(t *testing.T) {
	f := newAgyFixture(t)
	charter := filepath.Join(f.hub, "projects", f.ws.RepoKey, "CHARTER.md")
	if err := os.WriteFile(charter, []byte("Goal: "+strings.Repeat("charter ", 1500)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.compaction()
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	got := f.callN(0)
	if !strings.HasPrefix(got, groundTruthMarker(f.hub, f.ws)+"\n"+groundTruthPreamble+"\n\n"+afterCompactionSteps) {
		t.Fatalf("want marker, preamble, steps:\n%.1500s", got)
	}
	var seen int
	lines := f.health(&seen)
	if want := fmt.Sprintf("after-compaction steps, %d units injected", utf16Units(got)); len(lines) != 2 || !strings.Contains(lines[0], want) || !strings.Contains(lines[0], "\t"+EventPreInvocation+"\t") {
		t.Errorf("want the budget line, with %q, under this event's name, then the send:\n%s", want, strings.Join(lines, "\n"))
	}
}

func TestPreInvocationRegistersWithNoBlockDue(t *testing.T) {
	f := newAgyFixture(t)
	var seen int
	f.turn(2, turnOpts{})
	f.health(&seen)
	f.dispatch(EventStop, agyPayload("Stop", "conv-1", "conv-1", f.repo, f.path))
	if fleetRowExists(t, f.hub, f.ws.ID) {
		t.Fatal("fixture: the turn's Stop must archive the row")
	}
	f.health(&seen)

	f.record("USER_INPUT", "USER_EXPLICIT", "again")
	if got := f.callN(1); got != "" || fleetRowExists(t, f.hub, f.ws.ID) {
		t.Errorf("a second call must neither send (%d bytes) nor register", len(got))
	}
	if got := f.callN(0); got != "" || !fleetRowExists(t, f.hub, f.ws.ID) {
		t.Errorf("a first call with no block due must send nothing (%d bytes) and register", len(got))
	}
	if lines := f.health(&seen); len(lines) != 0 {
		t.Errorf("nothing sent and nothing to report, but: %q", lines)
	}

	// The same call with a fleet it cannot write reports that, and only that.
	if err := os.RemoveAll(filepath.Join(f.hub, "fleet")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.hub, "fleet"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := f.callN(0); got != "" {
		t.Errorf("sent %d bytes", len(got))
	}
	wantLine(t, "a registration that failed", f.health(&seen), EventPreInvocation, "ok=false", "fleet refresh")
}

// TestPreInvocationFailedBuildIsRetried: a log Director cannot read sends nothing,
// says so under this event's name, and the next call tries again.
func TestPreInvocationFailedBuildIsRetried(t *testing.T) {
	f := newAgyFixture(t)
	log := filepath.Join(f.hub, "projects", f.ws.RepoKey, "log.ndjson")
	if err := os.Mkdir(log, 0o755); err != nil {
		t.Fatal(err)
	}
	var seen int
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	if got := f.callN(0); got != "" {
		t.Errorf("sent %d bytes", len(got))
	}
	wantLine(t, "a send that failed", f.health(&seen), EventPreInvocation, "ok=false", "build ground truth")
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	if f.callN(1) == "" {
		t.Error("the retry must send")
	}
}

func TestPreInvocationUnreadableTranscript(t *testing.T) {
	f := newAgyFixture(t)
	f.path = filepath.Join(t.TempDir(), "gone.jsonl")
	var seen int
	for n := range 2 {
		if f.callN(n) == "" {
			t.Errorf("call %d must send: an unreadable transcript counts as holding no block", n)
		}
		lines := f.health(&seen)
		if len(lines) != 2 || !strings.Contains(lines[0], "read transcript") || !strings.Contains(lines[1], "injected") {
			t.Errorf("call %d: want the read error beside the send: %q", n, lines)
		}
	}
	if got := f.callN(2); got != "" || len(f.health(&seen)) != 0 {
		t.Errorf("a third call must be silent, sent %d bytes", len(got))
	}
	if got := f.call(nil); got != "" {
		t.Errorf("with no number either, nothing is sent, got %d bytes", len(got))
	}
	wantLine(t, "no number and no transcript", f.health(&seen), EventPreInvocation, "ok=false", "no invocationNum", "read transcript")
}

// TestPreInvocationWithoutItsNumber: such a call does nothing that belongs to a
// turn's first call, and each one says so.
func TestPreInvocationWithoutItsNumber(t *testing.T) {
	f := newAgyFixture(t)
	var seen int
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	for range 2 {
		if got := f.call(nil); got != "" {
			t.Errorf("sent %d bytes", len(got))
		}
		wantLine(t, "no number", f.health(&seen), EventPreInvocation, "ok=false", "session=conv-1", "no invocationNum")
	}
	if fleetRowExists(t, f.hub, f.ws.ID) {
		t.Error("it must not register the session")
	}
	f.compaction()
	f.record("PLANNER_RESPONSE", "MODEL", "")
	if f.call(nil) == "" {
		t.Error("a compaction inside the turn must still be answered")
	}

	f.health(&seen)
	f.repo = t.TempDir()
	f.call(nil)
	wantLine(t, "no number, outside git", f.health(&seen), EventPreInvocation, "no invocationNum")

	if got := f.dispatch(EventPreInvocation, agyPayload("PreInvocation", "conv-1", "child", f.repo, f.path)); got != "" {
		t.Errorf("a subagent wrote %q", got)
	}
	if lines := f.health(&seen); len(lines) != 0 {
		t.Errorf("a subagent with no number stays silent: %q", lines)
	}
}

func TestPreInvocationOutsideGitThenInside(t *testing.T) {
	f := newAgyFixture(t)
	f.repo = t.TempDir()
	var seen int
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	for n := range 3 {
		if got := f.callN(n); got != "" {
			t.Errorf("call %d sent %d bytes outside a git repo", n, len(got))
		}
	}
	wantLine(t, "one turn outside git", f.health(&seen), EventPreInvocation, "ok=false", "resolve workstream")

	gitIn(t, f.repo, "init", "-q")
	gitIn(t, f.repo, "-c", "user.name=tester", "-c", "user.email=t@e.st", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "init")
	f.record("USER_INPUT", "USER_EXPLICIT", "now")
	got := f.callN(0)
	if !strings.Contains(got, "no charter yet") || strings.Contains(got, "## Director protocol") {
		t.Errorf("a repo with no Director project gets the preamble, an empty charter and an empty digest:\n%.600s", got)
	}
}

// TestPreInvocationSaysOnceThatTheUserHasToChoose: where the stored repo key cannot be
// explained, the session is told so as it would get the block: at its start, and again
// after a compaction, but not on every turn.
func TestPreInvocationSaysOnceThatTheUserHasToChoose(t *testing.T) {
	f := newAgyFixture(t)
	unsettle(t, f.repo)
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	got := f.callN(0)
	if !strings.HasPrefix(got, markerLead) || !strings.HasSuffix(got, "\n"+unsettledText) {
		t.Fatalf("the first call sent %q", got)
	}
	f.block(got)
	f.record("PLANNER_RESPONSE", "MODEL", "done")
	f.record("USER_INPUT", "USER_EXPLICIT", "and now")
	for n := range 3 {
		if got := f.callN(n); got != "" {
			t.Errorf("a later turn, call %d, sent %q", n, got)
		}
	}
	// Inside that turn too.
	f.compaction()
	f.record("PLANNER_RESPONSE", "MODEL", "")
	if got := f.callN(3); !strings.HasSuffix(got, unsettledText) {
		t.Errorf("after a compaction inside a turn the call sent %q", got)
	} else {
		f.block(got)
	}
	f.record("PLANNER_RESPONSE", "MODEL", "done")
	f.slashCompact(false)
	f.record("USER_INPUT", "USER_EXPLICIT", "go on")
	if got := f.callN(0); !strings.HasSuffix(got, unsettledText) {
		t.Errorf("after a compaction the call sent %q", got)
	}
}

// TestPreInvocationSubagent: a subagent gets no block and leaves nothing but one
// mute line per turn.
func TestPreInvocationSubagent(t *testing.T) {
	f := newAgyFixture(t)
	var seen int
	for turn := range 2 {
		for n := range 4 {
			payload := agyPayload("PreInvocation", "conv-1", "child", f.repo, f.path, fmt.Sprintf(`"invocationNum":%d`, n))
			if got := f.dispatch(EventPreInvocation, payload); got != "" {
				t.Errorf("turn %d call %d wrote %.80q", turn, n, got)
			}
		}
		wantLine(t, "a subagent's turn", f.health(&seen), EventPreInvocation, "ok=true", MutedPrefix+"subagent")
	}
	if fleetRowExists(t, f.hub, f.ws.ID) {
		t.Error("a subagent's model calls must not register a row")
	}
}

// TestAntigravityPostToolUseStaysSilent: agy discards an answer it does not know, and
// neither nudge has a form it takes, so the event refreshes the row and says
// nothing with both nudges asked for.
func TestAntigravityPostToolUseStaysSilent(t *testing.T) {
	f := newAgyFixture(t)
	t.Setenv("DIRECTOR_FLUSH_NUDGE_EVERY", "1")
	t.Setenv("DIRECTOR_HANDOFF_NUDGE_TOKENS", "1000")
	loud := newMuteFixture(t).transcript
	before := hubSnapshot(t, f.hub)
	payload := agyPayload("PostToolUse", "conv-1", "conv-1", f.repo, loud, `"toolCall":{"id":"t1","name":"run_command","args":{}}`)
	if got := f.dispatch(EventPostToolUse, payload); got != "" {
		t.Errorf("wrote %q", got)
	}
	if !fleetRowExists(t, f.hub, f.ws.ID) {
		t.Error("the call must refresh the row")
	}
	for _, path := range changedFiles(before, hubSnapshot(t, f.hub)) {
		if strings.Contains(path, "health") && !strings.Contains(path, "hook.log") {
			t.Errorf("a nudge left a file of its own: %s", path)
		}
	}

	// Control: the same call on Claude Code nudges.
	t.Setenv(hookAgentEnv, "")
	if got := f.dispatch(EventPostToolUse, toolJSON("conv-1", f.repo, loud)); got == "" {
		t.Error("control: Claude Code must be nudged by this fixture, or the test proves nothing")
	}
}

// TestStopAntigravitySkipsEmitGuard: the guard reads Claude Code's transcript format
// only. The fixture is one that blocks there.
func TestStopAntigravitySkipsEmitGuard(t *testing.T) {
	f := newAgyFixture(t)
	loud := writeTranscript(t, assistantLine("I've decided to use NDJSON for the log. The plan is to ship it next."))
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	f.callN(0)
	if !fleetRowExists(t, f.hub, f.ws.ID) {
		t.Fatal("fixture: expected a live row before the stop")
	}
	if got := f.dispatch(EventStop, agyPayload("Stop", "conv-1", "conv-1", f.repo, loud, `"continuationActive":false`)); got != "" {
		t.Errorf("wrote %q", got)
	}
	if fleetRowExists(t, f.hub, f.ws.ID) {
		t.Error("the end of the turn must archive the row")
	}
	if got := readHealth(t, f.hub); !strings.Contains(got, "antigravity flavor — emit-guard skipped") {
		t.Errorf("the skip must be logged:\n%s", got)
	}

	t.Setenv(hookAgentEnv, "")
	if got := f.dispatch(EventStop, stopInput(f.repo, loud, false)); !strings.Contains(got, `"decision":"block"`) {
		t.Errorf("control: the fixture must block on Claude Code: %q", got)
	}
}

// TestAntigravityRelativeHub: agy runs a hook in the plugin's folder, so a relative
// DIRECTOR_HUB has to be taken from the session's directory, where the commands the
// session runs take it. Nothing may land where the hook happens to run.
func TestAntigravityRelativeHub(t *testing.T) {
	f := newAgyFixture(t)
	f.hub = filepath.Join(f.repo, "hub")
	adoptRepo(t, f.hub, f.ws.RepoKey)
	plugin := t.TempDir()
	t.Chdir(plugin)
	abs := f.hub
	f.hub = "hub"
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	if got := f.callN(0); !strings.Contains(got, "## Director protocol") {
		t.Errorf("the block does not come from the session's hub:\n%.400s", got)
	}
	f.dispatch(EventPostToolUse, agyPayload("PostToolUse", "conv-1", "conv-1", f.repo, f.path))
	f.dispatch(EventStop, "{not json")
	f.dispatch(EventStop, "{}")
	if entries, err := os.ReadDir(plugin); err != nil || len(entries) != 0 {
		t.Errorf("the hooks wrote %v where they ran (%v)", entries, err)
	}
	if !fleetRowExists(t, abs, f.ws.ID) || readHealth(t, abs) == "" {
		t.Error("the row and the health log belong in the session's hub")
	}
}

// TestAntigravityDisabled: DIRECTOR_DISABLE keeps every event out, as elsewhere.
func TestAntigravityDisabled(t *testing.T) {
	f := newAgyFixture(t)
	t.Setenv(EnvDisable, "1")
	before := hubSnapshot(t, f.hub)
	f.record("USER_INPUT", "USER_EXPLICIT", "go")
	if got := f.callN(0); got != "" {
		t.Errorf("sent %d bytes", len(got))
	}
	if after := hubSnapshot(t, f.hub); !maps.Equal(before, after) {
		t.Errorf("a disabled hook changed the hub: %v", changedFiles(before, after))
	}
}
