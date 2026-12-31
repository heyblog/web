package siteaudit

import (
	"context"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/google/uuid"
)

// Rebuild addresses against the new origin, preserving genuinely external
// locations and query parameters. Unlike a redirect this is an in-place edit.
func (plan *editPlan) resolveLocations(ctx context.Context, address site.Address) error {
	w := plan.write
	m := &plan.preview.Merged
	next, err := w.planLocations(ctx, plan.record.detail, address)
	if err != nil {
		return err
	}
	m.Feeds = next.inputs
	seen := map[string]bool{}
	for i, f := range next.feeds {
		feed := &m.Feeds[i]
		if feed.ID == "" {
			for _, old := range next.priorFeeds {
				if f.UrlKey == old.UrlKey {
					return invalidAnnotationField("missing_feed_id", "keep the ID of an existing feed")
				}
			}
		} else {
			if seen[feed.ID] || originalFeedURL(plan.record.detail, feed.ID) == "" {
				return invalidAnnotationField("invalid_feed_id", "select a distinct feed from this site")
			}
			seen[feed.ID] = true
		}
		feed.Name, feed.Format = f.Name, f.Format
		feed.URL, err = address.LocationURL(site.Location{Type: f.LocationType, URLRef: stringValue(f.UrlRef), ExternalURL: stringValue(f.ExternalUrl)})
		if err != nil {
			return checkInvalid()
		}
	}
	m.Resources = []ResourceInput{}
	for _, r := range next.resources {
		url, err := address.LocationURL(site.Location{Type: r.LocationType, URLRef: stringValue(r.UrlRef), ExternalURL: stringValue(r.ExternalUrl)})
		if err != nil {
			return checkInvalid()
		}
		m.Resources = append(m.Resources, ResourceInput{Kind: r.Kind, URL: url})
	}
	return nil
}

// Free changed keys before swapping URLs or the default. Only explicitly
// removed subscriptions are deleted, keeping documents and articles linked.
func (w annotationWrite) saveCheckFeeds(ctx context.Context, prior []dbgen.BlogSiteFeed, feeds []AnnotationFeed, next []dbgen.UpsertSiteFeedParams) error {
	desired := map[string]dbgen.UpsertSiteFeedParams{}
	for i, f := range feeds {
		if f.ID != "" {
			desired[f.ID] = next[i]
		}
	}
	for _, old := range prior {
		want, ok := desired[old.ID.String()]
		if !ok {
			if err := w.q.DeleteSiteFeed(ctx, dbgen.DeleteSiteFeedParams{SiteID: w.row.ID, ID: old.ID}); err != nil {
				return err
			}
			continue
		}
		if want.UrlKey != old.UrlKey || old.IsDefault && !want.IsDefault {
			tmp := "https://check-relocation.invalid/" + uuid.NewString()
			if _, err := w.feedTx.Exec(ctx, `UPDATE blog.site_feeds SET location_type='EXTERNAL',url_ref=NULL,external_url=$3,url_key=$3,is_default=false WHERE site_id=$1 AND id=$2`, w.row.ID, old.ID, tmp); err != nil {
				return err
			}
		} else if old.Name == want.Name && old.Format == want.Format && old.IsDefault == want.IsDefault && old.IsEnabled == want.IsEnabled {
			delete(desired, old.ID.String())
		}
	}
	for i, f := range feeds {
		if f.ID == "" {
			if _, err := w.q.UpsertSiteFeed(ctx, next[i]); err != nil {
				return err
			}
			continue
		}
		v, ok := desired[f.ID]
		if !ok {
			continue
		}
		tag, err := w.feedTx.Exec(ctx, `UPDATE blog.site_feeds SET name=$3,location_type=$4,url_ref=$5,external_url=$6,url_key=$7,format=$8,is_enabled=$9,is_default=$10 WHERE site_id=$1 AND id=$2`, w.row.ID, f.ID, v.Name, v.LocationType, v.UrlRef, v.ExternalUrl, v.UrlKey, v.Format, v.IsEnabled, v.IsDefault)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return checkConflict()
		}
	}
	return nil
}
