package siteaudit

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Keep the original decision type stable. Its JSON is also the input to the
// digest recorded in historical redirect receipts.
type changeRequest struct {
	ID            string            `json:"id"`
	Version       string            `json:"version"`
	Action        string            `json:"action"`
	TargetURL     string            `json:"targetUrl"`
	Choices       map[string]string `json:"choices"`
	FriendVersion string            `json:"friendVersion"`
	Patch         editPatch         `json:"patch"`
	Original      checkDecision     `json:"original"`
	Key           string            `json:"key"`
	Revision      string            `json:"revision"`
	Mode          string            `json:"mode"`
	Reason        string            `json:"reason"`
}

type previewRequest changeRequest

type classificationPreviewRequest struct {
	Action string `json:"action" enum:"calibrate_classification"`
	CalibrationRequest
}
type resourcesPreviewRequest struct {
	Action string `json:"action" enum:"calibrate_resources"`
	ResourceCorrectionRequest
}
type classificationApplyRequest struct {
	Action string `json:"action" enum:"calibrate_classification"`
	CalibrationDecision
}
type resourcesApplyRequest struct {
	Action string `json:"action" enum:"calibrate_resources"`
	ResourceCorrectionDecision
}

func changeSchema(r huma.Registry, types ...reflect.Type) *huma.Schema {
	s := &huma.Schema{}
	for _, t := range types {
		s.OneOf = append(s.OneOf, r.Schema(t, true, ""))
	}
	return s
}

func (previewRequest) Schema(r huma.Registry) *huma.Schema {
	return changeSchema(r, reflect.TypeFor[CheckRequest](), reflect.TypeFor[EditRequest](), reflect.TypeFor[classificationPreviewRequest](), reflect.TypeFor[resourcesPreviewRequest]())
}
func (changeRequest) Schema(r huma.Registry) *huma.Schema {
	return changeSchema(r, reflect.TypeFor[checkDecision](), reflect.TypeFor[editDecision](), reflect.TypeFor[classificationApplyRequest](), reflect.TypeFor[resourcesApplyRequest]())
}

type changePreview struct{ value any }

func (changePreview) Schema(r huma.Registry) *huma.Schema {
	return &huma.Schema{AnyOf: changeSchema(r, reflect.TypeFor[checkPreview](), reflect.TypeFor[editPreview](), reflect.TypeFor[calibrationPreview](), reflect.TypeFor[resourceCorrectionPreview]()).OneOf}
}

func (p changePreview) MarshalJSON() ([]byte, error) { return json.Marshal(p.value) }

func (d changeRequest) check() CheckRequest {
	return CheckRequest{ID: d.ID, Version: d.Version, Action: d.Action, TargetURL: d.TargetURL, Choices: d.Choices}
}
func (d changeRequest) edit() EditRequest {
	return EditRequest{ID: d.ID, Version: d.Version, Action: d.Action, FriendVersion: d.FriendVersion, Patch: d.Patch}
}

func (r *Repository) previewChange(ctx context.Context, in *checkInput[previewRequest]) (changePreview, error) {
	d := changeRequest(in.Body)
	var p changePreview
	var err error
	switch d.Action {
	case "edit":
		p.value, err = r.previewEdit(ctx, d.edit())
	case "calibrate_classification":
		p.value, err = r.previewCalibration(ctx, &checkInput[CalibrationRequest]{Body: CalibrationRequest{Key: d.Key}})
	case "calibrate_resources":
		p.value, err = r.previewResourceCorrection(ctx, &checkInput[ResourceCorrectionRequest]{Body: ResourceCorrectionRequest{Original: d.Original}})
	case "invalid", "redirect":
		p.value, err = r.previewCheck(ctx, &checkInput[CheckRequest]{Body: d.check()})
	default:
		return p, checkInvalid()
	}
	return p, err
}

func (r *Repository) applyChange(ctx context.Context, in *checkInput[changeRequest]) (checkReceipt, error) {
	d := in.Body
	switch d.Action {
	case "edit":
		return r.applyEdit(ctx, editDecision{EditRequest: d.edit(), Key: d.Key, Revision: d.Revision, Mode: d.Mode, Reason: d.Reason})
	case "calibrate_classification":
		return r.applyCalibration(ctx, &checkInput[CalibrationDecision]{Body: CalibrationDecision{Key: d.Key, Revision: d.Revision}})
	case "calibrate_resources":
		return r.applyResourceCorrection(ctx, &checkInput[ResourceCorrectionDecision]{Body: ResourceCorrectionDecision{Original: d.Original, Revision: d.Revision}})
	case "invalid", "redirect":
		return r.applyCheck(ctx, &checkInput[checkDecision]{Body: checkDecision{CheckRequest: d.check(), Key: d.Key, Revision: d.Revision, Mode: d.Mode}})
	default:
		return checkReceipt{}, checkInvalid()
	}
}
