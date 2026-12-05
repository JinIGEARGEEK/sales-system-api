package models

import (
	"reflect"
	"testing"
)

func TestProject_CompletionFiles(t *testing.T) {
	var p Project
	p.SetCompletionFiles(CompletionFiles{{URL: "/uploads/a.pdf", Name: "a.pdf"}, {URL: "/uploads/b.pdf", Name: "b.pdf"}})
	if p.CompletionFileURL == nil || *p.CompletionFileURL != "/uploads/a.pdf" || *p.CompletionFileName != "a.pdf" {
		t.Fatalf("legacy fields should mirror the first file, got %v / %v", p.CompletionFileURL, p.CompletionFileName)
	}
	if got := p.CompletionFileURLs(); !reflect.DeepEqual(got, []string{"/uploads/a.pdf", "/uploads/b.pdf"}) {
		t.Fatalf("CompletionFileURLs = %v", got)
	}
	if name, ok := p.EvidenceFileName("/uploads/b.pdf"); !ok || name != "b.pdf" {
		t.Fatalf("EvidenceFileName(b) = %q, %v", name, ok)
	}
	if _, ok := p.EvidenceFileName("/uploads/other.pdf"); ok {
		t.Fatal("a URL the project doesn't hold must not match")
	}

	p.SetCompletionFiles(nil)
	if p.CompletionFileURL != nil || p.CompletionFileName != nil {
		t.Fatal("an empty list clears the legacy fields")
	}

	// A row from before the list: only the legacy column is set.
	legacyURL, legacyName := "/uploads/old.pdf", "old.pdf"
	legacy := Project{CompletionFileURL: &legacyURL, CompletionFileName: &legacyName}
	if got := legacy.CompletionFileURLs(); !reflect.DeepEqual(got, []string{legacyURL}) {
		t.Fatalf("legacy CompletionFileURLs = %v", got)
	}
	if name, ok := legacy.EvidenceFileName(legacyURL); !ok || name != legacyName {
		t.Fatalf("legacy EvidenceFileName = %q, %v", name, ok)
	}
}
