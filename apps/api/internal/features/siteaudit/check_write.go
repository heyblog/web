package siteaudit

import (
	"context"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (plan checkPlan) save(ctx context.Context, tx pgx.Tx, choices map[string]string) (pgtype.UUID, error) {
	id := plan.source.row.ID
	q := dbgen.New(tx)
	m := plan.preview.Merged
	switch plan.kind {
	case "SITE_INVALID":
		_, err := tx.Exec(ctx, `UPDATE site_registry.sites SET blog_status='URL_INVALID' WHERE id=$1`, id)
		return id, err
	case "SITE_ADDRESS":
		_, err := tx.Exec(ctx, `UPDATE site_registry.sites SET scheme=$2,base_path=$3 WHERE id=$1`, id, plan.address.Scheme, plan.address.BasePath)
		if err != nil {
			return id, err
		}
		// Keep feed IDs and their history, including external-to-relative moves.
		w := annotationWrite{q: q, row: plan.source.row}
		next, err := w.prepareLocations(m.Feeds, m.Resources, plan.address)
		if err != nil {
			return id, err
		}
		for i, feed := range next.feeds {
			if m.Feeds[i].URL == plan.preview.Source.Feeds[i].URL {
				continue
			}
			tag, err := tx.Exec(ctx, "UPDATE blog.site_feeds SET location_type=$3,url_ref=$4,external_url=$5,url_key=$6 WHERE site_id=$1 AND id=$2", id, m.Feeds[i].ID, feed.LocationType, feed.UrlRef, feed.ExternalUrl, feed.UrlKey)
			if err != nil {
				return id, err
			}
			if tag.RowsAffected() != 1 {
				return id, checkConflict()
			}
		}
		stored, err := q.ListSiteResources(ctx, id)
		if err != nil {
			return id, err
		}
		return id, w.applyResources(ctx, stored, next.resources)
	}
	dest := plan.target.row.ID
	address, err := site.NormalizeAddress(m.URL)
	if err != nil {
		return dest, checkInvalid()
	}
	if !dest.Valid {
		short, e := site.NewShortID()
		if e != nil {
			return dest, e
		}
		status := m.Classification
		if status == "" {
			status = "UNREVIEWED"
		}
		err = tx.QueryRow(ctx, `INSERT INTO site_registry.sites(short_id,scheme,normalized_host,base_path,blog_status)
 VALUES($1,$2,$3,$4,$5) RETURNING id`, short, address.Scheme, address.NormalizedHost, address.BasePath, status).Scan(&dest)
		if err != nil {
			return dest, err
		}
		plan.target.row, err = q.GetSiteByID(ctx, dest)
		if err != nil {
			return dest, err
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE site_registry.sites SET revision=revision+1,scheme=$2,base_path=$3,blog_status=$4 WHERE id=$1`, dest, address.Scheme, address.BasePath, m.Classification)
		if err != nil {
			return dest, err
		}
	}
	if err = plan.target.saveProfile(ctx, q, m, address); err != nil {
		return dest, err
	}
	if err = q.InvalidateSiteClaims(ctx, id); err != nil {
		return dest, err
	}
	if _, err = tx.Exec(ctx, `UPDATE site_registry.sites SET monitoring_generation=monitoring_generation+1,visibility='HIDDEN',visibility_reason='已重定向',revision=revision+1 WHERE id=$1`, id); err != nil {
		return dest, err
	}
	if m.Classification == "BLOG" {
		_, err = tx.Exec(ctx, `SELECT site_relations.redirect_friends($1,$2,$3::jsonb)`, id, dest, choices)
	}
	return dest, err
}

// Use annotation association writers without marking any review stage complete.
// SaveSiteProfile writes an immutable prefill for non-blog registry parents.
func (c checkRecord) saveProfile(ctx context.Context, q *dbgen.Queries, m checkProfile, address site.Address) error {
	w := annotationWrite{q: q, row: c.row}
	if m.Category != "" {
		w.patch.TagCascadeID = &m.Category
	}
	w.patch.Tags = []AnnotationTagInput{}
	for _, tag := range m.Tags {
		w.patch.Tags = append(w.patch.Tags, AnnotationTagInput{ID: tag.ID, Role: tag.Role})
	}
	w.patch.Components = []AnnotationSelection{}
	for _, v := range m.Components {
		w.patch.Components = append(w.patch.Components, v.AnnotationSelection)
	}
	w.patch.Feeds = append([]AnnotationFeed{}, m.Feeds...)
	w.patch.Resources = append([]ResourceInput{}, m.Resources...)
	var tags []annotationTagChange
	var err error
	cascade := c.row.TagCascadeID
	if m.Category != "" || len(m.Tags) > 0 {
		cascade, tags, err = w.prepareTags(ctx, c.detail)
		if err != nil {
			return err
		}
		if err = w.removeChangedTags(ctx, tags); err != nil {
			return err
		}
	}
	if err = q.SaveSiteProfile(ctx, dbgen.SaveSiteProfileParams{SiteID: c.row.ID, Name: m.Name, Summary: m.Summary, TagCascadeID: cascade, IsAiOperated: m.AI != nil && *m.AI}); err != nil {
		return err
	}
	if err = w.addChangedTags(ctx, tags); err != nil {
		return err
	}
	if err = w.applyComponents(ctx, c.detail); err != nil {
		return err
	}
	return w.saveLocations(ctx, c.detail, address)
}
