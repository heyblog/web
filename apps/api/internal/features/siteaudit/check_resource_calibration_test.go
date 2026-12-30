package siteaudit

import (
	"heyblog-api/internal/domain/site"
	"testing"
)

func TestRecoverResourcePath(t *testing.T) {
	before := resourceLedger{}
	before.Profile.Scheme, before.Profile.Host, before.Profile.Path = "https", "a.example", "/"
	old := ledgerLocation{ID: "one", Name: "RSS", Format: "RSS", Enabled: true, Default: true, Type: "RELATIVE", Ref: "/feed.xml?q=1"}
	before.Feeds = []ledgerLocation{old}
	after, _ := site.NormalizeAddress("https://b.example/start.php")
	for _, cross := range []bool{false, true} {
		moved := old
		moved.Ref = "/start.php/feed.xml?q=1"
		if cross {
			moved.ID = "new"
		}
		got, ok := originalResourceURL(moved, before, resourceLedger{}, after, "feeds", "source", !cross)
		if !ok || got != "https://b.example/feed.xml?q=1" {
			t.Fatalf("recovery: %q %v", got, ok)
		}
	}
	before.Feeds[0].Type = "EXTERNAL"
	before.Feeds[0].External = "http://cdn.example/a%2Fb.xml?q=1"
	got, ok := originalResourceURL(before.Feeds[0], before, resourceLedger{}, after, "feeds", "source", false)
	if !ok || got != "https://b.example/a%2Fb.xml?q=1" {
		t.Fatalf("external: %q %v", got, ok)
	}
	target := before
	target.Feeds = append([]ledgerLocation{}, before.Feeds...)
	target.Feeds[0].External = "https://other.example/different.xml"
	if _, ok = originalResourceURL(before.Feeds[0], before, target, after, "feeds", "", false); ok {
		t.Fatal("ambiguous identity accepted")
	}
	got, ok = originalResourceURL(target.Feeds[0], before, target, after, "feeds", "target", false)
	if !ok || got != "https://b.example/different.xml" {
		t.Fatal("target choice not honored")
	}
}
