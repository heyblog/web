package siteaudit

import (
	"encoding/json"
	"time"

	"heyblog-api/internal/domain/site"
)

type AnnotationSite struct {
	IsAIOperated     bool            `json:"is_ai_operated"`
	Blocker          string          `json:"blocker,omitempty"`
	ShortID          string          `json:"short_id"`
	Name             string          `json:"name"`
	URL              string          `json:"url"`
	BlogStatus       site.BlogStatus `json:"blog_status"`
	QuickAnnotated   bool            `json:"quick_annotated"`
	FriendsAnnotated bool            `json:"friends_annotated"`
	BasicAnnotated   bool            `json:"basic_annotated"`
	Revision         int64           `json:"revision"`
	UpdatedAt        time.Time       `json:"updated_at"`
	PendingAuditID   string          `json:"pending_audit_id,omitempty"`
}

type AnnotationSelection struct {
	ID   string `json:"id" format:"uuid"`
	Role string `json:"role"`
}

type AnnotationTag struct {
	AnnotationSelection
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Level       int    `json:"level,omitempty"`
}

type AnnotationTagInput struct {
	ID          string `json:"id,omitempty" format:"uuid"`
	Role        string `json:"role"`
	Name        string `json:"name,omitempty" maxLength:"120"`
	Description string `json:"description,omitempty" maxLength:"2000"`
}

type AnnotationComponent struct {
	AnnotationSelection
	Name string `json:"name"`
}

type AnnotationFeed struct {
	FeedInput
	ID        string `json:"id,omitempty" format:"uuid"`
	IsEnabled bool   `json:"is_enabled"`
}

type AnnotationFriendInput struct {
	TargetURL  string `json:"target_url" maxLength:"2048"`
	LinkStatus string `json:"link_status" enum:"ACTIVE,INACTIVE"`
}

type AnnotationOutgoing struct {
	RestoreBlocker string `json:"restore_blocker,omitempty"`
	AnnotationFriendInput
	TargetHost string                `json:"target_host"`
	TargetSite *AnnotationFriendSite `json:"target_site"`
}

type AnnotationFriendSite struct {
	Blocker    string          `json:"blocker,omitempty"`
	ShortID    string          `json:"short_id"`
	Name       string          `json:"name"`
	Summary    string          `json:"summary"`
	URL        string          `json:"url"`
	BlogStatus site.BlogStatus `json:"blog_status"`
}

type AnnotationIncoming struct {
	SourceShortID    string          `json:"source_short_id"`
	SourceName       string          `json:"source_name"`
	SourceSummary    string          `json:"source_summary"`
	SourceBlogStatus site.BlogStatus `json:"source_blog_status"`
	SourceURL        string          `json:"source_url"`
	LinkStatus       string          `json:"link_status"`
}

type AnnotationReference struct {
	EligibleOutgoing []AnnotationOutgoing `json:"eligible_outgoing"`
	CapturedAt       time.Time            `json:"captured_at"`
	Site             json.RawMessage      `json:"site"`
	Outgoing         []AnnotationOutgoing `json:"outgoing"`
	Incoming         []AnnotationIncoming `json:"incoming"`
}

type AnnotationDetail struct {
	AnnotationSite
	Summary             string                `json:"summary"`
	AccessScope         *string               `json:"access_scope" enum:"CN,GL,ALL,NONE"`
	TagCascadeID        string                `json:"tag_cascade_id"`
	Visibility          string                `json:"visibility"`
	Tags                []AnnotationTag       `json:"tags"`
	Components          []AnnotationComponent `json:"components"`
	Program             []ComponentSnapshot   `json:"program"`
	ProgramDependencies []ComponentSnapshot   `json:"program_dependencies"`
	Feeds               []AnnotationFeed      `json:"feeds"`
	Resources           []ResourceSnapshot    `json:"resources"`
	Outgoing            []AnnotationOutgoing  `json:"outgoing"`
	Incoming            []AnnotationIncoming  `json:"incoming"`
	FriendVersion       string                `json:"friend_version"`
	NonBlogReference    *AnnotationReference  `json:"non_blog_reference"`
}

type AnnotationPatch struct {
	IsAIOperated         *bool                   `json:"is_ai_operated,omitempty"`
	ExpectedRevision     int64                   `json:"expected_revision" minimum:"1"`
	FriendVersion        string                  `json:"friend_version" minLength:"64" maxLength:"64"`
	Reason               string                  `json:"reason,omitempty" maxLength:"2000"`
	Name                 *string                 `json:"name,omitempty" maxLength:"160"`
	URL                  *string                 `json:"url,omitempty" maxLength:"2048"`
	Summary              *string                 `json:"summary,omitempty" maxLength:"2000"`
	BlogStatus           *site.BlogStatus        `json:"blog_status,omitempty" enum:"UNREVIEWED,BLOG,HYBRID,NON_BLOG,URL_INVALID"`
	CompleteStages       []string                `json:"complete_stages,omitempty" maxItems:"2"`
	TagCascadeID         *string                 `json:"tag_cascade_id,omitempty" format:"uuid"`
	Tags                 []AnnotationTagInput    `json:"tags,omitempty" maxItems:"40"`
	Components           []AnnotationSelection   `json:"components,omitempty" maxItems:"50"`
	AdditionalComponents []AnnotationSelection   `json:"additional_components,omitempty" maxItems:"50"`
	Program              []ComponentInput        `json:"program,omitempty" maxItems:"1"`
	ProgramDependencies  []ComponentInput        `json:"program_dependencies,omitempty" maxItems:"12"`
	Feeds                []AnnotationFeed        `json:"feeds,omitempty" maxItems:"8"`
	Resources            []ResourceInput         `json:"resources,omitempty" maxItems:"2"`
	Outgoing             []AnnotationFriendInput `json:"outgoing,omitempty"`
}

type AnnotationHistory struct {
	ID        string          `json:"id"`
	ActorName string          `json:"actor_name"`
	CreatedAt time.Time       `json:"created_at"`
	Revision  int64           `json:"revision"`
	AuditID   string          `json:"site_audit_id,omitempty"`
	Reason    string          `json:"reason,omitempty"`
	Source    string          `json:"source"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
}

type annotationPage[T any] struct {
	Items    []T   `json:"items"`
	Page     int32 `json:"page"`
	PageSize int32 `json:"page_size"`
	Total    int64 `json:"total"`
}

type AnnotationStats struct {
	Total               int64            `json:"total"`
	Annotated           int64            `json:"annotated"`
	Unreviewed          int64            `json:"unreviewed"`
	Blog                int64            `json:"blog"`
	Hybrid              int64            `json:"hybrid"`
	NonBlog             int64            `json:"non_blog"`
	InvalidURLCount     int64            `json:"invalid_url_count"`
	ActorAnnotated      int64            `json:"actor_annotated"`
	ActorTodayAnnotated int64            `json:"actor_today_annotated"`
	Stages              AnnotationStages `json:"stages"`
}

type AnnotationStageCount struct {
	Blocked   int64 `json:"blocked"`
	Pending   int64 `json:"pending"`
	Completed int64 `json:"completed"`
}

type AnnotationStages struct {
	Quick   AnnotationStageCount `json:"quick"`
	Friends AnnotationStageCount `json:"friends"`
	Basic   AnnotationStageCount `json:"basic"`
}

type AnnotationNext struct {
	ShortID string `json:"short_id"`
}
