package publicview

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type IdentifierKind uint8

const (
	IdentifierUUID IdentifierKind = iota + 1
	IdentifierShortID
)

type SiteIdentifier struct {
	Kind  IdentifierKind
	Value string
}

type Reader interface {
	AnnouncementReader
	Sitemap(context.Context, SitemapQuery) (SitemapPage, error)
	Graph(context.Context) (FriendGraph, error)
	SiteGraphByIdentifier(context.Context, SiteIdentifier) (FriendGraph, error)
	Home(context.Context) (Home, error)
	HomeRecentBlogs(context.Context) (HomeRecentBlogs, error)
	Directory(context.Context, DirectoryQuery) (DirectoryView, error)
	DirectoryOptions(context.Context) (DirectoryOptions, error)
	RandomSite(context.Context, RandomSiteQuery) (RandomSiteView, error)
	SiteByIdentifier(context.Context, SiteIdentifier) (SiteProfile, error)
	SiteMetadataByIdentifier(context.Context, SiteIdentifier) (SiteProfile, error)
	SiteIconByIdentifier(context.Context, SiteIdentifier) (SiteIcon, error)
	SiteChecksByIdentifier(context.Context, SiteIdentifier) (SiteChecks, error)
	SiteByCustomID(context.Context, string) (SiteProfile, error)
}

type CardTagQueries interface {
	ListPublicSiteTagsBySiteIDs(context.Context, []pgtype.UUID) ([]dbgen.ListPublicSiteTagsBySiteIDsRow, error)
}

type CardFeedQueries interface {
	ListDefaultPublicSiteFeedsBySiteIDs(context.Context, []pgtype.UUID) ([]dbgen.BlogSiteFeed, error)
}

type CardSitemapQueries interface {
	ListPublicSitemapsBySiteIDs(context.Context, []pgtype.UUID) ([]dbgen.BlogSiteResource, error)
}

type CardQueries interface {
	CardTagQueries
	CardFeedQueries
	CardSitemapQueries
}

type AnnouncementQueries interface {
	ListActiveMainAnnouncements(context.Context) ([]dbgen.ContentAnnouncement, error)
}

type HomeSiteQueries interface {
	CardQueries
	ListRandomVisibleSites(context.Context, int32) ([]dbgen.ListRandomVisibleSitesRow, error)
}

type HomeRecentBlogsQueries interface {
	ListHomeRecentBlogs(context.Context, int32) ([]dbgen.ListHomeRecentBlogsRow, error)
}

type HomeQueries interface {
	HomeSiteQueries
	AnnouncementQueries
	CountVisibleSites(context.Context) (dbgen.CountVisibleSitesRow, error)
}

type DirectoryQueries interface {
	CardQueries
	CountDirectorySitesByStatus(
		context.Context,
		dbgen.CountDirectorySitesByStatusParams,
	) (dbgen.CountDirectorySitesByStatusRow, error)
	ListDirectorySites(context.Context, dbgen.ListDirectorySitesParams) ([]dbgen.ListDirectorySitesRow, error)
}

type ClassificationQueries interface {
	ListPublicSiteTagCascades(context.Context) ([]dbgen.ListPublicSiteTagCascadesRow, error)
}

type DirectoryOptionsQueries interface {
	ClassificationQueries
	GetDirectoryTaxonomyRevision(context.Context) (int64, error)
	ListDirectoryTagOptions(context.Context) ([]dbgen.ListDirectoryTagOptionsRow, error)
	ListDirectoryTechnologyOptions(context.Context) ([]dbgen.ListDirectoryTechnologyOptionsRow, error)
}

type RandomQueries interface {
	CardQueries
	ClassificationQueries
	PickRandomVisibleSite(context.Context, dbgen.PickRandomVisibleSiteParams) (dbgen.PickRandomVisibleSiteRow, error)
}

type IdentifierQueries interface {
	GetSiteByID(context.Context, pgtype.UUID) (dbgen.GetSiteByIDRow, error)
	GetSiteByShortID(context.Context, string) (dbgen.GetSiteByShortIDRow, error)
}

type LookupQueries interface {
	IdentifierQueries
	GetSiteByCustomID(context.Context, *string) (dbgen.GetSiteByCustomIDRow, error)
}

type ProfileQueries interface {
	ListPublicSiteFeeds(context.Context, pgtype.UUID) ([]dbgen.BlogSiteFeed, error)
	ListSiteResources(context.Context, pgtype.UUID) ([]dbgen.BlogSiteResource, error)
	ListPublicSiteTags(context.Context, pgtype.UUID) ([]dbgen.ListPublicSiteTagsRow, error)
	ListPublicSiteSoftwareComponents(context.Context, pgtype.UUID) ([]dbgen.ListPublicSiteSoftwareComponentsRow, error)
	GetSiteIconHash(context.Context, pgtype.UUID) ([]byte, error)
}

type IconQueries interface {
	GetSiteIcon(context.Context, pgtype.UUID) (dbgen.BlogSiteIcon, error)
}

type CheckQueries interface {
	ListPublicSiteChecks(context.Context, dbgen.ListPublicSiteChecksParams) ([]dbgen.ListPublicSiteChecksRow, error)
}

type Queries interface {
	CheckQueries
	SitemapQueries
	AnnouncementReadQueries
	GraphQueries
	HomeQueries
	HomeRecentBlogsQueries
	DirectoryQueries
	DirectoryOptionsQueries
	RandomQueries
	LookupQueries
	ProfileQueries
	IconQueries
}

type GraphQueries interface {
	GetPublicGraphRevision(context.Context) (int64, error)
	GetPublicFriendGraph(context.Context, pgtype.UUID) ([]byte, error)
}
