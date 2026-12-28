package siteaudit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type annotationFilter struct {
	Status   string
	Query    string
	Page     int32
	Mode     string
	Progress string
}

func (repo *Repository) annotationSites(ctx context.Context, filter annotationFilter) (annotationPage[AnnotationSite], error) {
	if address, err := site.NormalizeAddress(filter.Query); err == nil {
		filter.Query = address.CanonicalURL()
	}
	page := annotationPage[AnnotationSite]{Page: filter.Page, PageSize: annotationPageSize}
	tx, err := repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return page, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	queries := repo.queries.WithTx(tx)
	rows, err := queries.ListAnnotationSites(ctx, dbgen.ListAnnotationSitesParams{
		BlogStatus: filter.Status, QueryText: filter.Query, PageSize: page.PageSize, PageOffset: (page.Page - 1) * page.PageSize,
		Mode: filter.Mode, Progress: filter.Progress,
	})
	if err != nil {
		return page, err
	}
	page.Total, err = queries.CountAnnotationSites(ctx, dbgen.CountAnnotationSitesParams{
		BlogStatus: filter.Status, QueryText: filter.Query,
		Mode: filter.Mode, Progress: filter.Progress,
	})
	if err != nil {
		return page, err
	}
	page.Items = make([]AnnotationSite, 0, len(rows))
	for _, row := range rows {
		item := annotationSite(row)
		item.Blocker = blocker(row.Blocker, row.Visibility)
		page.Items = append(page.Items, item)
	}
	return page, tx.Commit(ctx)
}

func annotationSite(row dbgen.ListAnnotationSitesRow) AnnotationSite {
	return AnnotationSite{
		ShortID: row.ShortID, Name: row.Name, URL: row.Scheme + "://" + row.NormalizedHost + row.BasePath,
		BlogStatus: site.BlogStatus(row.BlogStatus), Revision: row.Revision, UpdatedAt: row.UpdatedAt.Time, PendingAuditID: row.PendingAuditID,
		IsAIOperated: row.IsAiOperated, QuickAnnotated: row.BlogStatus != string(site.BlogUnreviewed),
		FriendsAnnotated: row.FriendsAnnotated, BasicAnnotated: row.BasicAnnotated,
	}
}

func annotationURL(row dbgen.GetSiteByIDRow) string {
	return row.Scheme + "://" + row.NormalizedHost + row.BasePath
}

func annotationNotFound() error {
	return newServiceError("site_not_found", http.StatusNotFound, "the site was not found")
}

func (repo *Repository) annotationDetail(ctx context.Context, shortID string) (AnnotationDetail, error) {
	tx, err := repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return AnnotationDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repo.queries.WithTx(tx)
	row, err := q.GetSiteByShortID(ctx, shortID)
	if isNotFound(err) {
		return AnnotationDetail{}, annotationNotFound()
	}
	if err != nil {
		return AnnotationDetail{}, err
	}
	detail, err := loadAnnotation(ctx, q, dbgen.GetSiteByIDRow(row))
	if err != nil {
		return AnnotationDetail{}, err
	}
	return detail, tx.Commit(ctx)
}

func (repo *Repository) annotationHistory(ctx context.Context, shortID string, pageNumber int32) (annotationPage[AnnotationHistory], error) {
	page := annotationPage[AnnotationHistory]{Page: pageNumber, PageSize: annotationPageSize}
	tx, err := repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return page, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repo.queries.WithTx(tx)
	row, err := q.GetRegistrySiteByShortID(ctx, shortID)
	if isNotFound(err) {
		return page, annotationNotFound()
	}
	if err != nil {
		return page, err
	}
	entries, err := q.ListSiteAnnotationHistory(ctx, dbgen.ListSiteAnnotationHistoryParams{
		SiteID: row.ID, PageSize: page.PageSize, PageOffset: (page.Page - 1) * page.PageSize,
	})
	if err != nil {
		return page, err
	}
	page.Total, err = q.CountSiteAnnotationHistory(ctx, row.ID)
	if err != nil {
		return page, err
	}
	page.Items = make([]AnnotationHistory, 0, len(entries))
	for _, entry := range entries {
		id, idErr := uuidString(entry.ID)
		if idErr != nil {
			return page, idErr
		}
		var auditID string
		if entry.SiteAuditID.Valid {
			auditID, idErr = uuidString(entry.SiteAuditID)
			if idErr != nil {
				return page, idErr
			}
		}
		page.Items = append(page.Items, AnnotationHistory{
			ID: id, ActorName: entry.ActorName, CreatedAt: entry.CreatedAt.Time, Revision: entry.SiteRevision,
			AuditID: auditID, Reason: stringValue(entry.Reason), Source: entry.Source,
			Before: entry.BeforeSnapshot, After: entry.AfterSnapshot,
		})
	}
	return page, tx.Commit(ctx)
}

func loadAnnotation(ctx context.Context, q *dbgen.Queries, row dbgen.GetSiteByIDRow) (AnnotationDetail, error) {
	feeds, err := q.ListSiteFeeds(ctx, row.ID)
	if err != nil {
		return AnnotationDetail{}, err
	}
	snapshot, err := loadSnapshotFromRows(ctx, q, row, feeds)
	if err != nil {
		return AnnotationDetail{}, err
	}
	pending, err := q.AnnotationPendingAudit(ctx, dbgen.AnnotationPendingAuditParams{SiteID: row.ID, Host: row.NormalizedHost})
	if err != nil {
		return AnnotationDetail{}, err
	}
	outgoing, err := q.ListRecordedOutgoingLinks(ctx, row.ID)
	if err != nil {
		return AnnotationDetail{}, err
	}
	incoming, err := q.ListRecordedIncomingLinks(ctx, row.NormalizedHost)
	if err != nil {
		return AnnotationDetail{}, err
	}
	control, err := q.SiteControl(ctx, row.ID)
	if err != nil {
		return AnnotationDetail{}, err
	}
	detail, err := mapAnnotation(row, snapshot, feeds, pending, outgoing, incoming)
	if err != nil {
		return AnnotationDetail{}, err
	}
	detail.Blocker = blocker(control.Blocker, row.Visibility)
	if detail.NonBlogReference != nil {
		detail.NonBlogReference.EligibleOutgoing = []AnnotationOutgoing{}
		for _, archived := range detail.NonBlogReference.Outgoing {
			var target dbgen.GetSiteByIDRow
			var lookupErr error
			if archived.TargetSite != nil && archived.TargetSite.ShortID != "" {
				found, err := q.GetSiteByShortID(ctx, archived.TargetSite.ShortID)
				target, lookupErr = dbgen.GetSiteByIDRow(found), err
			} else {
				found, err := q.GetSiteByHost(ctx, archived.TargetHost)
				target, lookupErr = dbgen.GetSiteByIDRow(found), err
			}
			if isNotFound(lookupErr) {
				continue
			}
			if lookupErr != nil {
				return AnnotationDetail{}, lookupErr
			}
			if target.BlogStatus != string(site.BlogConfirmed) || target.ID == row.ID {
				continue
			}
			archived.TargetHost = target.NormalizedHost
			archived.TargetURL = annotationURL(target)
			archived.TargetSite = &AnnotationFriendSite{ShortID: target.ShortID, Name: target.Name, Summary: target.Summary, URL: annotationURL(target), BlogStatus: site.BlogConfirmed}
			detail.NonBlogReference.EligibleOutgoing = append(detail.NonBlogReference.EligibleOutgoing, archived)
		}
	}
	return detail, nil
}

func mapAnnotation(
	row dbgen.GetSiteByIDRow, snapshot Snapshot, feeds []dbgen.BlogSiteFeed, pending string,
	outgoing []dbgen.ListRecordedOutgoingLinksRow, incoming []dbgen.ListRecordedIncomingLinksRow,
) (AnnotationDetail, error) {
	detail := AnnotationDetail{
		AnnotationSite: annotationSite(dbgen.ListAnnotationSitesRow{
			ShortID: row.ShortID, Name: row.Name, Scheme: row.Scheme, NormalizedHost: row.NormalizedHost,
			BasePath: row.BasePath, BlogStatus: row.BlogStatus, Revision: row.Revision, UpdatedAt: row.UpdatedAt,
			PendingAuditID: pending, IsAiOperated: row.IsAiOperated, FriendsAnnotated: row.FriendsAnnotated,
			BasicAnnotated: row.BasicAnnotated,
		}), Summary: row.Summary, AccessScope: row.AccessScope, Visibility: row.Visibility,
		TagCascadeID: snapshot.TagCascadeID, Resources: snapshot.Resources,
		Tags: make([]AnnotationTag, 0, len(snapshot.Tags)), Components: make([]AnnotationComponent, 0, len(snapshot.Components)),
		Program: make([]ComponentSnapshot, 0, 1), ProgramDependencies: snapshot.ProgramDependencies,
		Feeds: make([]AnnotationFeed, 0, len(snapshot.Feeds)), Outgoing: make([]AnnotationOutgoing, 0, len(outgoing)),
		Incoming: make([]AnnotationIncoming, 0, len(incoming)),
	}
	if len(row.NonBlogReference) != 0 {
		if err := json.Unmarshal(row.NonBlogReference, &detail.NonBlogReference); err != nil {
			return AnnotationDetail{}, fmt.Errorf("decode non-blog annotation reference: %w", err)
		}
	}
	for _, tag := range snapshot.Tags {
		detail.Tags = append(detail.Tags, AnnotationTag{AnnotationSelection: AnnotationSelection{ID: tag.ID, Role: tag.Role}, Name: tag.Name, Description: tag.Description, Level: tag.Level})
	}
	for _, component := range snapshot.Components {
		detail.Components = append(detail.Components, AnnotationComponent{AnnotationSelection: AnnotationSelection{ID: component.ID, Role: component.Role}, Name: component.Name})
		if component.Role == "SITE_PROGRAM" {
			detail.Program = append(detail.Program, component)
		}
	}
	for index, feed := range snapshot.Feeds {
		detail.Feeds = append(detail.Feeds, AnnotationFeed{
			FeedInput: FeedInput{Name: feed.Name, URL: feed.URL, Format: feed.Format, IsDefault: feed.IsDefault},
			ID:        feed.ID, IsEnabled: feeds[index].IsEnabled,
		})
	}
	outgoingVersion := make([]annotationOutgoingVersion, 0, len(outgoing))
	for _, link := range outgoing {
		var target *AnnotationFriendSite
		if len(link.TargetSite) > 0 {
			if err := json.Unmarshal(link.TargetSite, &target); err != nil {
				return AnnotationDetail{}, fmt.Errorf("decode recorded friend site: %w", err)
			}
		}
		input := AnnotationFriendInput{TargetURL: link.TargetUrl, LinkStatus: link.LinkStatus}
		detail.Outgoing = append(detail.Outgoing, AnnotationOutgoing{
			AnnotationFriendInput: input, TargetHost: link.TargetHost, TargetSite: target,
		})
		outgoingVersion = append(outgoingVersion, annotationOutgoingVersion{input, link.TargetHost, link.UpdatedAtMs})
	}
	incomingVersion := make([]annotationIncomingVersion, 0, len(incoming))
	for _, link := range incoming {
		detail.Incoming = append(detail.Incoming, AnnotationIncoming{
			SourceShortID: link.SourceShortID, SourceName: link.SourceName, SourceURL: link.SourceUrl, LinkStatus: link.LinkStatus,
			SourceSummary: link.SourceSummary, SourceBlogStatus: site.BlogStatus(link.SourceBlogStatus),
		})
		incomingVersion = append(incomingVersion, annotationIncomingVersion{link.SourceShortID, link.LinkStatus})
	}
	encoded, err := json.Marshal(annotationFriendVersion{outgoingVersion, incomingVersion})
	if err != nil {
		return AnnotationDetail{}, err
	}
	version := sha256.Sum256(encoded)
	detail.FriendVersion = hex.EncodeToString(version[:])
	return detail, nil
}

type annotationFriendVersion struct {
	Outgoing []annotationOutgoingVersion
	Incoming []annotationIncomingVersion
}

type annotationOutgoingVersion struct {
	AnnotationFriendInput
	TargetHost  string
	UpdatedAtMS int64
}

type annotationIncomingVersion struct {
	SourceShortID string
	LinkStatus    string
}

func (repo *Repository) annotationStats(ctx context.Context, actorIDText string) (AnnotationStats, error) {
	actorID, err := parseUUID(actorIDText)
	if err != nil {
		return AnnotationStats{}, err
	}
	tx, err := repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return AnnotationStats{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repo.queries.WithTx(tx)
	statusCounts, err := q.GetAnnotationStatusCounts(ctx)
	if err != nil {
		return AnnotationStats{}, err
	}
	actorCounts, err := q.GetActorAnnotationCounts(ctx, actorID)
	if err != nil {
		return AnnotationStats{}, err
	}
	return AnnotationStats{
		Total:               statusCounts.Total,
		Annotated:           statusCounts.QuickCompleted,
		InvalidURLCount:     statusCounts.InvalidUrlCount,
		Unreviewed:          statusCounts.Unreviewed,
		Blog:                statusCounts.Blog,
		Hybrid:              statusCounts.Hybrid,
		NonBlog:             statusCounts.NonBlog,
		ActorAnnotated:      actorCounts.AnnotatedSites,
		ActorTodayAnnotated: actorCounts.TodayAnnotatedSites,
		Stages: AnnotationStages{
			Quick:   AnnotationStageCount{Pending: statusCounts.Total - statusCounts.QuickCompleted - statusCounts.QuickBlocked, Blocked: statusCounts.QuickBlocked, Completed: statusCounts.QuickCompleted},
			Friends: AnnotationStageCount{Pending: statusCounts.Blog - statusCounts.FriendsCompleted - statusCounts.FriendsBlocked, Blocked: statusCounts.FriendsBlocked, Completed: statusCounts.FriendsCompleted},
			Basic:   AnnotationStageCount{Pending: statusCounts.Blog - statusCounts.BasicCompleted - statusCounts.BasicBlocked, Blocked: statusCounts.BasicBlocked, Completed: statusCounts.BasicCompleted},
		},
	}, tx.Commit(ctx)
}

func (repo *Repository) nextAnnotation(ctx context.Context, mode, excludeShortID string) (AnnotationNext, error) {
	shortID, err := repo.queries.PickNextAnnotationSite(ctx, dbgen.PickNextAnnotationSiteParams{Mode: mode, ExcludeShortID: excludeShortID})
	if isNotFound(err) {
		return AnnotationNext{}, nil
	}
	if err != nil {
		return AnnotationNext{}, err
	}
	return AnnotationNext{ShortID: shortID}, nil
}
