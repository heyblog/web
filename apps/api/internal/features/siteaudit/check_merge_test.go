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
	if p.Merged.Name != a.Name || p.Merged.Category != b.Category || p.Merged.Summary != a.Summary || p.Merged.Feeds[0].URL != "https://b.example/old/feed" || p.Merged.Resources[0].URL != "https://b.example/old/friends" || p.Merged.Components[0].ID != "two" {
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
		{"http://a.example/old/rss?channel=1", "https://a.example/old/rss?channel=1"},
		{"http://a.example/older/rss", "https://a.example/older/rss"},
		{"https://cdn.example/old/rss", "https://a.example/old/rss"},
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
	if slices.Contains(p.Conflicts, "feeds") || !slices.Equal(p.Merged.Feeds, p.Source.Feeds) {
		t.Fatal("homepage move changed independent resource paths")
	}
}

func TestCheckMergeDefaultsAndManualBlog(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		a := checkProfile{URL: "https://a.example/", Classification: "UNREVIEWED", Category: "default", CategoryName: "其他 / 其他"}
		a.categoryDefault = true
		b := checkProfile{URL: "https://b.example/", Classification: "NON_BLOG", Category: "network", CategoryName: "计算机 / 网络"}
		if reverse {
			a.Category, b.Category = b.Category, a.Category
			a.CategoryName, b.CategoryName = b.CategoryName, a.CategoryName
			a.categoryDefault, b.categoryDefault = b.categoryDefault, a.categoryDefault
		}
		a.ManualBlog, b.ManualBlog = !reverse, reverse
		p := checkPreview{Source: a, Target: b}
		to, _ := site.NormalizeAddress(b.URL)
		p.merge(to, nil)
		if p.Merged.Category != "network" || p.Merged.Classification != "BLOG" || slices.Contains(p.Conflicts, "category") || slices.Contains(p.Conflicts, "classification") {
			t.Fatalf("merge: %+v", p)
		}
	}
}

func TestCheckMergeResourceDomains(t *testing.T) {
	from, _ := site.NormalizeAddress("https://a.example/blog/")
	to, _ := site.NormalizeAddress("https://b.example/new/")
	for _, pair := range [][2]string{
		{"https://a.example/feed", "https://b.example/feed"},
		{"https://a.example/blog/rss", "https://b.example/blog/rss"},
		{"https://b.example/friends", "https://b.example/friends"},
		{"https://cdn.example/feed", "https://b.example/feed"},
		{"http://cdn.example:8080/atom.xml?channel=1", "https://b.example/atom.xml?channel=1"},
		{"https://cdn.example/a%2Fb.xml?q=a%2Fb", "https://b.example/a%2Fb.xml?q=a%2Fb"},
	} {
		if got, ok := checkLocation(pair[0], from, to); !ok || got != pair[1] {
			t.Errorf("%s => %s (%v)", pair[0], got, ok)
		}
	}
}

func TestCheckMergeExternalResourceChoices(t *testing.T) {
	for _, choice := range []string{"source", "target"} {
		a := checkProfile{URL: "https://a.example/", Classification: "BLOG"}
		b := checkProfile{URL: "http://b.example/", Classification: "BLOG"}
		a.Feeds = []AnnotationFeed{{FeedInput: FeedInput{Name: "Source", URL: "https://cdn.example/source.xml", IsDefault: true}, IsEnabled: true}}
		b.Feeds = []AnnotationFeed{{FeedInput: FeedInput{Name: "Target", URL: "http://other.example/target.xml", IsDefault: true}, IsEnabled: true}}
		a.Resources = []ResourceInput{{Kind: "LINK_PAGE", URL: "https://cdn.example/source"}}
		b.Resources = []ResourceInput{{Kind: "LINK_PAGE", URL: "http://other.example/target"}}
		p := checkPreview{Source: a, Target: b}
		to, _ := site.NormalizeAddress("https://b.example/")
		p.merge(to, map[string]string{"url": "source", "feeds": choice, "resources": choice})
		if len(p.Merged.Feeds) != 1 || p.Merged.Feeds[0].URL != "https://b.example/"+choice+".xml" || len(p.Merged.Resources) != 1 || p.Merged.Resources[0].URL != "https://b.example/"+choice {
			t.Fatalf("%s choice retained external origin: %+v", choice, p.Merged)
		}
	}
}

func TestCheckMergeFillsMissingProfile(t *testing.T) {
	for _, sourceHasData := range []bool{false, true} {
		a := checkProfile{URL: "https://a.example/", Classification: "UNREVIEWED"}
		b := checkProfile{URL: "http://b.example/", Classification: "UNREVIEWED"}
		data := &b
		if sourceHasData {
			data = &a
		}
		data.Name, data.Summary = "Blog", "Summary"
		data.Feeds = []AnnotationFeed{{FeedInput: FeedInput{Name: "RSS", URL: data.URL + "feed", IsDefault: true}, IsEnabled: true}}
		data.Resources = []ResourceInput{{Kind: "LINK_PAGE", URL: data.URL + "friends"}}
		p := checkPreview{Source: a, Target: b}
		to, _ := site.NormalizeAddress("https://b.example/")
		p.merge(to, map[string]string{"url": "source"})
		if p.Merged.Name != "Blog" || p.Merged.Summary != "Summary" || len(p.Merged.Feeds) != 1 || p.Merged.Feeds[0].URL != "https://b.example/feed" || len(p.Merged.Resources) != 1 || p.Merged.Resources[0].URL != "https://b.example/friends" {
			t.Fatalf("missing profile or incorrect destination: %+v", p.Merged)
		}
		for _, field := range []string{"name", "summary", "feeds", "resources"} {
			if slices.Contains(p.Conflicts, field) {
				t.Errorf("empty value caused conflict: %s", field)
			}
		}
	}
}

func TestCheckMergeTargetResourcesFollowSelectedScheme(t *testing.T) {
	a := checkProfile{URL: "https://a.example/", Classification: "BLOG"}
	b := checkProfile{URL: "http://b.example/old/", Classification: "BLOG"}
	a.Feeds = []AnnotationFeed{{FeedInput: FeedInput{Name: "Source", URL: a.URL + "rss", IsDefault: true}, IsEnabled: true}}
	b.Feeds = []AnnotationFeed{{FeedInput: FeedInput{Name: "Target", URL: b.URL + "feed", IsDefault: true}, IsEnabled: true}}
	a.Resources = []ResourceInput{{Kind: "LINK_PAGE", URL: a.URL + "links"}}
	b.Resources = []ResourceInput{{Kind: "LINK_PAGE", URL: b.URL + "friends"}}
	p := checkPreview{Source: a, Target: b}
	to, _ := site.NormalizeAddress("https://b.example/new/")
	p.merge(to, map[string]string{"url": "source", "feeds": "target", "resources": "target"})
	if !slices.Contains(p.Conflicts, "feeds") || !slices.Contains(p.Conflicts, "resources") {
		t.Fatalf("expected resource choices: %v", p.Conflicts)
	}
	if len(p.Merged.Feeds) != 1 || p.Merged.Feeds[0].URL != "https://b.example/old/feed" || len(p.Merged.Resources) != 1 || p.Merged.Resources[0].URL != "https://b.example/old/friends" {
		t.Fatalf("selected target paths must retain their paths and follow HTTPS: %+v", p.Merged)
	}
	if b.Feeds[0].URL != "http://b.example/old/feed" || b.Resources[0].URL != "http://b.example/old/friends" {
		t.Fatal("preview changed original target resources")
	}
}
