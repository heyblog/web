package siteaudit

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	dbgen "heyblog-api/internal/infrastructure/database/gen"
)

func (write annotationWrite) applyComponents(ctx context.Context, before AnnotationDetail) error {
	patch := write.patch
	if patch.Components != nil && (patch.Program != nil || patch.ProgramDependencies != nil || patch.AdditionalComponents != nil) {
		return invalidAnnotationField("annotation_invalid_components", "legacy components cannot be combined with separate program or component fields")
	}
	if patch.Program == nil && patch.ProgramDependencies != nil {
		return invalidAnnotationField("annotation_invalid_program_dependencies", "program dependencies require a program field")
	}
	if patch.Components == nil && patch.Program == nil && patch.AdditionalComponents == nil && !patch.completesBasic(before) {
		return nil
	}
	selections := patch.Components
	if selections == nil {
		selections = make([]AnnotationSelection, 0, len(before.Components)+1)
		for _, component := range before.Components {
			if (component.Role == "SITE_PROGRAM" && patch.Program == nil) ||
				(component.Role != "SITE_PROGRAM" && patch.AdditionalComponents == nil) {
				selections = append(selections, component.AnnotationSelection)
			}
		}
		for _, component := range patch.AdditionalComponents {
			if component.Role == "SITE_PROGRAM" {
				return invalidAnnotationField("annotation_invalid_components", "additional components cannot select a site program")
			}
			selections = append(selections, component)
		}
		program, err := write.resolveAnnotationProgram(ctx, before.Program)
		if err != nil {
			return err
		}
		if program.ID != "" {
			selections = append(selections, AnnotationSelection{ID: program.ID, Role: program.Role})
		}
	}
	return write.saveComponents(ctx, before, selections, true)
}

func (write annotationWrite) saveComponents(ctx context.Context, before AnnotationDetail, selections []AnnotationSelection, apply bool) error {
	desired := make(map[AnnotationSelection]pgtype.UUID, len(selections))
	var programID pgtype.UUID
	for _, item := range selections {
		id, err := parseUUID(item.ID)
		if err != nil {
			return invalidAnnotationField("annotation_invalid_components", "a selected technology is invalid")
		}
		switch item.Role {
		case "SITE_PROGRAM":
			if programID.Valid {
				return invalidAnnotationField("annotation_invalid_program", "a site can have at most one site program")
			}
			programID = id
		case "FRAMEWORK", "LANGUAGE", "RUNTIME", "OTHER":
		default:
			return invalidAnnotationField("annotation_invalid_components", "a selected technology role is invalid")
		}
		if _, duplicate := desired[item]; duplicate {
			return invalidAnnotationField("annotation_invalid_components", "technology assignments must be unique")
		}
		desired[item] = id
	}
	if write.patch.completesBasic(before) {
		program, err := write.q.GetSoftwareComponentByID(ctx, programID)
		if isNotFound(err) || err == nil && !program.IsEnabled {
			return invalidAnnotationField("annotation_program_required", "an enabled site program is required to complete basic annotation")
		}
		if err != nil {
			return fmt.Errorf("read program to complete basic annotation: %w", err)
		}
	}
	for _, item := range before.Components {
		if _, exists := desired[item.AnnotationSelection]; exists {
			delete(desired, item.AnnotationSelection)
			continue
		}
		id, err := parseUUID(item.ID)
		if err != nil {
			return fmt.Errorf("parse saved component ID: %w", err)
		}
		if !apply {
			continue
		}
		if err := write.q.UnassignSiteSoftwareComponent(ctx, dbgen.UnassignSiteSoftwareComponentParams{SiteID: write.row.ID, ComponentID: id, Role: item.Role}); err != nil {
			return fmt.Errorf("remove annotation component: %w", err)
		}
	}
	for item, id := range desired {
		component, err := write.q.GetSoftwareComponentByID(ctx, id)
		if isNotFound(err) || err == nil && !component.IsEnabled {
			return invalidAnnotationField("annotation_invalid_components", "a selected technology is unavailable")
		}
		if err != nil {
			return fmt.Errorf("read annotation component: %w", err)
		}
		if !apply {
			continue
		}
		_, err = write.q.AssignSiteSoftwareComponent(ctx, dbgen.AssignSiteSoftwareComponentParams{
			SiteID: write.row.ID, ComponentID: id, Role: item.Role, EvidenceSource: "MANUAL",
		})
		if err != nil {
			return fmt.Errorf("assign annotation component: %w", err)
		}
	}
	return nil
}

func (write annotationWrite) resolveAnnotationProgram(ctx context.Context, current []ComponentSnapshot) (ComponentSnapshot, error) {
	patch := write.patch
	if len(patch.Program) == 0 {
		if len(patch.ProgramDependencies) > 0 {
			return ComponentSnapshot{}, invalidAnnotationField("annotation_invalid_program_dependencies", "program dependencies require a custom site program")
		}
		return ComponentSnapshot{}, nil
	}
	programs, err := normalizeProgram(patch.Program)
	if err != nil {
		return ComponentSnapshot{}, invalidAnnotationField("annotation_invalid_program", "the site program is invalid")
	}
	program := programs[0]
	dependencies, err := normalizeProgramDependencies(patch.ProgramDependencies)
	if err != nil || program.ID != "" && len(dependencies) > 0 {
		return ComponentSnapshot{}, invalidAnnotationField("annotation_invalid_program_dependencies", "dependencies must be valid and belong to a custom site program")
	}
	if len(current) == 1 && program.ID == current[0].ID {
		return current[0], nil
	}
	program, created, err := write.resolveAnnotationComponent(ctx, program, "annotation_invalid_program", len(dependencies) > 0)
	if err != nil {
		return ComponentSnapshot{}, err
	}
	if !created || len(dependencies) == 0 {
		return program, nil
	}
	for i, dependency := range dependencies {
		resolved, _, err := write.resolveAnnotationComponent(ctx, dependency, "annotation_invalid_program_dependencies", false)
		if err != nil {
			return ComponentSnapshot{}, err
		}
		dependencies[i] = resolved
	}
	programs = []ComponentSnapshot{program}
	if err := validateResolvedArchitecture(Snapshot{Components: programs, ProgramDependencies: dependencies}); err != nil {
		return ComponentSnapshot{}, invalidAnnotationField("annotation_invalid_program_dependencies", "dependencies must be unique and must not include their own program")
	}
	if err := syncProgramDependencies(ctx, write.q, programs, dependencies); err != nil {
		return ComponentSnapshot{}, err
	}
	return program, nil
}

func (write annotationWrite) resolveAnnotationComponent(ctx context.Context, component ComponentSnapshot, code string, rejectExistingName bool) (ComponentSnapshot, bool, error) {
	var row dbgen.TaxonomySoftwareComponent
	var err error
	if component.ID != "" {
		id, parseErr := parseUUID(component.ID)
		if parseErr != nil {
			return ComponentSnapshot{}, false, invalidAnnotationField(code, "a selected technology is invalid")
		}
		row, err = write.q.GetSoftwareComponentByID(ctx, id)
	} else {
		row, err = write.q.GetSoftwareComponentByNormalizedName(ctx, strings.ToLower(component.SuggestedName))
		if isNotFound(err) {
			if component.HomepageURL == "" && component.RepositoryURL == "" || component.IsOpenSource == nil {
				return ComponentSnapshot{}, false, invalidAnnotationField(code, "new software requires a homepage or repository and an open source status")
			}
			created, err := createCatalogComponent(ctx, write.q, component)
			return created, err == nil, err
		}
	}
	if isNotFound(err) || err == nil && !row.IsEnabled {
		return ComponentSnapshot{}, false, invalidAnnotationField(code, "the selected technology is unavailable")
	}
	if err != nil {
		return ComponentSnapshot{}, false, fmt.Errorf("find annotation technology: %w", err)
	}
	if rejectExistingName {
		return ComponentSnapshot{}, false, invalidAnnotationField("annotation_program_already_exists", "select the existing program instead of adding dependencies to it")
	}
	return canonicalComponentSnapshot(component, row), false, nil
}
