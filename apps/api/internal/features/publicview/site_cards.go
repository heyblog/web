package publicview

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type siteCardBatch struct {
	cards     []HomeSiteCard
	siteIDs   []pgtype.UUID
	cardIndex map[pgtype.UUID]int
	addresses map[pgtype.UUID]site.Address
}

func loadSiteCards[T dbgen.ListRandomVisibleSitesRow | dbgen.ListDirectorySitesRow | dbgen.PickRandomVisibleSiteRow](
	ctx context.Context, queries CardQueries,
	rows []T,
	recorder MetricsRecorder,
) ([]HomeSiteCard, error) {
	if recorder != nil {
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = dbgen.GetSiteByIDRow(row).ShortID
		}
		recorder.RecordQuery(ctx, ids)
	}
	cards := make([]HomeSiteCard, len(rows))
	siteIDs := make([]pgtype.UUID, len(rows))
	cardIndex := make(map[pgtype.UUID]int, len(rows))
	addresses := make(map[pgtype.UUID]site.Address, len(rows))
	for index, result := range rows {
		row := dbgen.GetSiteByIDRow(result)
		if !row.ID.Valid {
			return nil, internalError(errors.New("site ID is invalid"), "map site card")
		}
		if _, exists := cardIndex[row.ID]; exists {
			return nil, internalError(errors.New("site query returned a duplicate"), "map site card")
		}
		card, err := mapSiteCard(row)
		if err != nil {
			return nil, internalError(err, "map site card")
		}
		cards[index] = HomeSiteCard{
			SiteCard:     card,
			TertiaryTags: []HomeSiteTopic{},
			Warnings:     []Warning{},
		}
		siteIDs[index] = row.ID
		cardIndex[row.ID] = index
		addresses[row.ID] = site.Address{
			Scheme: row.Scheme, NormalizedHost: row.NormalizedHost, BasePath: row.BasePath,
		}
	}

	batch := siteCardBatch{
		cards: cards, siteIDs: siteIDs, cardIndex: cardIndex, addresses: addresses,
	}
	if err := attachSiteCardTags(ctx, queries, batch); err != nil {
		return nil, err
	}
	if err := attachSiteCardFeeds(ctx, queries, batch); err != nil {
		return nil, err
	}
	if err := attachSiteCardSitemaps(ctx, queries, batch); err != nil {
		return nil, err
	}
	return cards, nil
}

func attachSiteCardTags(
	ctx context.Context, queries CardTagQueries,
	batch siteCardBatch,
) error {
	tags, err := queries.ListPublicSiteTagsBySiteIDs(ctx, batch.siteIDs)
	if err != nil {
		return internalError(err, "list site card tags")
	}
	for _, tag := range tags {
		index, exists := batch.cardIndex[tag.SiteID]
		if !exists {
			return internalError(errors.New("tag references an unexpected site"), "map site card tags")
		}
		topic := HomeSiteTopic{Name: tag.Name}
		switch tag.Role {
		case "PRIMARY":
			if batch.cards[index].Classification == nil {
				batch.cards[index].Classification = &SiteClassification{}
			}
			batch.cards[index].Classification.Level1 = topic
		case "SECONDARY":
			if batch.cards[index].Classification == nil {
				batch.cards[index].Classification = &SiteClassification{}
			}
			batch.cards[index].Classification.Level2 = topic
		case "TERTIARY":
			batch.cards[index].TertiaryTags = append(batch.cards[index].TertiaryTags, topic)
		case "WARNING":
			batch.cards[index].Warnings = append(batch.cards[index].Warnings, Warning{
				Name: tag.Name, Description: tag.Description,
			})
		default:
			return internalError(errors.New("tag has unsupported role"), "map site card tags")
		}
	}
	return nil
}

func attachSiteCardFeeds(
	ctx context.Context, queries CardFeedQueries,
	batch siteCardBatch,
) error {
	feeds, err := queries.ListDefaultPublicSiteFeedsBySiteIDs(ctx, batch.siteIDs)
	if err != nil {
		return internalError(err, "list site card feeds")
	}
	for _, feed := range feeds {
		index, exists := batch.cardIndex[feed.SiteID]
		address, addressExists := batch.addresses[feed.SiteID]
		if !exists || !addressExists {
			return internalError(errors.New("feed references an unexpected site"), "map site card feeds")
		}
		locationURL, locationErr := address.LocationURL(
			locationFromValues(feed.LocationType, feed.UrlRef, feed.ExternalUrl),
		)
		if locationErr != nil {
			return internalError(locationErr, "map site card feed")
		}
		batch.cards[index].DefaultFeed = &HomeSiteFeed{
			Name: feed.Name, URL: locationURL, Format: feed.Format,
		}
	}
	return nil
}

func attachSiteCardSitemaps(
	ctx context.Context, queries CardSitemapQueries,
	batch siteCardBatch,
) error {
	sitemaps, err := queries.ListPublicSitemapsBySiteIDs(ctx, batch.siteIDs)
	if err != nil {
		return internalError(err, "list site card sitemaps")
	}
	for _, sitemap := range sitemaps {
		index, exists := batch.cardIndex[sitemap.SiteID]
		address, addressExists := batch.addresses[sitemap.SiteID]
		if !exists || !addressExists {
			return internalError(
				errors.New("sitemap references an unexpected site"),
				"map site card sitemaps",
			)
		}
		locationURL, locationErr := address.LocationURL(
			locationFromValues(sitemap.LocationType, sitemap.UrlRef, sitemap.ExternalUrl),
		)
		if locationErr != nil {
			return internalError(locationErr, "map site card sitemap")
		}
		batch.cards[index].SitemapURL = &locationURL
	}
	return nil
}
