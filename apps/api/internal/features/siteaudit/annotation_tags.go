package siteaudit

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

type annotationTagChange struct {
	before *dbgen.DirectorySiteTag
	after  *dbgen.AssignSiteTagParams
}

func (write annotationWrite) prepareTags(ctx context.Context, before AnnotationDetail) (pgtype.UUID, []annotationTagChange, error) {
	cascadeID := write.row.TagCascadeID
	if write.patch.TagCascadeID != nil && *write.patch.TagCascadeID != before.TagCascadeID {
		id, err := parseUUID(*write.patch.TagCascadeID)
		if err != nil {
			return pgtype.UUID{}, nil, invalidAnnotationField("annotation_invalid_classification", "the selected site classification is invalid")
		}
		canonicalID, err := write.enabledCascadeID(ctx, id)
		if err != nil {
			return pgtype.UUID{}, nil, err
		}
		if !canonicalID.Valid {
			return pgtype.UUID{}, nil, invalidAnnotationField("annotation_invalid_classification", "the selected site classification is unavailable")
		}
		cascadeID = canonicalID
	} else if write.patch.completesBasic(before) {
		canonicalID, err := write.enabledCascadeID(ctx, cascadeID)
		if err != nil {
			return pgtype.UUID{}, nil, err
		}
		if !canonicalID.Valid {
			return pgtype.UUID{}, nil, invalidAnnotationField("annotation_classification_required", "an enabled site classification is required to complete basic annotation")
		}
	}
	if write.patch.Tags == nil && cascadeID == write.row.TagCascadeID {
		return cascadeID, nil, nil
	}
	cascade, err := write.q.GetReadableSiteTagCascade(ctx, cascadeID)
	if err != nil {
		return pgtype.UUID{}, nil, err
	}
	old, err := write.q.ListSiteTags(ctx, write.row.ID)
	if err != nil {
		return pgtype.UUID{}, nil, err
	}
	current := make(map[pgtype.UUID]dbgen.DirectorySiteTag, len(old))
	for _, tag := range old {
		current[tag.TagID] = dbgen.DirectorySiteTag{TagID: tag.TagID, Role: tag.Role, AssignmentSource: tag.AssignmentSource, Position: tag.Position, Note: tag.Note}
	}
	next := write.patch.Tags
	if next == nil {
		for _, tag := range before.Tags {
			if tag.Level == 3 {
				next = append(next, AnnotationTagInput{ID: tag.ID, Role: tag.Role})
			}
		}
	}
	seen := make(map[pgtype.UUID]struct{}, len(next))
	var changes []annotationTagChange
	var position int16
	for _, tag := range next {
		id, err := write.resolveAnnotationTag(ctx, tag)
		if err != nil {
			return pgtype.UUID{}, nil, err
		}
		if _, duplicate := seen[id]; duplicate {
			return pgtype.UUID{}, nil, invalidAnnotationField("annotation_invalid_tags", "selected tags must be unique")
		}
		seen[id] = struct{}{}
		if tag.Role == "TERTIARY" && (id == cascade.Level1ID || id == cascade.Level2ID) {
			return pgtype.UUID{}, nil, invalidAnnotationField("annotation_invalid_tags", "a tertiary tag cannot repeat the site classification")
		}
		selected := dbgen.AssignSiteTagParams{SiteID: write.row.ID, TagID: id, Role: tag.Role, AssignmentSource: "MANUAL"}
		if tag.Role == "TERTIARY" {
			position++
			if position > 20 {
				return pgtype.UUID{}, nil, invalidAnnotationField("annotation_invalid_tags", "a site can have at most twenty tertiary tags")
			}
			value := position
			selected.Position = &value
		}
		prior, assigned := current[id]
		if tag.Name != "" && assigned && prior.Role != "TERTIARY" {
			return pgtype.UUID{}, nil, invalidAnnotationField("annotation_invalid_tags", "a tertiary tag cannot replace a warning tag")
		}
		if assigned && prior.Role == tag.Role {
			if sameTagPosition(prior.Position, selected.Position) {
				continue
			}
			selected.Note, selected.AssignmentSource = prior.Note, prior.AssignmentSource
		} else {
			canonical, err := write.q.GetCanonicalTag(ctx, id)
			if isNotFound(err) || err == nil && (!canonical.IsEnabled || canonical.ID != id) {
				return pgtype.UUID{}, nil, invalidAnnotationField("annotation_invalid_tags", "a selected tag is unavailable")
			}
			if err != nil {
				return pgtype.UUID{}, nil, err
			}
		}
		change := annotationTagChange{after: &selected}
		if assigned {
			change.before = &prior
		}
		changes = append(changes, change)
	}
	for id, tag := range current {
		if _, exists := seen[id]; !exists {
			changes = append(changes, annotationTagChange{before: &tag})
		}
	}
	return cascadeID, changes, nil
}

func (write annotationWrite) enabledCascadeID(ctx context.Context, id pgtype.UUID) (pgtype.UUID, error) {
	cascade, err := write.q.GetCanonicalCascade(ctx, id)
	if isNotFound(err) || err == nil && (!cascade.IsEnabled || cascade.Scope != "SITE") {
		return pgtype.UUID{}, nil
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("read annotation classification: %w", err)
	}
	for _, id := range []pgtype.UUID{cascade.Level1TagID, cascade.Level2TagID} {
		tag, err := write.q.GetCanonicalTag(ctx, id)
		if isNotFound(err) || err == nil && (tag.ID != id || !tag.IsEnabled) {
			return pgtype.UUID{}, nil
		}
		if err != nil {
			return pgtype.UUID{}, fmt.Errorf("read annotation classification tag: %w", err)
		}
	}
	return cascade.ID, nil
}

func (write annotationWrite) resolveAnnotationTag(ctx context.Context, tag AnnotationTagInput) (pgtype.UUID, error) {
	name := strings.TrimSpace(tag.Name)
	description := strings.TrimSpace(tag.Description)
	if tag.ID != "" {
		id, err := parseUUID(tag.ID)
		if err == nil && name == "" && description == "" && (tag.Role == "TERTIARY" || tag.Role == "WARNING") {
			return id, nil
		}
		return pgtype.UUID{}, invalidAnnotationField("annotation_invalid_tags", "a selected tag is invalid")
	}
	if name == "" || tag.Role != "TERTIARY" || utf8.RuneCountInString(name) > 120 || utf8.RuneCountInString(description) > 2000 {
		return pgtype.UUID{}, invalidAnnotationField("annotation_invalid_tags", "a new tertiary tag requires a valid name and description")
	}
	row, err := write.q.GetTagByNormalizedName(ctx, name)
	switch {
	case isNotFound(err):
		created, err := write.q.CreateTag(ctx, dbgen.CreateTagParams{Name: name, Description: description})
		if err != nil {
			return pgtype.UUID{}, fmt.Errorf("create annotation tag: %w", err)
		}
		return created.ID, nil
	case err != nil:
		return pgtype.UUID{}, fmt.Errorf("look up annotation tag: %w", err)
	case !row.IsEnabled:
		return pgtype.UUID{}, invalidAnnotationField("annotation_invalid_tags", "the matching tag is disabled")
	default:
		return row.ID, nil
	}
}

func sameTagPosition(a, b *int16) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (write annotationWrite) removeChangedTags(ctx context.Context, changes []annotationTagChange) error {
	for _, change := range changes {
		if change.before != nil {
			if err := write.q.UnassignSiteTag(ctx, dbgen.UnassignSiteTagParams{SiteID: write.row.ID, TagID: change.before.TagID}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (write annotationWrite) addChangedTags(ctx context.Context, changes []annotationTagChange) error {
	for _, change := range changes {
		if change.after != nil {
			if _, err := write.q.AssignSiteTag(ctx, *change.after); err != nil {
				return err
			}
		}
	}
	return nil
}
