package rulescontract

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const regenerate = "go run ./cmd/rules-contract > contracts/rules.json"

// The committed contracts/rules.json must match the code, so the frontend
// tests its mirrored rules against the real ones.
func TestCommittedContractIsCurrent(t *testing.T) {
	want, err := JSON()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", "..", "contracts", "rules.json"))
	if err != nil {
		t.Fatalf("read contracts/rules.json: %v (create it from the repo root with `%s`)", err, regenerate)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("contracts/rules.json is out of date with the code: regenerate it from the repo root with `%s` and commit it", regenerate)
	}
}

func TestContractShape(t *testing.T) {
	out, err := JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if string(doc["version"]) != "1" {
		t.Fatalf("version = %s", doc["version"])
	}
	r := Build()
	if len(r.LeadScoring.Bands.Stages) != 5 || len(r.LeadScoring.Bands.Grades) != 4 {
		t.Fatalf("bands = %+v", r.LeadScoring.Bands)
	}
	if len(r.LeadDisqualifyReasons) == 0 || r.LeadDisqualifyReasons[0] != "no_budget" || r.LeadDisqualifyReasons[len(r.LeadDisqualifyReasons)-1] != "other" {
		t.Fatalf("lead_disqualify_reasons = %v", r.LeadDisqualifyReasons)
	}
	if r.Quotes.Transitions["rejected"] == nil {
		t.Fatal("a terminal status must list [] (not null)")
	}
	sum := 0
	for _, w := range r.LeadScoring.Defaults.Weights {
		sum += w
	}
	if sum != 100 {
		t.Fatalf("default weights sum to %d", sum)
	}
}
