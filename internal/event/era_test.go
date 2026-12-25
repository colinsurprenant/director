package event

import (
	"strings"
	"testing"
)

// TestEra pins the era of every schema_version: absent (0) and 1 are era 1, 2
// is era 2, and anything newer is EraNewer. A negative value (a hand-edited
// log) is not newer.
func TestEra(t *testing.T) {
	tests := []struct {
		version int
		want    int
	}{
		{-1, 1}, {0, 1}, {1, 1}, {2, 2}, {3, EraNewer}, {4, EraNewer}, {99, EraNewer},
	}
	for _, tt := range tests {
		if got := Era(Event{SchemaVersion: tt.version}); got != tt.want {
			t.Errorf("Era(schema_version %d) = %d, want %d", tt.version, got, tt.want)
		}
	}
}

// TestEraOfAnAbsentField checks the decode path the constants rest on: a line
// with no schema_version field decodes to 0 and reads as era 1.
func TestEraOfAnAbsentField(t *testing.T) {
	e, err := Unmarshal([]byte(`{"id":"01JZ0000000000000000000000","type":"note","workstream":"w"}`))
	if err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if e.SchemaVersion != 0 || Era(e) != 1 {
		t.Errorf("absent schema_version: version %d era %d, want 0 and 1", e.SchemaVersion, Era(e))
	}
}

// TestWriterStampIsSchemaV2 pins the cutover: the writer stamps schema 2, so a
// handoff retires exactly what it names. The constant alone is not enough (the
// stamp must reach the stored line), so it also reads back one event of each
// writer path, Emit and Resolve, from the log, and checks the era the fold would
// give it. Version 1 stays readable: its era is 1 and Validate still accepts it
// (TestValidateSchemaEraF13).
func TestWriterStampIsSchemaV2(t *testing.T) {
	if SchemaV1 != 1 || SchemaV2 != 2 {
		t.Fatalf("SchemaV1 = %d and SchemaV2 = %d, want 1 and 2", SchemaV1, SchemaV2)
	}
	if SchemaVersion != SchemaV2 {
		t.Fatalf("SchemaVersion = %d, want SchemaV2", SchemaVersion)
	}

	store := NewStore(t.TempDir(), "stamp-repo")
	item, err := Emit(store, "stamp", EmitParams{Type: KindOpenItem, Area: "x", Risk: RiskLow, Body: "loop"})
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if _, _, err := Resolve(store, "stamp", item.ID, ResolveParams{Reason: "shipped"}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	stored, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("log holds %d events, want 2", len(stored))
	}
	for _, e := range stored {
		if e.SchemaVersion != SchemaV2 || Era(e) != 2 {
			t.Errorf("stored %s %s: schema_version %d era %d, want 2 and 2", e.Type, e.ID, e.SchemaVersion, Era(e))
		}
	}
}

// TestValidateSchemaEraF13 is fixture F13: Validate accepts versions 1 and 2 and
// refuses 0 and 3; a schema-2 workstream must be one token of letters, digits,
// '.', '_' and '-', and not '.' or '..'; there is no length bound; schema 1 is
// not charset-checked.
func TestValidateSchemaEraF13(t *testing.T) {
	tests := []struct {
		name    string
		version int
		ws      string
		wantErr bool
	}{
		{"v1 accepted", SchemaV1, "director-main-7f3a2b", false},
		{"v2 accepted", SchemaV2, "director-main-7f3a2b", false},
		{"version 0 refused", 0, "w", true},
		{"version 3 refused", 3, "w", true},
		{"v2 dot refused", SchemaV2, ".", true},
		{"v2 dotdot refused", SchemaV2, "..", true},
		{"v2 space refused", SchemaV2, "a b", true},
		{"v2 slash refused", SchemaV2, "a/b", true},
		{"v2 newline refused", SchemaV2, "a\nb", true},
		{"v2 non-ASCII refused", SchemaV2, "café", true},
		{"v2 dotted name accepted", SchemaV2, "a.b_c-d", false},
		{"v2 dot-prefixed name accepted", SchemaV2, ".hidden", false},
		{"v2 three dots accepted", SchemaV2, "...", false},
		{"v2 200-character name accepted", SchemaV2, strings.Repeat("a", 200), false},
		{"v2 empty refused", SchemaV2, "", true},
		{"v1 dot not charset-checked", SchemaV1, ".", false},
		{"v1 space not charset-checked", SchemaV1, "a b", false},
		{"v1 slash not charset-checked", SchemaV1, "a/b", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := base(t)
			e.SchemaVersion = tt.version
			e.Workstream = tt.ws
			err := e.Validate()
			if tt.wantErr && err == nil {
				t.Fatalf("Validate() = nil, want an error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

// TestValidateSchemaVersionMessage names the versions it accepts, so an old
// writer reading the refusal learns what is allowed.
func TestValidateSchemaVersionMessage(t *testing.T) {
	e := base(t)
	e.SchemaVersion = 3
	err := e.Validate()
	if err == nil || !strings.Contains(err.Error(), "schema_version 3") || !strings.Contains(err.Error(), "1 or 2") {
		t.Fatalf("Validate() = %v, want an error naming schema_version 3 and the accepted 1 or 2", err)
	}
}
