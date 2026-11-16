package testenv

import (
	"os"
	"reflect"
	"testing"
)

func TestClearUnsetsExactlyTheSixVariables(t *testing.T) {
	want := []string{
		"DIRECTOR_DISABLE",
		"CLAUDE_CODE_SESSION_ATTENDED",
		"CLAUDE_CODE_ENTRYPOINT",
		"CLAUDE_CODE_SESSION_ID",
		"CODEX_THREAD_ID",
		"OPENCODE_SESSION_ID",
	}
	if got := Vars(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Vars() = %v, want %v", got, want)
	}
	// t.Setenv restores each variable when the test ends, so Clear cannot leak
	// into a sibling test.
	for _, v := range want {
		t.Setenv(v, "1")
	}
	t.Setenv("DIRECTOR_HUB", "kept")
	Clear()
	for _, v := range want {
		if val, ok := os.LookupEnv(v); ok {
			t.Errorf("%s is still set to %q after Clear", v, val)
		}
	}
	if os.Getenv("DIRECTOR_HUB") != "kept" {
		t.Errorf("Clear touched a variable outside its list")
	}
}
