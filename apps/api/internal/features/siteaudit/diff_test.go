package siteaudit

import (
	"strings"
	"testing"
)

func TestBuildDiffViewsSeparatesRequestDriftAndReviewerCorrection(t *testing.T) {
	t.Parallel()

	base := Snapshot{Name: "Old", Summary: "Base"}
	proposed := Snapshot{Name: "Requested", Summary: "Base"}
	current := Snapshot{Name: "Old", Summary: "Changed elsewhere"}
	final := Snapshot{Name: "Reviewed", Summary: "Changed elsewhere"}

	views := BuildDiffViews(base, proposed, current, &final)

	assertDiffFields(t, views.Requested, []string{"name"})
	assertDiffFields(t, views.Drift, []string{"summary"})
	assertDiffFields(t, views.ReviewerCorrection, []string{"name", "summary"})
	if len(views.Conflicts) != 0 {
		t.Fatalf("conflicts = %#v, want none", views.Conflicts)
	}
}

func TestBuildDiffViewsMarksConcurrentChangeToRequestedFieldAsConflict(t *testing.T) {
	t.Parallel()

	base := Snapshot{Name: "Old"}
	proposed := Snapshot{Name: "Requested"}
	current := Snapshot{Name: "Changed elsewhere"}

	final := Snapshot{Name: "Resolved"}
	views := BuildDiffViews(base, proposed, current, &final)

	assertDiffFields(t, views.Conflicts, []string{"name"})
}

func TestBuildDiffViewsOmitsReviewerCorrectionWhenFinalSnapshotIsAbsent(t *testing.T) {
	t.Parallel()

	base := Snapshot{Name: "Old"}
	proposed := Snapshot{Name: "Requested"}

	views := BuildDiffViews(base, proposed, base, nil)

	assertDiffFields(t, views.ReviewerCorrection, nil)
}

func TestBuildDiffViewsIncludesProgramDependencies(t *testing.T) {
	t.Parallel()

	base := Snapshot{ProgramDependencies: []ComponentSnapshot{{ID: "astro", Name: "Astro", Role: "FRAMEWORK"}}}
	proposed := Snapshot{ProgramDependencies: []ComponentSnapshot{{ID: "go", Name: "Go", Role: "LANGUAGE"}}}

	views := BuildDiffViews(base, proposed, base, nil)

	assertDiffFields(t, views.Requested, []string{"program_dependencies"})
}

func TestBuildDiffViewsExcludesWarningAssignments(t *testing.T) {
	t.Parallel()

	base := Snapshot{Tags: []TagSnapshot{{ID: "warning", Name: "访问较慢", Role: "WARNING"}}}
	views := BuildDiffViews(base, Snapshot{}, base, nil)

	assertDiffFields(t, views.Requested, nil)
}

func TestBuildDiffViewsKeepsMultipleCustomDependenciesDistinct(t *testing.T) {
	t.Parallel()

	base := Snapshot{}
	proposed := Snapshot{ProgramDependencies: []ComponentSnapshot{
		{SuggestedName: "Astro", Role: "FRAMEWORK"},
		{SuggestedName: "Svelte", Role: "FRAMEWORK"},
	}}

	views := BuildDiffViews(base, proposed, base, nil)

	if len(views.Requested) != 1 || len(views.Requested[0].Added) != 2 {
		t.Fatalf("custom dependency additions = %#v, want two distinct entries", views.Requested)
	}
}

func assertDiffFields(t *testing.T, items []DiffItem, want []string) {
	t.Helper()
	if len(items) != len(want) {
		t.Fatalf("diff count = %d, want %d: %#v", len(items), len(want), items)
	}
	for index, field := range want {
		if items[index].Field != field {
			t.Errorf("diff[%d].Field = %q, want %q", index, items[index].Field, field)
		}
	}
}

func TestUnnamedAuditReferencesRemainDistinctWithoutDisplayingIDs(t *testing.T) {
	t.Parallel()
	snapshot := func(id string) Snapshot {
		return Snapshot{
			Tags:                []TagSnapshot{{ID: id, Role: "TERTIARY"}},
			ProgramDependencies: []ComponentSnapshot{{ID: id, Role: "FRAMEWORK"}},
		}
	}
	views := BuildDiffViews(Snapshot{}, snapshot("requested-id"), snapshot("other-id"), nil)
	assertDiffFields(t, views.Conflicts, []string{"tags", "program_dependencies"})
	for _, item := range views.Requested {
		if len(item.Added) != 1 || strings.Contains(item.Added[0], "requested-id") {
			t.Fatalf("unexpected reference label: %#v", item.Added)
		}
	}
}
