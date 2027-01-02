package publicview

import (
	"sync"
	"sync/atomic"
)

type Service struct {
	optionsOnce     sync.Once
	optionsGate     chan struct{}
	optionsSnapshot atomic.Pointer[cachedDirectoryTags]
	graphOnce       sync.Once
	graphGate       chan struct{}
	graphSnapshot   atomic.Pointer[cachedGraph]
	graph           GraphQueries
	home            HomeQueries
	recentBlogs     HomeRecentBlogsQueries
	directory       DirectoryQueries
	options         DirectoryOptionsQueries
	random          RandomQueries
	lookup          LookupQueries
	profile         ProfileQueries
	icons           IconQueries
	checks          CheckQueries
	announcements   AnnouncementReadQueries
	sitemap         SitemapQueries
	metrics         MetricsRecorder
}

func New(queries Queries, metrics MetricsRecorder) *Service {
	return &Service{
		graph: queries, home: queries, recentBlogs: queries, directory: queries, options: queries, random: queries,
		lookup: queries, profile: queries, icons: queries, checks: queries,
		announcements: queries, sitemap: queries, metrics: metrics,
	}
}
