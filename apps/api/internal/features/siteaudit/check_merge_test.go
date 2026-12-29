package siteaudit

import (
	"slices"
	"testing"

	"heyblog-api/internal/domain/site"
)

func TestCheckProfileConflicts(t *testing.T) {
	a := checkProfile{URL: "https://a.example/old/", Name: "Source", Summary: "Summary", Category: "a", Classification: "BLOG"}
	b := checkProfile{URL: "https://b.example/registered/", Name: "Target", Category: "b", Classification: "BLOG"}
	a.Feeds = []AnnotationFeed{{FeedInput: FeedInput{Name: "RSS", URL: a.URL + "feed", IsDefault: true}, IsEnabled: true}}
	b.Feeds = []AnnotationFeed{{FeedInput: FeedInput{Name: "Atom", URL: b.URL + "atom", IsDefault: true}, IsEnabled: true}}
	a.Resources = []ResourceInput{{Kind: "LINK_PAGE", URL: a.URL + "friends"}}
	a.Components = []AnnotationComponent{{AnnotationSelection: AnnotationSelection{ID: "one", Role: "SITE_PROGRAM"}}}
	b.Components = []AnnotationComponent{{AnnotationSelection: AnnotationSelection{ID: "two", Role: "SITE_PROGRAM"}}}
	p := checkPreview{Source: a, Target: b}
	address, err := site.NormalizeAddress("https://b.example/new/")
	if err != nil {
		t.Fatal(err)
	}
	p.merge(address, map[string]string{"name": "source", "category": "target", "url": "source", "feeds": "source", "components": "target"})
	for _, name := range []string{"url", "name", "feeds", "components", "category"} {
		if !slices.Contains(p.Conflicts, name) {
			t.Errorf("missing conflict %s", name)
		}
	}
	if p.Merged.Name != a.Name || p.Merged.Category != b.Category || p.Merged.Summary != a.Summary || p.Merged.Feeds[0].URL != "https://b.example/new/feed" || p.Merged.Resources[0].URL != "https://b.example/new/friends" || p.Merged.Components[0].ID != "two" {
		t.Fatalf("incorrect profile %+v", p.Merged)
	}
	if a.Feeds[0].URL != a.URL+"feed" {
		t.Fatal("source changed during preview")
	}
}

func TestMoveLocationsPreservesUnrelatedPaths(t *testing.T) {
	to, err := site.NormalizeAddress("https://a.example/new/")
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"http://a.example/old/rss?channel=1", "https://a.example/new/rss?channel=1"},
		{"http://a.example/older/rss", "https://a.example/older/rss"},
		{"https://cdn.example/old/rss", "https://cdn.example/old/rss"},
	} {
		from, _ := site.NormalizeAddress("http://a.example/old/")
		if got, ok := checkLocation(pair[0], from, to); !ok || got != pair[1] {
			t.Errorf("unexpected path %s", got)
		}
	}
	p := checkPreview{Source: checkProfile{URL: "https://a.example/old/", Feeds: []AnnotationFeed{
		{FeedInput: FeedInput{Name: "Blog", URL: "https://a.example/old/rss", IsDefault: true}, IsEnabled: true},
		{FeedInput: FeedInput{Name: "Other", URL: "https://a.example/new/rss"}, IsEnabled: true},
	}}}
	p.moveLocations(to, map[string]string{"feeds": "target"})
	if !slices.Contains(p.Conflicts, "feeds") || !slices.Equal(p.Merged.Feeds, p.Source.Feeds) {
		t.Fatal("cannot retain original paths after collision")
	}
}
