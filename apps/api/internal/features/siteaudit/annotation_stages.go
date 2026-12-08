package siteaudit

import (
	"slices"

	"heyblog-api/internal/domain/site"
	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

const (
	annotationModeQuick   = "quick"
	annotationModeFriends = "friends"
	annotationModeBasic   = "basic"
)

func (patch AnnotationPatch) checksFriendVersion() bool {
	return patch.Outgoing != nil || slices.Contains(patch.CompleteStages, annotationModeFriends) ||
		patch.BlogStatus != nil && *patch.BlogStatus == site.BlogExcluded
}

func (write annotationWrite) applyStages(row *dbgen.DirectorySite, before AnnotationDetail, address site.Address) error {
	patch := write.patch
	mayEditBasic := row.BlogStatus == string(site.BlogConfirmed)
	mayEditFriends := mayEditBasic || row.BlogStatus == string(site.BlogHybrid)
	basic := patch.URL != nil || patch.Name != nil || patch.Summary != nil || patch.TagCascadeID != nil ||
		patch.Tags != nil || patch.Components != nil || patch.AdditionalComponents != nil ||
		patch.Program != nil || patch.ProgramDependencies != nil || patch.Feeds != nil ||
		resourceChanged(patch.Resources, before.Resources, "SITEMAP")
	friends := patch.Outgoing != nil || resourceChanged(patch.Resources, before.Resources, "LINK_PAGE")
	for _, stage := range patch.CompleteStages {
		switch stage {
		case annotationModeBasic:
			row.BasicAnnotated, basic = true, true
		case annotationModeFriends:
			row.FriendsAnnotated, friends = true, true
		default:
			return invalidAnnotation("the annotation stage is invalid")
		}
	}
	if basic && !mayEditBasic {
		return invalidAnnotation("basic information can only be annotated for a blog")
	}
	if friends && !mayEditFriends {
		return invalidAnnotation("friend links can only be annotated for a blog or hybrid site")
	}
	if patch.URLInvalid != nil {
		row.UrlInvalid = *patch.URLInvalid
	} else if address.Scheme != row.Scheme || address.NormalizedHost != row.NormalizedHost || address.BasePath != row.BasePath {
		row.UrlInvalid = false
	}
	return nil
}

func (patch AnnotationPatch) completesBasic(before AnnotationDetail) bool {
	return !before.BasicAnnotated && slices.Contains(patch.CompleteStages, annotationModeBasic)
}

func resourceChanged(next []ResourceInput, before []ResourceSnapshot, kind string) bool {
	if next == nil {
		return false
	}
	var previousURL, nextURL string
	for _, resource := range before {
		if resource.Kind == kind {
			previousURL = resource.URL
			break
		}
	}
	for _, resource := range next {
		if resource.Kind == kind {
			nextURL = resource.URL
			break
		}
	}
	return previousURL != nextURL
}
