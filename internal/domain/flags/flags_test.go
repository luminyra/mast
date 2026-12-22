package flags

import (
	"testing"
)

func TestParseDiffAndKill(t *testing.T) {
	if err := ValidateEnv("prod"); err != nil {
		t.Fatalf("ValidateEnv(prod) failed: %v", err)
	}
	if err := ValidateEnv("Prod!"); err == nil {
		t.Fatalf("expected invalid env error")
	}

	raw1 := `{"flags":{"new-editor":{"default":"off","rules":[{"id":"ramp","percent":10,"serve":"on"}]}}}`
	doc1, canon1, sha1, err := ParseDocument(raw1)
	if err != nil {
		t.Fatalf("ParseDocument raw1: %v", err)
	}
	if canon1 == "" || len(sha1) != 64 {
		t.Fatalf("unexpected canonical/sha: %q %q", canon1, sha1)
	}

	raw2 := `{"flags":{"new-editor":{"default":"off","rules":[{"id":"ramp","percent":25,"serve":"on"}]},"beta-ui":{"default":"on"}}}`
	doc2, _, _, err := ParseDocument(raw2)
	if err != nil {
		t.Fatalf("ParseDocument raw2: %v", err)
	}

	changes, err := DiffDocuments(doc1, doc2)
	if err != nil {
		t.Fatalf("DiffDocuments: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("expected 2 changes, got %d: %+v", len(changes), changes)
	}
	if changes[0].Key != "beta-ui" || changes[0].Kind != ChangeAdded {
		t.Fatalf("unexpected first change: %+v", changes[0])
	}
	if changes[1].Key != "new-editor" || changes[1].Kind != ChangeUpdated {
		t.Fatalf("unexpected second change: %+v", changes[1])
	}

	killedDoc, _, shaKilled, err := ApplyKill(doc1, "new-editor", true)
	if err != nil {
		t.Fatalf("ApplyKill: %v", err)
	}
	if !killedDoc.Flags["new-editor"].Killed {
		t.Fatalf("expected killed=true")
	}
	if shaKilled == sha1 {
		t.Fatalf("expected sha to change after kill")
	}
	if _, _, _, err := ApplyKill(doc1, "missing", true); err == nil {
		t.Fatalf("expected not found error for missing flag")
	}
}
