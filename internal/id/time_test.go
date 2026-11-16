package id

import (
	"testing"
	"time"
)

func TestTimeRoundTrip(t *testing.T) {
	before := time.Now().Add(-time.Second)
	s, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	got, err := Time(s)
	if err != nil {
		t.Fatalf("Time(%q): %v", s, err)
	}
	if got.Before(before) || got.After(time.Now().Add(time.Second)) {
		t.Fatalf("Time(%q) = %v, want about now", s, got)
	}
	if got.Location() != time.UTC {
		t.Fatalf("Time(%q) location = %v, want UTC", s, got.Location())
	}
}

// TestTimeKnownValue pins the decode against fixed ids. The first prefix,
// 01ARZ3NDEK, decodes to 1469922850259 ms by hand (Crockford base32, most
// significant character first), independent of the ulid library.
func TestTimeKnownValue(t *testing.T) {
	got, err := Time("01ARZ3NDEKTSV4RRFFQ69G5FAV")
	if err != nil {
		t.Fatalf("Time: %v", err)
	}
	if want := time.UnixMilli(1469922850259).UTC(); !got.Equal(want) {
		t.Fatalf("Time = %v, want %v", got, want)
	}
	if got, err := Time("00000000000000000000000000"); err != nil || !got.Equal(time.UnixMilli(0)) {
		t.Fatalf("Time(zero id) = %v, %v, want the epoch", got, err)
	}
}

// TestTimeLowercaseAndInvalid: like Parse, Time is case-insensitive and refuses
// anything that is not a ULID (including ids the fold tests mint synthetically).
func TestTimeLowercaseAndInvalid(t *testing.T) {
	if _, err := Time("01arz3ndektsv4rrffq69g5fav"); err != nil {
		t.Errorf("Time(lowercase) = %v, want nil", err)
	}
	for _, s := range []string{
		"",
		"not-a-ulid",
		"0000000000000000000000000!",
		"8ZZZZZZZZZZZZZZZZZZZZZZZZZ",
		"01K00000000000000000000001U", // 27 characters
	} {
		if got, err := Time(s); err == nil {
			t.Errorf("Time(%q) = %v, nil error, want an error", s, got)
		}
	}
}

// TestNewAtCarriesTheChosenInstant: the id decodes back to the millisecond it
// was minted for, parses strictly, and ids for one instant still sort in minting
// order (the monotonic source is shared with New).
func TestNewAtCarriesTheChosenInstant(t *testing.T) {
	at := time.Date(2026, 10, 1, 12, 30, 45, 123_000_000, time.UTC)
	a, err := NewAt(at)
	if err != nil {
		t.Fatalf("NewAt: %v", err)
	}
	b, err := NewAt(at)
	if err != nil {
		t.Fatalf("NewAt: %v", err)
	}
	if _, err := Parse(a); err != nil {
		t.Fatalf("NewAt id %q does not parse: %v", a, err)
	}
	if got, err := Time(a); err != nil || !got.Equal(at) {
		t.Fatalf("Time(%q) = %v, %v, want %v", a, got, err, at)
	}
	if a >= b {
		t.Fatalf("ids for one instant must sort in minting order: %q then %q", a, b)
	}
	// An instant either side of another keeps the time order in the id order.
	earlier, _ := NewAt(at.Add(-40 * 24 * time.Hour))
	later, _ := NewAt(at.Add(24 * time.Hour))
	if !(earlier < a && a < later) {
		t.Fatalf("id order must follow instant order: %q %q %q", earlier, a, later)
	}
}

func TestNewAtRejectsAnInstantOutsideTheRange(t *testing.T) {
	for _, at := range []time.Time{
		time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(12000, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		if got, err := NewAt(at); err == nil {
			t.Errorf("NewAt(%v) = %q, nil error, want an error", at, got)
		}
	}
}
