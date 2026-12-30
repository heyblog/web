package siteaudit

import (
	"encoding/json"
	"slices"
	"strings"

	"heyblog-api/internal/domain/site"
)

type checkProfile struct {
	URL             string `json:"url"`
	Classification  string `json:"classification"`
	ManualBlog      bool   `json:"manualBlog"`
	Name            string `json:"name"`
	Summary         string `json:"summary"`
	Category        string `json:"category"`
	CategoryName    string `json:"categoryName,omitempty"`
	categoryTags    []string
	categoryDefault bool
	AI              *bool                 `json:"ai"`
	Tags            []AnnotationTag       `json:"tags"`
	Components      []AnnotationComponent `json:"components"`
	Feeds           []AnnotationFeed      `json:"feeds"`
	Resources       []ResourceInput       `json:"resources"`
}

type checkLink struct {
	Field   string `json:"field"`
	Source  string `json:"source"`
	Target  string `json:"target"`
	Status  string `json:"status"`
	Created int64  `json:"createdMs"`
	Updated int64  `json:"updatedMs"`
}

type checkPreview struct {
	TargetExists bool         `json:"targetExists"`
	Unresolved   []string     `json:"unresolved"`
	Issues       []string     `json:"issues"`
	Source       checkProfile `json:"source"`
	Target       checkProfile `json:"target"`
	Merged       checkProfile `json:"merged"`
	Conflicts    []string     `json:"conflicts"`
	Blocked      string       `json:"blocked"`
	Revision     string       `json:"revision"`
	Links        []checkLink  `json:"links"`
	Skip         bool         `json:"skip"`
}

func profileForCheck(d AnnotationDetail) checkProfile {
	p := checkProfile{URL: d.URL, Classification: string(d.BlogStatus), Name: d.Name, Summary: d.Summary, Category: d.TagCascadeID, AI: &d.IsAIOperated, Components: d.Components, Feeds: d.Feeds}
	for _, t := range d.Tags {
		if t.Level == 1 || t.Level == 2 {
			p.categoryTags = append(p.categoryTags, t.ID)
			if p.CategoryName != "" {
				p.CategoryName += " / "
			}
			p.CategoryName += t.Name
		}
		if t.Level == 3 {
			p.Tags = append(p.Tags, t)
		}
	}
	for _, r := range d.Resources {
		p.Resources = append(p.Resources, ResourceInput(r))
	}
	return p
}

func (p *checkPreview) conflict(field string, choices map[string]string) bool {
	if !slices.Contains(p.Conflicts, field) {
		p.Conflicts = append(p.Conflicts, field)
	}
	return choices[field] == "source"
}

func unionCheck[T any](a, b []T, identity func(T) string, equal func(T, T) bool) ([]T, bool) {
	result := slices.Clone(b)
	ok := true
	for _, v := range a {
		i := slices.IndexFunc(result, func(u T) bool { return identity(u) == identity(v) })
		if i < 0 {
			result = append(result, v)
		} else if !equal(v, result[i]) {
			ok = false
		}
	}
	return result, ok
}

func checkLocation(raw string, from, to site.Address) (string, bool) {
	loc, err := site.NormalizeLocation(raw, from, false)
	if err != nil {
		return raw, false
	}
	if loc.Type == "RELATIVE" && from.BasePath != to.BasePath {
		old := strings.TrimSuffix(from.BasePath, "/") + "/"
		if strings.HasPrefix(loc.URLRef, old) {
			loc.URLRef = strings.TrimSuffix(to.BasePath, "/") + "/" + strings.TrimPrefix(loc.URLRef, old)
		}
	}
	// A source may already reference the detected destination. Normalize it
	// there instead of treating it as an external URL of that same site.
	if loc.Type == "EXTERNAL" {
		if next, e := site.NormalizeLocation(raw, to, false); e == nil {
			loc = next
		}
	}
	result, err := to.LocationURL(loc)
	if err != nil {
		return raw, false
	}
	return result, true
}

func (p *checkPreview) merge(to site.Address, choices map[string]string) {
	a, b := p.Source, p.Target
	m := b
	from, _ := site.NormalizeAddress(a.URL)
	targetAddress, _ := site.NormalizeAddress(b.URL)
	if b.URL != to.CanonicalURL() && p.conflict("url", choices) {
		m.URL = to.CanonicalURL()
	} else if b.URL != "" {
		to, _ = site.NormalizeAddress(b.URL)
	}
	// Retain target resource paths when selecting a different site base path.
	// Relative locations still follow the selected scheme and host.
	targetAddress.BasePath = to.BasePath
	if a.ManualBlog || b.ManualBlog {
		m.Classification = "BLOG"
	} else if b.Classification != "BLOG" && b.Classification != "UNREVIEWED" ||
		b.Classification == "BLOG" && (a.Classification == "NON_BLOG" || a.Classification == "HYBRID") {
		p.conflict("classification", choices)
	}
	scalar := func(field, x, y string) string {
		if y == "" || x != "" && x != y && p.conflict(field, choices) {
			return x
		}
		return y
	}
	if a.Name == from.NormalizedHost && a.Classification == "UNREVIEWED" && b.Name != "" {
		a.Name = ""
	}
	if b.Name == to.NormalizedHost && b.Classification == "UNREVIEWED" {
		b.Name = ""
	}
	m.Name = scalar("name", a.Name, b.Name)
	m.Summary = scalar("summary", a.Summary, b.Summary)
	switch {
	case a.categoryDefault && b.Category != "" && !b.categoryDefault:
		m.Category = b.Category
	case b.categoryDefault && a.Category != "" && !a.categoryDefault:
		m.Category = a.Category
	default:
		m.Category = scalar("category", a.Category, b.Category)
	}
	if m.Category == a.Category {
		m.CategoryName, m.categoryTags = a.CategoryName, a.categoryTags
	}
	if b.AI == nil || a.AI != nil && *a.AI != *b.AI && p.conflict("ai", choices) {
		m.AI = a.AI
	}
	var ok bool
	m.Tags, ok = unionCheck(a.Tags, b.Tags, func(t AnnotationTag) string { return t.ID }, func(x, y AnnotationTag) bool { return x.Role == y.Role })
	count := 0
	for _, t := range m.Tags {
		if t.Role == "TERTIARY" {
			if slices.Contains(m.categoryTags, t.ID) {
				ok = false
			}
			count++
		}
	}
	if !ok || count > 20 || len(m.Tags) > 40 {
		m.Tags = b.Tags
		if p.conflict("tags", choices) {
			m.Tags = a.Tags
		}
	}
	m.Components, ok = unionCheck(a.Components, b.Components, func(c AnnotationComponent) string {
		if c.Role == "SITE_PROGRAM" {
			return c.Role
		}
		return c.Role + c.ID
	}, func(x, y AnnotationComponent) bool { return x.ID == y.ID })
	if !ok || len(m.Components) > 50 {
		m.Components = b.Components
		if p.conflict("components", choices) {
			m.Components = a.Components
		}
	}
	feeds := slices.Clone(a.Feeds)
	safe := true
	for i, f := range feeds {
		feeds[i].ID = ""
		feeds[i].URL, ok = checkLocation(f.URL, from, to)
		safe = safe && ok
	}
	targetFeeds := slices.Clone(b.Feeds)
	for i := range targetFeeds {
		targetFeeds[i].URL, ok = checkLocation(targetFeeds[i].URL, targetAddress, to)
		safe = safe && ok
	}
	m.Feeds, ok = unionCheck(feeds, targetFeeds, func(f AnnotationFeed) string { return f.URL }, func(x, y AnnotationFeed) bool { return x.FeedInput == y.FeedInput && x.IsEnabled == y.IsEnabled })
	if _, err := (annotationWrite{}).prepareLocations(m.Feeds, nil, to); !ok || !safe || err != nil {
		m.Feeds = targetFeeds
		if p.conflict("feeds", choices) {
			m.Feeds = feeds
		}
	}
	resources := slices.Clone(a.Resources)
	safe = true
	for i, r := range resources {
		resources[i].URL, ok = checkLocation(r.URL, from, to)
		safe = safe && ok
	}
	targetResources := slices.Clone(b.Resources)
	for i := range targetResources {
		targetResources[i].URL, ok = checkLocation(targetResources[i].URL, targetAddress, to)
		safe = safe && ok
	}
	m.Resources, ok = unionCheck(resources, targetResources, func(r ResourceInput) string { return r.Kind }, func(x, y ResourceInput) bool { return x.URL == y.URL })
	if _, err := (annotationWrite{}).prepareLocations(m.Feeds, m.Resources, to); !ok || !safe || err != nil {
		m.Resources = targetResources
		if p.conflict("resources", choices) {
			m.Resources = resources
		}
	}
	p.Merged = m
}

type checkEdge struct {
	Host    string `json:"target_host"`
	Source  string `json:"source_site_id"`
	Status  string `json:"link_status"`
	Created int64  `json:"created_at_ms"`
	Updated int64  `json:"updated_at_ms"`
}

func (e checkEdge) field() string {
	if e.Host != "" {
		return "out:" + e.Host
	}
	return "in:" + e.Source
}

func checkEdges(raw []byte) ([]checkEdge, error) {
	var data struct{ Incoming, Outgoing []checkEdge }
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	return append(data.Incoming, data.Outgoing...), nil
}

func (p *checkPreview) migrateLinks(source, target []byte, id, host string, choices map[string]string) error {
	previous, err := checkEdges(source)
	if err != nil {
		return err
	}
	current, err := checkEdges(target)
	if err != nil {
		return err
	}
	existing := map[string]checkEdge{}
	for _, e := range current {
		existing[e.field()] = e
	}
	for _, e := range previous {
		f := e.field()
		other, duplicate := existing[f]
		link := checkLink{Field: f, Source: e.Status, Target: other.Status, Status: e.Status, Created: e.Created, Updated: e.Updated}
		if e.Host == host || id != "" && e.Source == id {
			link.Status = "drop"
		} else if duplicate {
			link.Created = min(e.Created, other.Created)
			link.Updated = max(e.Updated, other.Updated)
			if e.Status != other.Status && !p.conflict(f, choices) {
				link.Status = other.Status
			}
		}
		p.Links = append(p.Links, link)
	}
	return nil
}

// A move from the root cannot distinguish global resources from blog-local
// ones. If a proposed move collides, offer the original paths as well.
func (p *checkPreview) moveLocations(to site.Address, choices map[string]string) {
	from, _ := site.NormalizeAddress(p.Source.URL)
	keep := to
	keep.BasePath = from.BasePath
	moved, prior := p.Source, p.Source
	moved.Feeds, prior.Feeds = slices.Clone(p.Source.Feeds), slices.Clone(p.Source.Feeds)
	moved.Resources, prior.Resources = slices.Clone(p.Source.Resources), slices.Clone(p.Source.Resources)
	for i, f := range p.Source.Feeds {
		moved.Feeds[i].URL, _ = checkLocation(f.URL, from, to)
		prior.Feeds[i].URL, _ = checkLocation(f.URL, from, keep)
	}
	for i, r := range p.Source.Resources {
		moved.Resources[i].URL, _ = checkLocation(r.URL, from, to)
		prior.Resources[i].URL, _ = checkLocation(r.URL, from, keep)
	}
	p.Merged.Feeds, p.Merged.Resources = moved.Feeds, moved.Resources
	_, err := (annotationWrite{}).prepareLocations(moved.Feeds, moved.Resources, to)
	if from.BasePath == "/" || err != nil {
		if !slices.Equal(moved.Feeds, prior.Feeds) && !p.conflict("feeds", choices) {
			p.Merged.Feeds = prior.Feeds
		}
		if !slices.Equal(moved.Resources, prior.Resources) && !p.conflict("resources", choices) {
			p.Merged.Resources = prior.Resources
		}
	}
}
