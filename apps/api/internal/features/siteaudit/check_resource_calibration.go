package siteaudit

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/apikey"
	dbgen "heyblog-api/internal/infrastructure/database/gen"

	"github.com/jackc/pgx/v5"
)

// Ledger snapshots use database column names, not annotation DTOs.
type resourceLedger struct {
	Profile struct {
		Scheme string `json:"scheme"`
		Host   string `json:"normalized_host"`
		Path   string `json:"base_path"`
	} `json:"profile"`
	Feeds       []ledgerLocation `json:"feeds"`
	Resources   []ledgerLocation `json:"resources"`
	Destination json.RawMessage  `json:"destination"`
}
type ledgerLocation struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Format   string `json:"format"`
	Enabled  bool   `json:"is_enabled"`
	Default  bool   `json:"is_default"`
	Type     string `json:"location_type"`
	Ref      string `json:"url_ref"`
	External string `json:"external_url"`
}

func (s resourceLedger) address() (site.Address, error) {
	return site.NormalizeAddress(s.Profile.Scheme + "://" + s.Profile.Host + s.Profile.Path)
}
func (l ledgerLocation) url(a site.Address) (string, error) {
	return a.LocationURL(site.Location{Type: l.Type, URLRef: l.Ref, ExternalURL: l.External})
}

type ResourceCorrectionRequest struct {
	Original checkDecision `json:"original"`
}
type ResourceCorrectionDecision struct {
	Original checkDecision `json:"original"`
	Revision string        `json:"revision" minLength:"1"`
}
type resourceCorrectionDelta struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Before string `json:"beforeUrl"`
	After  string `json:"afterUrl"`
}
type resourceCorrectionPreview struct {
	Key      string                    `json:"key"`
	TargetID string                    `json:"targetId"`
	URL      string                    `json:"url"`
	Status   string                    `json:"status"`
	Revision string                    `json:"revision"`
	Changes  []resourceCorrectionDelta `json:"changes"`
}
type resourceCorrectionPlan struct {
	preview resourceCorrectionPreview
	target  checkRecord
}

// Recover the selected resource's original path. Ambiguous provenance cannot be
// resolved by the caller supplying a replacement URL.
func originalResourceURL(item ledgerLocation, before, target resourceLedger, after site.Address, field, choice string, sameSite bool) (string, bool) {
	sources := []resourceLedger{before, target}
	if sameSite || choice == "source" {
		sources = []resourceLedger{before}
	} else if choice == "target" {
		sources = []resourceLedger{target}
	}
	actual, err := item.url(after)
	if err != nil {
		return "", false
	}
	candidates := map[string]bool{}
	for _, s := range sources {
		a, err := s.address()
		if err != nil {
			continue
		}
		entries := s.Feeds
		if field == "resources" {
			entries = s.Resources
		}
		for _, old := range entries {
			if field == "resources" {
				if old.Kind != item.Kind {
					continue
				}
			} else if old.Name != item.Name || old.Format != item.Format || old.Enabled != item.Enabled || old.Default != item.Default {
				continue
			}
			raw, err := old.url(a)
			if err != nil {
				continue
			}
			moved, ok := checkLocation(raw, a, after)
			if !ok {
				continue
			}
			// Recognize the former prefix-remapping policy as well as preserved URLs.
			loc, err := site.NormalizeLocation(raw, a, false)
			if err != nil {
				continue
			}
			legacy := raw
			if loc.Type == "RELATIVE" {
				prefix := strings.TrimSuffix(a.BasePath, "/") + "/"
				if strings.HasPrefix(loc.URLRef, prefix) {
					loc.URLRef = strings.TrimSuffix(after.BasePath, "/") + "/" + strings.TrimPrefix(loc.URLRef, prefix)
				}
				legacy, _ = after.LocationURL(loc)
			}
			if old.ID == item.ID || actual == raw || actual == moved || actual == legacy {
				candidates[raw] = true
			}
		}
	}
	// Different old origins with the same path produce the same correction.
	desired := map[string]bool{}
	for raw := range candidates {
		a, _ := before.address()
		if u, ok := checkLocation(raw, a, after); ok {
			desired[u] = true
		}
	}
	if len(desired) != 1 {
		return "", false
	}
	for u := range desired {
		return u, true
	}
	return "", false
}

func prepareResourceCorrection(ctx context.Context, tx pgx.Tx, d checkDecision, write bool) (resourceCorrectionPlan, error) {
	p := resourceCorrectionPlan{preview: resourceCorrectionPreview{Key: d.Key, Status: "snapshot_unavailable", Changes: []resourceCorrectionDelta{}}}
	var beforeRaw, afterRaw []byte
	var kind string
	var rec storedCheck
	err := tx.QueryRow(ctx, `SELECT before_state,after_state,kind,after_state->'check' FROM site_review.site_changes c
 WHERE batch_id=$1 AND kind IN ('SITE_ADDRESS','SITE_REDIRECT') AND after_state->'check'->>'client'=$2
 AND NOT EXISTS(SELECT FROM site_review.site_changes u WHERE u.reverts=c.id)`, d.Key, apikey.CurrentPrincipal(ctx).ClientID).Scan(&beforeRaw, &afterRaw, &kind, &rec)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, checkConflict()
	}
	if err != nil {
		return p, err
	}
	if d.Action != "redirect" || rec.Digest != checkDigest(d) {
		return p, checkConflict()
	}
	id, err := parseUUID(rec.TargetID)
	if err != nil {
		return p, checkConflict()
	}
	q := dbgen.New(tx)
	if write {
		if _, err = tx.Exec(ctx, `SELECT id FROM site_registry.sites WHERE id=$1 FOR UPDATE`, id); err != nil {
			return p, err
		}
	}
	p.target, err = loadCheck(ctx, q, id)
	if err != nil {
		return p, err
	}
	p.preview.TargetID, p.preview.URL = id.String(), p.target.detail.URL
	var done bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM site_review.site_changes WHERE kind='CHECK_RESOURCES' AND batch_id=$1 AND after_state->'check'->>'client'=$2)`, d.Key, apikey.CurrentPrincipal(ctx).ClientID).Scan(&done); err != nil {
		return p, err
	}
	if done {
		p.preview.Status = "applied"
		return p, nil
	}
	if p.target.detail.Blocker != "" || p.target.row.Redirected || p.target.row.BlogStatus != "BLOG" {
		p.preview.Status = "blocked"
		return p, nil
	}
	var before, envelope, target, after resourceLedger
	if json.Unmarshal(beforeRaw, &before) != nil || json.Unmarshal(afterRaw, &envelope) != nil || json.Unmarshal(envelope.Destination, &after) != nil {
		return p, nil
	}
	if kind == "SITE_REDIRECT" && len(before.Destination) > 0 {
		if json.Unmarshal(before.Destination, &target) != nil {
			return p, nil
		}
	}
	oldAddress, err := after.address()
	if err != nil {
		return p, nil
	}
	final, err := site.NormalizeAddress(d.TargetURL)
	if err != nil {
		return p, checkInvalid()
	}
	current, err := site.NormalizeAddress(p.target.detail.URL)
	if err != nil {
		return p, err
	}
	if current != oldAddress || current.Scheme != final.Scheme || current.NormalizedHost != final.NormalizedHost {
		p.preview.Status = "later_changed"
		return p, nil
	}
	feeds := slices.Clone(p.target.detail.Feeds)
	resources := make([]ResourceInput, len(p.target.detail.Resources))
	for i, r := range p.target.detail.Resources {
		resources[i] = ResourceInput(r)
	}
	for _, field := range []string{"feeds", "resources"} {
		entries := after.Feeds
		if field == "resources" {
			entries = after.Resources
		}
		for _, old := range entries {
			actual, e := old.url(oldAddress)
			if e != nil {
				return p, nil
			}
			wanted, ok := originalResourceURL(old, before, target, oldAddress, field, d.Choices[field], kind == "SITE_ADDRESS")
			if !ok {
				p.preview.Status = "ambiguous"
				return p, nil
			}
			if wanted == actual {
				continue
			}
			found := false
			if field == "feeds" {
				for i, f := range feeds {
					if f.ID == old.ID {
						if f.URL == wanted {
							found = true
							break
						}
						if f.URL != actual {
							p.preview.Status = "later_changed"
							return p, nil
						}
						feeds[i].URL = wanted
						found = true
						p.preview.Changes = append(p.preview.Changes, resourceCorrectionDelta{Kind: "FEED", ID: f.ID, Before: actual, After: wanted})
						break
					}
				}
			} else {
				for i, r := range resources {
					if r.Kind == old.Kind {
						if r.URL == wanted {
							found = true
							break
						}
						if r.URL != actual {
							p.preview.Status = "later_changed"
							return p, nil
						}
						resources[i].URL = wanted
						found = true
						p.preview.Changes = append(p.preview.Changes, resourceCorrectionDelta{Kind: r.Kind, ID: old.ID, Before: actual, After: wanted})
						break
					}
				}
			}
			if !found {
				p.preview.Status = "later_changed"
				return p, nil
			}
		}
	}
	if len(p.preview.Changes) == 0 {
		p.preview.Status = "unchanged"
		return p, nil
	}
	if _, err = (annotationWrite{}).prepareLocations(feeds, resources, current); err != nil {
		p.preview.Status = "address_conflict"
		return p, nil
	}
	p.preview.Status = "ready"
	p.preview.Revision = checkDigest("resources-v1", d, p.target.state, p.target.row.Revision, p.preview.Changes)
	return p, nil
}

func (r *Repository) previewResourceCorrection(ctx context.Context, in *checkInput[ResourceCorrectionRequest]) (resourceCorrectionPreview, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return resourceCorrectionPreview{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	p, err := prepareResourceCorrection(ctx, tx, in.Body.Original, false)
	return p.preview, err
}
func (r *Repository) applyResourceCorrection(ctx context.Context, in *checkInput[ResourceCorrectionDecision]) (checkReceipt, error) {
	var rec checkReceipt
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		principal := apikey.CurrentPrincipal(ctx)
		if err := lockCheckClient(ctx, tx, principal); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('site-check-resources:'||$1,0))`, in.Body.Original.Key); err != nil {
			return err
		}
		var stored storedCheck
		err := tx.QueryRow(ctx, `SELECT after_state->'check' FROM site_review.site_changes WHERE kind='CHECK_RESOURCES' AND batch_id=$1 AND after_state->'check'->>'client'=$2`, in.Body.Original.Key, principal.ClientID).Scan(&stored)
		if err == nil {
			if stored.Digest != checkDigest(in.Body.Original) {
				return checkConflict()
			}
			rec = stored.checkReceipt
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		p, err := prepareResourceCorrection(ctx, tx, in.Body.Original, true)
		if err != nil {
			return err
		}
		if p.preview.Status != "ready" || p.preview.Revision != in.Body.Revision {
			return checkConflict()
		}
		a, _ := site.NormalizeAddress(p.preview.URL)
		// Vacate all changed feed keys first, preserving IDs and dependent history.
		for _, c := range p.preview.Changes {
			if c.Kind == "FEED" {
				temporary := "https://check-relocation.invalid/" + c.ID
				if _, err = tx.Exec(ctx, `UPDATE blog.site_feeds SET location_type='EXTERNAL',url_ref=NULL,external_url=$3,url_key=$3 WHERE site_id=$1 AND id=$2`, p.target.row.ID, c.ID, temporary); err != nil {
					return err
				}
			}
		}
		for _, c := range p.preview.Changes {
			loc, e := site.NormalizeLocation(c.After, a, false)
			if e != nil {
				return e
			}
			var tagCount int64
			if c.Kind == "FEED" {
				tag, e := tx.Exec(ctx, `UPDATE blog.site_feeds SET location_type=$3,url_ref=$4,external_url=$5,url_key=$6 WHERE site_id=$1 AND id=$2`, p.target.row.ID, c.ID, loc.Type, stringPointer(loc.URLRef), stringPointer(loc.ExternalURL), loc.URLKey)
				err = e
				tagCount = tag.RowsAffected()
			} else {
				tag, e := tx.Exec(ctx, `UPDATE blog.site_resources SET location_type=$3,url_ref=$4,external_url=$5,url_key=$6 WHERE site_id=$1 AND kind=$2`, p.target.row.ID, c.Kind, loc.Type, stringPointer(loc.URLRef), stringPointer(loc.ExternalURL), loc.URLKey)
				err = e
				tagCount = tag.RowsAffected()
			}
			if err != nil {
				return err
			}
			if tagCount != 1 {
				return checkConflict()
			}
		}
		var revision int64
		if err = tx.QueryRow(ctx, `UPDATE site_registry.sites SET revision=revision+1 WHERE id=$1 RETURNING revision`, p.target.row.ID).Scan(&revision); err != nil {
			return err
		}
		rec = checkReceipt{Key: in.Body.Original.Key, TargetID: p.preview.TargetID, CreatedAt: time.Now().UTC()}
		stored = storedCheck{checkReceipt: rec, Client: principal.ClientID, Digest: checkDigest(in.Body.Original)}
		_, err = tx.Exec(ctx, `INSERT INTO site_review.site_changes(site_id,kind,reason,site_revision,before_state,after_state,batch_id)
 VALUES($1,'CHECK_RESOURCES','check resource address correction',$2,$3,directory.site_change_state($1)||jsonb_build_object('check',$4::jsonb),$5)`, p.target.row.ID, revision, p.target.state, stored, in.Body.Original.Key)
		return err
	})
	return rec, err
}
