package siteaudit

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type annotationTargetQuery struct {
	ShortID string `path:"shortId"`
	Query   string `query:"q" minLength:"1" maxLength:"2048" required:"true"`
}

type annotationTargetResults struct {
	Items         []AnnotationFriendSite `json:"items"`
	ExternalURL   string                 `json:"external_url,omitempty"`
	PendingCreate bool                   `json:"pending_create"`
}

func friendTarget(row dbgen.AnnotationFriendTargetsRow) AnnotationFriendSite {
	t := AnnotationFriendSite{ShortID: row.ShortID, Name: row.Name, Summary: row.Summary, URL: row.Url, BlogStatus: site.BlogStatus(row.BlogStatus)}
	switch {
	case row.Redirected:
		t.Blocker = "redirected"
	case row.Visibility == "REMOVED":
		t.Blocker = "removed"
	case row.PendingDelete:
		t.Blocker = "pending_delete"
	case t.BlogStatus != site.BlogConfirmed:
		t.Blocker = strings.ToLower(row.BlogStatus)
	}
	return t
}

// Resolve the entire hostname independently of fuzzy matches. Only a valid
// address absent from the registry may be offered as an external link.
func (repo *Repository) annotationTargets(ctx context.Context, input annotationTargetQuery) (annotationTargetResults, error) {
	out := annotationTargetResults{Items: []AnnotationFriendSite{}}
	term := strings.TrimSpace(input.Query)
	if term == "" {
		return out, invalidAnnotation("a search term is required")
	}
	raw := term
	if !strings.Contains(term, "://") && strings.Contains(term, ".") {
		raw = "https://" + term
	}
	address, err := site.NormalizeAddress(raw)
	if err != nil || len(address.CanonicalURL()) > 2048 {
		address = site.Address{}
	}
	tx, err := repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repo.queries.WithTx(tx)
	source, err := q.GetRegistrySiteByShortID(ctx, input.ShortID)
	if isNotFound(err) {
		return out, annotationNotFound()
	}
	if err != nil {
		return out, err
	}
	hosts, err := q.SearchAnnotationFriendHosts(ctx, dbgen.SearchAnnotationFriendHostsParams{Term: term, Host: address.NormalizedHost})
	if err != nil {
		return out, err
	}
	rows, err := q.AnnotationFriendTargets(ctx, dbgen.AnnotationFriendTargetsParams{Hosts: hosts})
	if err != nil {
		return out, err
	}
	targets := make(map[string]AnnotationFriendSite, len(rows))
	for _, row := range rows {
		t := friendTarget(row)
		if row.ShortID == source.ShortID {
			t.Blocker = "self"
		}
		targets[row.NormalizedHost] = t
	}
	for _, host := range hosts {
		out.Items = append(out.Items, targets[host])
	}
	if _, found := targets[address.NormalizedHost]; !found && address.NormalizedHost != "" {
		out.ExternalURL = address.CanonicalURL()
		pending, err := q.AnnotationPendingAudit(ctx, dbgen.AnnotationPendingAuditParams{Host: address.NormalizedHost})
		if err != nil {
			return out, err
		}
		out.PendingCreate = pending != ""
	}
	return out, tx.Commit(ctx)
}

func resolveAnnotationTargets(ctx context.Context, q *dbgen.Queries, detail *AnnotationDetail) error {
	var lookup dbgen.AnnotationFriendTargetsParams
	for _, link := range detail.Outgoing {
		lookup.Hosts = append(lookup.Hosts, link.TargetHost)
	}
	ref := detail.NonBlogReference
	if ref != nil {
		ref.EligibleOutgoing = []AnnotationOutgoing{}
		for _, link := range ref.Outgoing {
			if link.TargetSite != nil && link.TargetSite.ShortID != "" {
				lookup.ShortIds = append(lookup.ShortIds, link.TargetSite.ShortID)
			} else {
				lookup.Hosts = append(lookup.Hosts, link.TargetHost)
			}
		}
	}
	if len(lookup.Hosts)+len(lookup.ShortIds) == 0 {
		return nil
	}
	rows, err := q.AnnotationFriendTargets(ctx, lookup)
	if err != nil {
		return err
	}
	byID := make(map[string]string, len(rows))
	byHost := make(map[string]*AnnotationFriendSite, len(rows))
	for _, row := range rows {
		t := friendTarget(row)
		byID[t.ShortID] = row.NormalizedHost
		byHost[row.NormalizedHost] = &t
	}
	for i, link := range detail.Outgoing {
		detail.Outgoing[i].TargetSite = byHost[link.TargetHost]
	}
	if ref == nil {
		return nil
	}
	for i, link := range ref.Outgoing {
		host := link.TargetHost
		if link.TargetSite != nil && link.TargetSite.ShortID != "" {
			host = byID[link.TargetSite.ShortID]
		}
		target := byHost[host]
		switch {
		case target == nil:
			continue
		case target.ShortID == detail.ShortID:
			ref.Outgoing[i].RestoreBlocker = "self"
			continue
		case target.Blocker != "":
			ref.Outgoing[i].RestoreBlocker = target.Blocker
			continue
		}
		link.TargetHost, link.TargetURL, link.TargetSite = host, target.URL, target
		ref.EligibleOutgoing = append(ref.EligibleOutgoing, link)
	}
	return nil
}
