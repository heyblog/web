package siteaudit

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

	"slices"
	"strconv"
	"strings"

	"heyblog-api/internal/domain/site"
	"heyblog-api/internal/features/apikey"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
	"heyblog-api/internal/platform/apperror"

	"github.com/jackc/pgx/v5"
)

type editSiteQuery struct {
	ID string `path:"id" format:"uuid"`
}

type editSite struct {
	ID            string      `json:"id"`
	Version       string      `json:"version"`
	FriendVersion string      `json:"friendVersion"`
	Blocked       string      `json:"blocked"`
	CanEdit       bool        `json:"canEdit"`
	Site          editProfile `json:"site"`
}

type editProfile struct {
	URL            string                  `json:"url"`
	Name           string                  `json:"name"`
	Summary        string                  `json:"summary"`
	Classification site.BlogStatus         `json:"classification"`
	AI             bool                    `json:"isAiOperated"`
	Category       string                  `json:"category"`
	Tags           []AnnotationSelection   `json:"tags"`
	Components     []AnnotationSelection   `json:"components"`
	Feeds          []AnnotationFeed        `json:"feeds"`
	Resources      []ResourceInput         `json:"resources"`
	Outgoing       []AnnotationFriendInput `json:"outgoing"`
}

// Pointers preserve the difference between omitted collections and explicit
// replacements, including a request to remove every entry.
type editPatch struct {
	URL            *string                  `json:"url,omitempty" maxLength:"2048"`
	Name           *string                  `json:"name,omitempty" maxLength:"160"`
	Summary        *string                  `json:"summary,omitempty" maxLength:"2000"`
	Classification *site.BlogStatus         `json:"classification,omitempty" enum:"UNREVIEWED,BLOG,HYBRID,NON_BLOG,URL_INVALID"`
	AI             *bool                    `json:"isAiOperated,omitempty"`
	Category       *string                  `json:"category,omitempty" format:"uuid"`
	Tags           *[]AnnotationSelection   `json:"tags,omitempty" nullable:"false" maxItems:"40"`
	Components     *[]AnnotationSelection   `json:"components,omitempty" nullable:"false" maxItems:"50"`
	Feeds          *[]AnnotationFeed        `json:"feeds,omitempty" nullable:"false" maxItems:"8"`
	Resources      *[]ResourceInput         `json:"resources,omitempty" nullable:"false" maxItems:"2"`
	Outgoing       *[]AnnotationFriendInput `json:"outgoing,omitempty" nullable:"false"`
}

// A JSON null must never silently turn a replacement into an omitted field.
func (p *editPatch) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, value := range fields {
		if string(value) == "null" {
			return errors.New("omit unchanged fields instead of sending null")
		}
	}
	type patch editPatch
	return json.Unmarshal(data, (*patch)(p))
}

type EditRequest struct {
	Action        string    `json:"action" enum:"edit"`
	ID            string    `json:"id" format:"uuid"`
	Version       string    `json:"version" minLength:"1"`
	FriendVersion string    `json:"friendVersion" minLength:"64" maxLength:"64"`
	Patch         editPatch `json:"patch"`
}
type editDecision struct {
	EditRequest
	Key      string `json:"key" format:"uuid"`
	Revision string `json:"revision" minLength:"1"`
	Mode     string `json:"mode" enum:"manual"`
	Reason   string `json:"reason" minLength:"1" maxLength:"2000"`
}
type editPreview struct {
	Source   editProfile `json:"source"`
	Merged   editProfile `json:"merged"`
	Revision string      `json:"revision"`
	Blocked  string      `json:"blocked"`
	Skip     bool        `json:"skip"`
	Impacts  []string    `json:"impacts"`
	Changes  []string    `json:"changes"`
}

func editableProfile(d AnnotationDetail) editProfile {
	p := editProfile{URL: d.URL, Name: d.Name, Summary: d.Summary, Classification: d.BlogStatus, AI: d.IsAIOperated, Category: d.TagCascadeID,
		Tags: []AnnotationSelection{}, Components: []AnnotationSelection{}, Feeds: d.Feeds, Resources: []ResourceInput{}, Outgoing: []AnnotationFriendInput{}}
	for _, v := range d.Tags {
		if v.Level == 3 {
			p.Tags = append(p.Tags, v.AnnotationSelection)
		}
	}
	for _, v := range d.Components {
		p.Components = append(p.Components, v.AnnotationSelection)
	}
	for _, v := range d.Resources {
		p.Resources = append(p.Resources, ResourceInput(v))
	}
	for _, v := range d.Outgoing {
		p.Outgoing = append(p.Outgoing, v.AnnotationFriendInput)
	}
	return p
}

func canEditSite(p apikey.Principal) bool {
	return p.Audience == apikey.AudienceInternal && slices.Contains(p.Scopes, apikey.ScopeSiteCheckWrite) && slices.Contains(p.Scopes, apikey.ScopeSiteCheckEdit)
}
func (r *Repository) editDetail(ctx context.Context, in *editSiteQuery) (editSite, error) {
	id, err := parseUUID(in.ID)
	if err != nil {
		return editSite{}, checkInvalid()
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return editSite{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	record, err := loadCheck(ctx, dbgen.New(tx), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return editSite{}, apperror.New(apperror.KindNotFound, apperror.CodeNotFound, "site not found")
	}
	if err != nil {
		return editSite{}, err
	}
	d := record.detail
	return editSite{ID: id.String(), Version: strconv.FormatInt(d.Revision, 10), FriendVersion: d.FriendVersion, Blocked: d.Blocker, CanEdit: d.Blocker == "" && canEditSite(apikey.CurrentPrincipal(ctx)), Site: editableProfile(d)}, nil
}

func (p editPatch) annotation() AnnotationPatch {
	a := AnnotationPatch{URL: p.URL, Name: p.Name, Summary: p.Summary, BlogStatus: p.Classification, IsAIOperated: p.AI, TagCascadeID: p.Category}
	if p.Tags != nil {
		a.Tags = []AnnotationTagInput{}
		for _, tag := range *p.Tags {
			a.Tags = append(a.Tags, AnnotationTagInput{ID: tag.ID, Role: tag.Role})
		}
	}
	if p.Components != nil {
		a.Components = *p.Components
	}
	if p.Feeds != nil {
		a.Feeds = *p.Feeds
	}
	if p.Resources != nil {
		a.Resources = *p.Resources
	}
	if p.Outgoing != nil {
		a.Outgoing = *p.Outgoing
	}
	return a
}

type editPlan struct {
	record  checkRecord
	write   annotationWrite
	preview editPreview
}

func prepareEdit(ctx context.Context, tx pgx.Tx, in EditRequest, lock bool) (editPlan, error) {
	var plan editPlan
	id, err := parseUUID(in.ID)
	if err != nil || in.Patch == (editPatch{}) {
		return plan, checkInvalid()
	}
	q := dbgen.New(tx)
	patch := in.Patch.annotation()
	if lock {
		if err = q.LockTaxonomy(ctx); err != nil {
			return plan, err
		}
		hosts := []string{}
		for _, link := range patch.Outgoing {
			addr, e := site.NormalizeAddress(link.TargetURL)
			if e != nil {
				return plan, checkInvalid()
			}
			hosts = append(hosts, addr.NormalizedHost)
		}
		if _, err = q.LockAnnotationEndpoints(ctx, dbgen.LockAnnotationEndpointsParams{SourceID: id, Hosts: hosts}); err != nil {
			return plan, err
		}
		if err = q.LockFriendGraphWrite(ctx); err != nil {
			return plan, err
		}
	}
	plan.record, err = loadCheck(ctx, q, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return plan, checkConflict()
	}
	if err != nil {
		return plan, err
	}
	d := plan.record.detail
	if in.Version != strconv.FormatInt(d.Revision, 10) || in.FriendVersion != d.FriendVersion {
		return plan, checkConflict()
	}
	plan.write = annotationWrite{q: q, row: plan.record.row, patch: patch, feedTx: tx}
	p := &plan.preview
	p.Source = editableProfile(d)
	p.Merged = p.Source
	p.Blocked = d.Blocker
	p.Impacts = []string{}
	p.Changes = []string{}
	if p.Blocked != "" {
		return plan, nil
	}
	if err = plan.resolve(ctx); err != nil {
		return plan, err
	}
	p.diff()
	p.Revision = checkDigest("edit-v1", apikey.CurrentPrincipal(ctx).ClientID, in, plan.record.state, p.Merged, p.Impacts)
	return plan, nil
}

func (plan *editPlan) resolve(ctx context.Context) error {
	w := plan.write
	d := plan.record.detail
	p := &plan.preview
	m := &p.Merged
	row, address, err := w.prepareProfile(d)
	if err != nil {
		return err
	}
	if address.NormalizedHost != w.row.NormalizedHost {
		return invalidAnnotationField("redirect_required", "use a redirect to move a site to another host")
	}
	m.Name, m.Summary, m.AI, m.URL, m.Classification = row.Name, row.Summary, row.IsAiOperated, address.CanonicalURL(), site.BlogStatus(row.BlogStatus)
	if w.patch.TagCascadeID != nil || w.patch.Tags != nil {
		cascade, _, err := w.prepareTags(ctx, d)
		if err != nil {
			return err
		}
		m.Category = cascade.String()
		if w.patch.Tags != nil {
			m.Tags = []AnnotationSelection{}
			for _, tag := range w.patch.Tags {
				m.Tags = append(m.Tags, AnnotationSelection{ID: tag.ID, Role: tag.Role})
			}
		}
	}
	if w.patch.Components != nil {
		if err = w.saveComponents(ctx, d, w.patch.Components, false); err != nil {
			return err
		}
		m.Components = w.patch.Components
	}
	if w.patch.Outgoing != nil {
		links, err := w.prepareFriends(ctx, address, d.Outgoing)
		if err != nil {
			return err
		}
		m.Outgoing = []AnnotationFriendInput{}
		for _, host := range slices.Sorted(maps.Keys(links.after)) {
			link := links.after[host]
			if link.LinkStatus == "INACTIVE" && links.before[host].LinkStatus == "ACTIVE" && !slices.Contains(p.Impacts, "disable_links") {
				p.Impacts = append(p.Impacts, "disable_links")
			}
			m.Outgoing = append(m.Outgoing, link)
		}
	}
	if d.BlogStatus == site.BlogConfirmed && m.Classification != site.BlogConfirmed {
		m.Outgoing = []AnnotationFriendInput{}
		if len(d.Outgoing)+len(d.Incoming) > 0 {
			p.Impacts = append(p.Impacts, "archive_links")
		}
	}
	if w.patch.Feeds != nil || w.patch.Resources != nil || w.patch.URL != nil {
		return plan.resolveLocations(ctx, address)
	}
	return nil
}

func sameSelections[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[T]int, len(a))
	for _, v := range a {
		counts[v]++
	}
	for _, v := range b {
		if counts[v] == 0 {
			return false
		}
		counts[v]--
	}
	return true
}

func (p *editPreview) diff() {
	a, b := p.Source, p.Merged
	if a.URL != b.URL {
		p.Impacts = append(p.Impacts, "change_address")
	}
	if a.Classification != b.Classification {
		p.Impacts = append(p.Impacts, "change_classification")
	}
	for _, feed := range a.Feeds {
		if !slices.ContainsFunc(b.Feeds, func(f AnnotationFeed) bool { return f.ID == feed.ID }) {
			p.Impacts = append(p.Impacts, "delete_feeds")
			break
		}
	}
	changed := func(field string, diff bool) {
		if diff {
			p.Changes = append(p.Changes, field)
		}
	}
	changed("url", a.URL != b.URL)
	changed("name", a.Name != b.Name)
	changed("summary", a.Summary != b.Summary)
	changed("classification", a.Classification != b.Classification)
	changed("isAiOperated", a.AI != b.AI)
	changed("category", a.Category != b.Category)
	changed("tags", !slices.Equal(a.Tags, b.Tags))
	changed("components", !sameSelections(a.Components, b.Components))
	changed("feeds", !sameSelections(a.Feeds, b.Feeds))
	changed("resources", !sameSelections(a.Resources, b.Resources))
	changed("outgoing", !sameSelections(a.Outgoing, b.Outgoing))
	p.Skip = len(p.Changes) == 0
}

func (r *Repository) previewEdit(ctx context.Context, in EditRequest) (editPreview, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return editPreview{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	plan, err := prepareEdit(ctx, tx, in, false)
	return plan.preview, err
}

func (r *Repository) applyEdit(ctx context.Context, d editDecision) (checkReceipt, error) {
	principal := apikey.CurrentPrincipal(ctx)
	if !canEditSite(principal) {
		return checkReceipt{}, editForbidden()
	}
	if d.Mode != "manual" || strings.TrimSpace(d.Reason) == "" {
		return checkReceipt{}, checkInvalid()
	}
	return r.commitCheck(ctx, d.Key, checkDigest(d), true, func(tx pgx.Tx, rec *storedCheck) error {
		plan, err := prepareEdit(ctx, tx, d.EditRequest, true)
		if err != nil {
			return err
		}
		p := plan.preview
		if p.Blocked != "" || p.Skip || p.Revision != d.Revision {
			return checkConflict()
		}
		updated, err := plan.write.apply(ctx, plan.record.detail)
		if err != nil {
			return err
		}
		rec.TargetID = updated.ID.String()
		rec.OriginalURL = p.Source.URL
		_, err = tx.Exec(ctx, `INSERT INTO site_review.site_changes(site_id,kind,reason,site_revision,before_state,after_state,batch_id)
 VALUES($1,'CHECK_EDIT',$2,$3,$4,directory.site_change_state($1)||jsonb_build_object('check',$5::jsonb),$6)`, updated.ID, strings.TrimSpace(d.Reason), updated.Revision, plan.record.state, rec, d.Key)
		return err
	})
}

func editForbidden() error {
	return apperror.New(apperror.KindForbidden, "insufficient_scope", "editing site details requires site_check.write and site_check.edit")
}
