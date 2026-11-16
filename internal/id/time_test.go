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
