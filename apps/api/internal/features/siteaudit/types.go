package siteaudit

type Action string

const (
	ActionCreate  Action = "CREATE"
	ActionUpdate  Action = "UPDATE"
	ActionDelete  Action = "DELETE"
	ActionRestore Action = "RESTORE"
)

// Intent describes the original request, independent of the storage action
// and of later corrections or changes to the live site.
type Intent string

const (
	IntentRelist     Intent = "RELIST"
	IntentReclassify Intent = "RECLASSIFY"
)

func submissionIntent(action Action, base Snapshot) Intent {
	if action != ActionUpdate || !base.resubmission {
		return Intent(action)
	}
	if base.Visibility == "REMOVED" {
		return IntentRelist
	}
	return IntentReclassify
}

type Status string

const (
	StatusPending  Status = "PENDING"
	StatusApproved Status = "APPROVED"
	StatusClosed   Status = "CLOSED"
	StatusRejected Status = "REJECTED"
)
