package publicview

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"heyblog-api/internal/domain/content"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/apperror"
)

func TestHomeLoadsFreshRandomCardsWithPublicResources(t *testing.T) {
	t.Parallel()

	first := testSite("A1b2C3d4E")
	first.IsAiOperated = true
	second := testSite("B1b2C3d4E")
	feedRef := "/blog/feed.xml"
	sitemapRef := "/blog/sitemap.xml"
	randomCalls := 0
	queries := queryStub{
		count: 8, verifiedCount: 3,
		listRandom: func(_ context.Context, limit int32) ([]dbgen.ListRandomVisibleSitesRow, error) {
			randomCalls++
			if limit != 8 {
				t.Fatalf("ListRandomVisibleSites() limit = %d", limit)
			}
			return []dbgen.ListRandomVisibleSitesRow{dbgen.ListRandomVisibleSitesRow(first), dbgen.ListRandomVisibleSitesRow(second)}, nil
		},
		announcementErr: pgx.ErrNoRows,
		batchTags: []dbgen.ListPublicSiteTagsBySiteIDsRow{
			{SiteID: first.ID, Role: "PRIMARY", Name: "技术"},
			{SiteID: first.ID, Role: "SECONDARY", Name: "生活"},
			{SiteID: first.ID, Role: "WARNING", Name: "访问提示", Description: "部分地区可能较慢"},
		},
		batchFeeds: []dbgen.BlogSiteFeed{{
			SiteID: first.ID, Name: "主订阅", LocationType: "RELATIVE", UrlRef: &feedRef, Format: "ATOM", IsEnabled: true, IsDefault: true,
		}},
		batchSitemaps: []dbgen.BlogSiteResource{{
			SiteID: first.ID, Kind: "SITEMAP", LocationType: "RELATIVE", UrlRef: &sitemapRef,
		}},
	}
	service := newTestService(queries)

	view, err := service.Home(context.Background())
	if err != nil {
		t.Fatalf("Home() error = %v", err)
	}
	if _, err := service.Home(context.Background()); err != nil {
		t.Fatalf("Home() second error = %v", err)
	}

	if view.SiteCount != 8 || view.VerifiedSiteCount != 3 || len(view.Sites) != 2 || len(view.Announcements) != 0 {
		t.Fatalf("Home() = %#v", view)
	}
	if randomCalls != 2 {
		t.Fatalf("ListRandomVisibleSites() calls = %d, want 2", randomCalls)
	}
	card := view.Sites[0]
	if !card.IsAIOperated || view.Sites[1].IsAIOperated || card.HomepageURL != "https://example.com/blog" || card.Classification == nil ||
		card.Classification.Level1.Name != "技术" || card.Classification.Level2.Name != "生活" || len(card.Warnings) != 1 {
		t.Fatalf("card profile = %#v", card)
	}
	if card.UpdatedAt != first.UpdatedAt.Time {
		t.Fatalf("card updated at = %v, want %v", card.UpdatedAt, first.UpdatedAt.Time)
	}
	if card.DefaultFeed == nil || card.DefaultFeed.URL != "https://example.com/blog/feed.xml" || card.DefaultFeed.Format != "ATOM" {
		t.Fatalf("card default feed = %#v", card.DefaultFeed)
	}
	if card.SitemapURL == nil || *card.SitemapURL != "https://example.com/blog/sitemap.xml" {
		t.Fatalf("card sitemap = %#v", card.SitemapURL)
	}
}

func TestHomeRejectsInvalidRandomSiteUpdatedAt(t *testing.T) {
	t.Parallel()

	row := testSite("A1b2C3d4E")
	row.UpdatedAt = pgtype.Timestamptz{}
	service := newTestService(queryStub{
		count: 1,
		listRandom: func(context.Context, int32) ([]dbgen.ListRandomVisibleSitesRow, error) {
			return []dbgen.ListRandomVisibleSitesRow{dbgen.ListRandomVisibleSitesRow(row)}, nil
		},
		announcementErr: pgx.ErrNoRows,
	})

	_, err := service.Home(context.Background())
	var applicationError *apperror.Error
	if !errors.As(err, &applicationError) || applicationError.Kind() != apperror.KindInternal {
		t.Fatalf("Home() error = %v, want internal application error", err)
	}
}

func TestHomeReturnsEmptySitesWithoutAssociationQueries(t *testing.T) {
	t.Parallel()

	service := newTestService(queryStub{count: 0, announcementErr: pgx.ErrNoRows})
	view, err := service.Home(context.Background())
	if err != nil {
		t.Fatalf("Home() error = %v", err)
	}
	if view.Sites == nil || len(view.Sites) != 0 {
		t.Fatalf("Home().Sites = %#v, want non-nil empty slice", view.Sites)
	}
}

func TestHomeRejectsNegativeDirectoryCount(t *testing.T) {
	t.Parallel()

	listCalled := false
	service := newTestService(queryStub{
		count: -1,
		listRandom: func(context.Context, int32) ([]dbgen.ListRandomVisibleSitesRow, error) {
			listCalled = true
			return nil, nil
		},
	})

	if _, err := service.Home(context.Background()); err == nil {
		t.Fatal("Home() error = nil, want out-of-range error")
	}
	if listCalled {
		t.Fatal("ListRandomVisibleSites() called for a negative count")
	}
}

func TestHomeMapsRandomCardQueryFailuresToInternalErrors(t *testing.T) {
	t.Parallel()

	row := testSite("A1b2C3d4E")
	queryFailure := errors.New("query failed")
	tests := []struct {
		name      string
		configure func(*queryStub)
	}{
		{
			name: "random sites",
			configure: func(stub *queryStub) {
				stub.listRandom = func(context.Context, int32) ([]dbgen.ListRandomVisibleSitesRow, error) {
					return nil, queryFailure
				}
			},
		},
		{name: "tags", configure: func(stub *queryStub) { stub.batchTagsErr = queryFailure }},
		{name: "feeds", configure: func(stub *queryStub) { stub.batchFeedsErr = queryFailure }},
		{name: "sitemaps", configure: func(stub *queryStub) { stub.batchSitemapErr = queryFailure }},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			stub := queryStub{
				count: 1,
				listRandom: func(context.Context, int32) ([]dbgen.ListRandomVisibleSitesRow, error) {
					return []dbgen.ListRandomVisibleSitesRow{dbgen.ListRandomVisibleSitesRow(row)}, nil
				},
				announcementErr: pgx.ErrNoRows,
			}
			testCase.configure(&stub)
			_, err := newTestService(stub).Home(context.Background())
			var applicationError *apperror.Error
			if !errors.As(err, &applicationError) || applicationError.Kind() != apperror.KindInternal {
				t.Fatalf("Home() error = %v, want internal application error", err)
			}
		})
	}
}

func TestHomeMapsLeadingAnnouncementActions(t *testing.T) {
	t.Parallel()

	label := "查看说明"
	path := "/about"
	externalURL := "https://example.com/api/web/public/announcements/current"
	tests := []struct {
		name       string
		actionType content.ActionType
		label      *string
		path       *string
		external   *string
		wantAction *AnnouncementAction
	}{
		{name: "none", actionType: content.ActionNone},
		{
			name: "internal", actionType: content.ActionInternal, label: &label, path: &path,
			wantAction: &AnnouncementAction{Label: label, Href: path},
		},
		{
			name: "external", actionType: content.ActionExternal, label: &label, external: &externalURL,
			wantAction: &AnnouncementAction{Label: label, Href: externalURL, External: true},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			service := newTestService(queryStub{
				count: 0,
				announcement: dbgen.ContentAnnouncement{
					Kind:              string(content.KindMain),
					Title:             "目录维护公告",
					Status:            string(content.StatusPublished),
					ActionType:        string(testCase.actionType),
					ActionLabel:       testCase.label,
					ActionPath:        testCase.path,
					ActionExternalUrl: testCase.external,
					StartsAt:          timestamp(time.Date(2026, time.August, 11, 0, 0, 0, 0, time.UTC)),
					PublishedAt:       timestamp(time.Date(2026, time.August, 10, 0, 0, 0, 0, time.UTC)),
					UpdatedAt:         timestamp(time.Date(2026, time.August, 12, 0, 0, 0, 0, time.UTC)),
				},
			})

			view, err := service.Home(context.Background())
			if err != nil {
				t.Fatalf("Home() error = %v", err)
			}
			if len(view.Announcements) == 0 {
				t.Fatal("Home().Announcement = nil")
			}
			if testCase.wantAction == nil && view.Announcements[0].Action != nil {
				t.Fatalf("announcement action = %#v, want nil", view.Announcements[0].Action)
			}
			if testCase.wantAction != nil && (view.Announcements[0].Action == nil || *view.Announcements[0].Action != *testCase.wantAction) {
				t.Fatalf("announcement action = %#v, want %#v", view.Announcements[0].Action, testCase.wantAction)
			}
		})
	}
}

func TestHomeRejectsMalformedAnnouncementPersistenceData(t *testing.T) {
	t.Parallel()

	startsAt := timestamp(time.Date(2026, time.August, 11, 0, 0, 0, 0, time.UTC))
	label := "查看说明"
	tests := []struct {
		name         string
		announcement dbgen.ContentAnnouncement
	}{
		{
			name: "unknown kind",
			announcement: dbgen.ContentAnnouncement{
				Kind: "MODAL", Status: string(content.StatusPublished), ActionType: string(content.ActionNone), StartsAt: startsAt,
			},
		},
		{
			name: "wrong kind",
			announcement: dbgen.ContentAnnouncement{
				Kind: string(content.KindBanner), Status: string(content.StatusPublished), ActionType: string(content.ActionNone), StartsAt: startsAt,
			},
		},
		{
			name: "unknown status",
			announcement: dbgen.ContentAnnouncement{
				Kind: string(content.KindMain), Status: "ACTIVE", ActionType: string(content.ActionNone), StartsAt: startsAt,
			},
		},
		{
			name: "wrong status",
			announcement: dbgen.ContentAnnouncement{
				Kind: string(content.KindMain), Status: string(content.StatusDraft), ActionType: string(content.ActionNone), StartsAt: startsAt,
			},
		},
		{
			name: "invalid action shape",
			announcement: dbgen.ContentAnnouncement{
				Kind: string(content.KindMain), Status: string(content.StatusPublished), ActionType: string(content.ActionInternal),
				ActionLabel: &label, StartsAt: startsAt,
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			row := testCase.announcement
			row.PublishedAt = startsAt
			row.UpdatedAt = startsAt
			service := newTestService(queryStub{count: 0, announcement: row})
			_, err := service.Home(context.Background())
			var applicationError *apperror.Error
			if !errors.As(err, &applicationError) || applicationError.Kind() != apperror.KindInternal {
				t.Fatalf("Home() error = %v, want internal application error", err)
			}
		})
	}
}

func TestSiteProfileMapsOnlyPublicReadModel(t *testing.T) {
	t.Parallel()

	row := testSite("A1b2C3d4E")
	row.IsAiOperated = true
	feedRef := "/feed.xml"
	resourceURL := "https://resources.example.net/sitemap.xml"
	homepage := "https://astro.build"
	repository := "https://github.com/withastro/astro"
	queries := queryStub{
		byShortID: row,
		feeds: []dbgen.BlogSiteFeed{{
			Name: "主订阅", LocationType: "RELATIVE", UrlRef: &feedRef, Format: "ATOM", IsEnabled: true, IsDefault: true,
		}},
		resources: []dbgen.BlogSiteResource{{
			Kind: "SITEMAP", LocationType: "EXTERNAL", ExternalUrl: &resourceURL,
		}},
		tags: []dbgen.ListPublicSiteTagsRow{
			{Role: "PRIMARY", Name: "技术", Description: "技术写作"},
			{Role: "WARNING", Name: "访问提示", Description: "部分地区可能较慢"},
		},
		technologies: []dbgen.ListPublicSiteSoftwareComponentsRow{{
			Role: "FRAMEWORK", Name: "Astro", HomepageUrl: &homepage, RepositoryUrl: &repository, IsOpenSource: true,
		}},
	}
	service := newTestService(queries)

	profile, err := service.SiteByIdentifier(context.Background(), SiteIdentifier{
		Kind: IdentifierShortID, Value: row.ShortID,
	})
	if err != nil {
		t.Fatalf("SiteByIdentifier() error = %v", err)
	}
	if profile.HomepageURL != "https://example.com/blog" || profile.Feeds[0].URL != "https://example.com/feed.xml" {
		t.Fatalf("profile URLs = homepage:%q feed:%#v", profile.HomepageURL, profile.Feeds)
	}
	if !profile.IsAIOperated {
		t.Fatal("missing AI operation flag in public profile")
	}
	if !profile.IsIndexable {
		t.Fatal("visible site is not indexable")
	}
	if profile.Classification == nil || profile.Classification.Level1.Name != "技术" || len(profile.Warnings) != 1 {
		t.Fatalf("profile tags = classification:%#v warnings:%#v", profile.Classification, profile.Warnings)
	}
	if len(profile.Resources) != 1 || profile.Resources[0].URL != resourceURL || len(profile.Technologies) != 1 {
		t.Fatalf("profile resources = %#v technologies = %#v", profile.Resources, profile.Technologies)
	}
}

func TestSiteProfileAllowsHiddenSitesWithoutExposingVisibilityReason(t *testing.T) {
	t.Parallel()

	hidden := testSite("A1b2C3d4E")
	hidden.Visibility = "HIDDEN"
	reason := "internal review state"
	hidden.VisibilityReason = &reason
	service := newTestService(queryStub{byShortID: hidden})

	profile, err := service.SiteByIdentifier(context.Background(), SiteIdentifier{
		Kind: IdentifierShortID, Value: "A1b2C3d4E",
	})

	if err != nil {
		t.Fatalf("SiteByIdentifier() error = %v", err)
	}
	if profile.DirectoryStatus != DirectoryStatusAbnormal {
		t.Fatalf("directory status = %q, want abnormal", profile.DirectoryStatus)
	}
	if profile.IsIndexable {
		t.Fatal("hidden site is indexable")
	}
}

func TestSiteProfileTreatsRemovedAndMissingSitesAsNotFound(t *testing.T) {
	t.Parallel()

	removed := testSite("A1b2C3d4E")
	removed.Visibility = "REMOVED"
	reason := "removed"
	removed.VisibilityReason = &reason
	tests := []struct {
		name    string
		queries queryStub
	}{
		{name: "removed", queries: queryStub{byShortID: removed}},
		{name: "missing", queries: queryStub{byShortIDErr: pgx.ErrNoRows}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newTestService(test.queries)
			_, err := service.SiteByIdentifier(context.Background(), SiteIdentifier{
				Kind: IdentifierShortID, Value: "A1b2C3d4E",
			})
			var applicationError *apperror.Error
			if !errors.As(err, &applicationError) || applicationError.Kind() != apperror.KindNotFound {
				t.Fatalf("error = %v, want not found", err)
			}
		})
	}
}

func TestSiteProfileRejectsInvalidIdentifierBeforeQuery(t *testing.T) {
	t.Parallel()

	service := newTestService(queryStub{})
	_, err := service.SiteByIdentifier(context.Background(), SiteIdentifier{
		Kind: IdentifierShortID, Value: "bad",
	})
	var applicationError *apperror.Error
	if !errors.As(err, &applicationError) || applicationError.Kind() != apperror.KindBadRequest {
		t.Fatalf("error = %v, want bad request", err)
	}
}

func testSite(shortID string) dbgen.GetSiteByIDRow {
	joined := time.Date(2025, time.January, 2, 0, 0, 0, 0, time.UTC)
	id := [16]byte{1}
	copy(id[1:], shortID)
	return dbgen.GetSiteByIDRow{
		BlogStatus:     "BLOG",
		ID:             pgtype.UUID{Bytes: id, Valid: true},
		ShortID:        shortID,
		Name:           "示例博客",
		Scheme:         "https",
		NormalizedHost: "example.com",
		BasePath:       "/blog",
		Summary:        "记录技术与生活。",
		AccessScope:    new("ALL"),
		Visibility:     "VISIBLE",
		JoinedAt:       timestamp(joined),
		UpdatedAt:      timestamp(joined.Add(time.Hour)),
	}
}

func timestamp(value time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: value, Valid: true}
}

type queryStub struct {
	recentBlogs              func(context.Context, int32) ([]dbgen.ListHomeRecentBlogsRow, error)
	checks                   []dbgen.ListPublicSiteChecksRow
	sitemapSites             func(context.Context, pgtype.UUID) ([]dbgen.ListSitemapSitesRow, error)
	sitemapAnnouncements     func(context.Context, pgtype.UUID) ([]dbgen.ListSitemapAnnouncementsRow, error)
	count                    int64
	verifiedCount            int64
	countErr                 error
	directoryCounts          dbgen.CountDirectorySitesByStatusRow
	countDirectory           func(context.Context, dbgen.CountDirectorySitesByStatusParams) (dbgen.CountDirectorySitesByStatusRow, error)
	listDirectory            func(context.Context, dbgen.ListDirectorySitesParams) ([]dbgen.ListDirectorySitesRow, error)
	directoryTags            []dbgen.ListDirectoryTagOptionsRow
	directoryTagsErr         error
	directoryCascades        []dbgen.ListPublicSiteTagCascadesRow
	directoryTechnologies    []dbgen.ListDirectoryTechnologyOptionsRow
	directoryTechnologiesErr error
	listRandom               func(context.Context, int32) ([]dbgen.ListRandomVisibleSitesRow, error)
	pickRandom               func(context.Context, dbgen.PickRandomVisibleSiteParams) (dbgen.PickRandomVisibleSiteRow, error)
	announcement             dbgen.ContentAnnouncement
	announcements            []dbgen.ContentAnnouncement
	announcementErr          error
	byID                     dbgen.GetSiteByIDRow
	byIDErr                  error
	byShortID                dbgen.GetSiteByIDRow
	byShortIDErr             error
	byCustomID               dbgen.GetSiteByIDRow
	byCustomIDErr            error
	feeds                    []dbgen.BlogSiteFeed
	feedsErr                 error
	batchFeeds               []dbgen.BlogSiteFeed
	batchFeedsErr            error
	resources                []dbgen.BlogSiteResource
	resourcesErr             error
	batchSitemaps            []dbgen.BlogSiteResource
	batchSitemapErr          error
	tags                     []dbgen.ListPublicSiteTagsRow
	tagsErr                  error
	batchTags                []dbgen.ListPublicSiteTagsBySiteIDsRow
	batchTagsErr             error
	technologies             []dbgen.ListPublicSiteSoftwareComponentsRow
	technologiesErr          error
}

func (stub queryStub) CountVisibleSites(context.Context) (dbgen.CountVisibleSitesRow, error) {
	return dbgen.CountVisibleSitesRow{SiteCount: stub.count, VerifiedSiteCount: stub.verifiedCount}, stub.countErr
}

func (stub queryStub) CountDirectorySitesByStatus(
	ctx context.Context,
	parameters dbgen.CountDirectorySitesByStatusParams,
) (dbgen.CountDirectorySitesByStatusRow, error) {
	if stub.countDirectory != nil {
		return stub.countDirectory(ctx, parameters)
	}
	if stub.directoryCounts != (dbgen.CountDirectorySitesByStatusRow{}) {
		return stub.directoryCounts, stub.countErr
	}
	return dbgen.CountDirectorySitesByStatusRow{NormalCount: stub.count}, stub.countErr
}

func (stub queryStub) ListDirectorySites(
	ctx context.Context,
	parameters dbgen.ListDirectorySitesParams,
) ([]dbgen.ListDirectorySitesRow, error) {
	if stub.listDirectory != nil {
		return stub.listDirectory(ctx, parameters)
	}
	return []dbgen.ListDirectorySitesRow{}, nil
}

func (stub queryStub) GetDirectoryTaxonomyRevision(context.Context) (int64, error) {
	return 0, nil
}

func (stub queryStub) ListDirectoryTagOptions(
	context.Context,
) ([]dbgen.ListDirectoryTagOptionsRow, error) {
	return stub.directoryTags, stub.directoryTagsErr
}

func (stub queryStub) ListPublicSiteTagCascades(
	context.Context,
) ([]dbgen.ListPublicSiteTagCascadesRow, error) {
	return stub.directoryCascades, nil
}

func (stub queryStub) ListDirectoryTechnologyOptions(
	context.Context,
) ([]dbgen.ListDirectoryTechnologyOptionsRow, error) {
	return stub.directoryTechnologies, stub.directoryTechnologiesErr
}

func (stub queryStub) ListRandomVisibleSites(ctx context.Context, limit int32) ([]dbgen.ListRandomVisibleSitesRow, error) {
	if stub.listRandom != nil {
		return stub.listRandom(ctx, limit)
	}
	return []dbgen.ListRandomVisibleSitesRow{}, nil
}

func (stub queryStub) PickRandomVisibleSite(
	ctx context.Context,
	parameters dbgen.PickRandomVisibleSiteParams,
) (dbgen.PickRandomVisibleSiteRow, error) {
	if stub.pickRandom != nil {
		return stub.pickRandom(ctx, parameters)
	}
	return dbgen.PickRandomVisibleSiteRow{}, pgx.ErrNoRows
}

func (stub queryStub) GetLeadingActiveMainAnnouncement(context.Context) (dbgen.ContentAnnouncement, error) {
	return stub.announcement, stub.announcementErr
}

func (stub queryStub) ListActiveMainAnnouncements(context.Context) ([]dbgen.ContentAnnouncement, error) {
	if stub.announcements != nil {
		return stub.announcements, stub.announcementErr
	}
	if errors.Is(stub.announcementErr, pgx.ErrNoRows) {
		return []dbgen.ContentAnnouncement{}, nil
	}
	return []dbgen.ContentAnnouncement{stub.announcement}, stub.announcementErr
}

func (stub queryStub) ListActiveBannerAnnouncements(context.Context) ([]dbgen.ContentAnnouncement, error) {
	return stub.announcements, stub.announcementErr
}
func (stub queryStub) ListPublicAnnouncementArchive(context.Context, dbgen.ListPublicAnnouncementArchiveParams) ([]dbgen.ContentAnnouncement, error) {
	return []dbgen.ContentAnnouncement{stub.announcement}, stub.announcementErr
}
func (stub queryStub) CountPublicAnnouncementArchive(context.Context) (int64, error) {
	return stub.count, stub.countErr
}
func (stub queryStub) GetPublicAnnouncementByID(context.Context, pgtype.UUID) (dbgen.ContentAnnouncement, error) {
	return stub.announcement, stub.announcementErr
}

func (stub queryStub) GetSiteByID(context.Context, pgtype.UUID) (dbgen.GetSiteByIDRow, error) {
	return stub.byID, stub.byIDErr
}

func (stub queryStub) GetSiteByShortID(context.Context, string) (dbgen.GetSiteByShortIDRow, error) {
	return dbgen.GetSiteByShortIDRow(stub.byShortID), stub.byShortIDErr
}

func (stub queryStub) GetSiteByCustomID(context.Context, *string) (dbgen.GetSiteByCustomIDRow, error) {
	return dbgen.GetSiteByCustomIDRow(stub.byCustomID), stub.byCustomIDErr
}

func (stub queryStub) ListPublicSiteFeeds(context.Context, pgtype.UUID) ([]dbgen.BlogSiteFeed, error) {
	return stub.feeds, stub.feedsErr
}

func (stub queryStub) ListDefaultPublicSiteFeedsBySiteIDs(context.Context, []pgtype.UUID) ([]dbgen.BlogSiteFeed, error) {
	return stub.batchFeeds, stub.batchFeedsErr
}

func (stub queryStub) ListSiteResources(context.Context, pgtype.UUID) ([]dbgen.BlogSiteResource, error) {
	return stub.resources, stub.resourcesErr
}

func (stub queryStub) ListPublicSitemapsBySiteIDs(context.Context, []pgtype.UUID) ([]dbgen.BlogSiteResource, error) {
	return stub.batchSitemaps, stub.batchSitemapErr
}

func (stub queryStub) ListPublicSiteTags(context.Context, pgtype.UUID) ([]dbgen.ListPublicSiteTagsRow, error) {
	return stub.tags, stub.tagsErr
}

func (stub queryStub) ListPublicSiteTagsBySiteIDs(context.Context, []pgtype.UUID) ([]dbgen.ListPublicSiteTagsBySiteIDsRow, error) {
	return stub.batchTags, stub.batchTagsErr
}

func (stub queryStub) ListPublicSiteSoftwareComponents(
	context.Context,
	pgtype.UUID,
) ([]dbgen.ListPublicSiteSoftwareComponentsRow, error) {
	return stub.technologies, stub.technologiesErr
}
