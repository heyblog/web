package siteaudit

import "testing"

func TestMergeRequestedSnapshotMovesClassificationWithTags(t *testing.T) {
	base := Snapshot{TagCascadeID: "old", Tags: []TagSnapshot{{ID: "old-secondary", Role: "SECONDARY", Level: 2}}}
	proposed := Snapshot{TagCascadeID: "new", Classification: &CascadeSnapshot{ID: "new"}, Tags: []TagSnapshot{{ID: "new-secondary", Role: "SECONDARY", Level: 2}}}
	merged, conflicts := MergeRequestedSnapshot(base, proposed, base)
	if len(conflicts) != 0 || merged.TagCascadeID != "new" || merged.Classification == nil || merged.Classification.ID != "new" {
		t.Fatalf("classification was not merged with tags: %#v", merged)
	}
}

func TestAIOperationMergePreservesConcurrentAnnotations(t *testing.T) {
	t.Parallel()
	flagged := Snapshot{IsAIOperated: boolPointer(true)}
	unflagged := Snapshot{IsAIOperated: boolPointer(false)}
	for _, base := range []Snapshot{{}, unflagged} {
		proposed := base
		proposed.Name = "New title"
		merged, conflicts := MergeRequestedSnapshot(base, proposed, flagged)
		if !merged.aiOperated() || merged.Name != proposed.Name || len(conflicts) != 0 {
			t.Fatal("unrelated submission overwrote a concurrent annotation")
		}
		diff := BuildDiffViews(base, proposed, flagged, nil)
		assertDiffFields(t, diff.Requested, []string{"name"})
		assertDiffFields(t, diff.Drift, []string{"is_ai_operated"})
		assertDiffFields(t, diff.Conflicts, nil)
	}
	merged, conflicts := MergeRequestedSnapshot(flagged, unflagged, flagged)
	if merged.aiOperated() || len(conflicts) != 0 {
		t.Fatal("explicit removal of the AI flag was ignored")
	}
	diff := BuildDiffViews(flagged, unflagged, flagged, &flagged)
	assertDiffFields(t, diff.Requested, []string{"is_ai_operated"})
	assertDiffFields(t, diff.ReviewerCorrection, []string{"is_ai_operated"})
}
