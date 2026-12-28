package taxonomy

import (
	"context"
	"fmt"

	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type affectedSite struct {
	ID       pgtype.UUID
	Revision int64
	Owned    bool
	Pending  bool
	Removed  bool
	before   []byte
}

// Preview and commit bind to the same revisions and control flags. Unlike a
// single-site edit this operation is allowed to cross ownership boundaries.
func siteImpact(ctx context.Context, tx pgx.Tx, p *changePlan, apply bool) ([]affectedSite, error) {
	var ids []string
	for _, o := range p.Graph.Objects {
		if o.Scope == "SITE" && p.Affected[objectKey(o)] {
			ids = append(ids, o.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT s.id,s.revision,EXISTS(SELECT FROM site_relations.site_ownerships o WHERE o.site_id=s.id),
 directory.site_blocker(s.id,s.normalized_host)='pending',s.visibility='REMOVED'
 FROM site_registry.sites s WHERE s.id=ANY($1::uuid[]) ORDER BY s.id FOR UPDATE`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sites := make([]affectedSite, 0, len(ids))
	for rows.Next() {
		var item affectedSite
		if err = rows.Scan(&item.ID, &item.Revision, &item.Owned, &item.Pending, &item.Removed); err != nil {
			return nil, err
		}
		if item.Owned {
			p.OwnedSites++
		}
		if item.Removed {
			p.RemovedSites++
		}
		if item.Pending {
			p.PendingSites++
		}
		sites = append(sites, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	p.Fingerprint, err = digest([]any{p.Fingerprint, sites})
	if err != nil || !apply {
		return sites, err
	}
	q := dbgen.New(tx)
	for i := range sites {
		sites[i].before, err = q.CaptureSiteChange(ctx, sites[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return sites, nil
}
func applyBatch(ctx context.Context, tx pgx.Tx, p changePlan, sites []affectedSite, input ChangeInput) error {
	if err := applyPlan(ctx, tx, p); err != nil {
		return err
	}
	if len(sites) == 0 {
		return nil
	}
	var actor, batch pgtype.UUID
	if err := tx.QueryRow(ctx, "SELECT NULLIF($1::text,'')::uuid,uuidv7()", input.actorID).Scan(&actor, &batch); err != nil {
		return err
	}
	q := dbgen.New(tx)
	reason := fmt.Sprintf("标签治理 %s：%s → %s %s %s", input.Kind, input.SourceID, input.TargetID, input.PrimaryID, input.SecondaryID)
	for _, v := range sites {
		if err := q.RecordSiteChange(ctx, dbgen.RecordSiteChangeParams{ActorID: actor, SiteID: v.ID, Kind: "TAXONOMY", Reason: reason, BatchID: batch, BeforeState: v.before}); err != nil {
			return err
		}
	}
	return nil
}
