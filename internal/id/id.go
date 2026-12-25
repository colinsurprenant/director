// Package id mints and validates ULIDs — the total-ordering key stamped on
// every event and fleet row. It is a deliberately thin seam over
// github.com/oklog/ulid/v2 so the rest of Director never imports that library
// directly and it stays swappable (plan Task 0.1; §8 build-time-dep policy).
package id

import (
	cryptorand "crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"
)

// Each director subcommand is a short-lived process minting exactly one id, so
// cross-process same-millisecond ordering is best-effort and ambiguous
// cross-machine order is escalated to the human, never silently chosen (§10).
// Within a single process the monotonic source keeps successive ids strictly
// increasing, which is what makes the renderer's ULID sort stable. The mutex
// guards it because MonotonicEntropy is not safe for concurrent use.
var (
	mu      sync.Mutex
	entropy = ulid.Monotonic(cryptorand.Reader, 0)
)

// New mints a new ULID and returns its canonical 26-character string form.
func New() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	u, err := ulid.New(ulid.Now(), entropy)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// NewAt mints a ULID whose timestamp is t, for a caller that needs an id of a
// chosen age: a fixture, or a test of an age rule. The entropy is the same
// monotonic source New draws from, so ids minted for one instant still sort in
// minting order. A t before 1970 or beyond the ULID range (year 10889) is an
// error. Production code mints with New; nothing in the binary has a reason to
// back-date an id.
func NewAt(t time.Time) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	u, err := ulid.New(ulid.Timestamp(t), entropy)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// Parse validates s as a ULID and returns its canonical string form. It is
// strict on purpose: the lenient ulid.Parse silently accepts invalid Crockford
// characters and decodes garbage, which would let a typo'd or invented ref pass
// validation and make the fold close the wrong open-item (§15.6). ParseStrict
// rejects bad characters. Crockford decoding is case-insensitive, so a
// lowercase id still round-trips to its canonical uppercase form.
func Parse(s string) (string, error) {
	u, err := ulid.ParseStrict(s)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// Time returns the instant a ULID was minted, from its 48-bit millisecond
// prefix, in UTC. It is strict like Parse and returns an error for a string that is not
// a ULID. Reads never validate ids, so a caller states what it does with the
// error: the ones that show an age or pick a window start skip the id.
func Time(s string) (time.Time, error) {
	u, err := ulid.ParseStrict(s)
	if err != nil {
		return time.Time{}, err
	}
	return ulid.Time(u.Time()).UTC(), nil
}

// MinPrefix is the shortest ULID prefix ParsePrefix accepts.
const MinPrefix = 6

// ParsePrefix validates s as the beginning of a ULID, shorter than a whole one,
// and returns it in canonical upper case. It is for lookups a person or a
// session can see the answer of. An id that is about to be written goes through
// Parse: a prefix that matches the wrong event there would retire it.
func ParsePrefix(s string) (string, error) {
	if len(s) < MinPrefix || len(s) >= ulid.EncodedSize {
		return "", fmt.Errorf("a ULID prefix is %d to %d characters", MinPrefix, ulid.EncodedSize-1)
	}
	for _, r := range s {
		// ASCII first: a few other letters upper-case into the alphabet (ſ to S).
		if r > unicode.MaxASCII || !strings.ContainsRune(ulid.Encoding, unicode.ToUpper(r)) {
			return "", fmt.Errorf("%q is not a ULID character", r)
		}
	}
	// 26 characters of 5 bits are 130 for a 128-bit id, so the first is 0 to 7.
	if s[0] > '7' {
		return "", fmt.Errorf("no ULID starts with %q", s[0])
	}
	return strings.ToUpper(s), nil
}
