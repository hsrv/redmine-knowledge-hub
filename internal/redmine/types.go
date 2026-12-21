package redmine

import "context"

// Raw Redmine API structs

type IDName struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type RawCustomField struct {
	ID    int         `json:"id"`
	Name  string      `json:"name"`
	Value interface{} `json:"value"`
}

type RawAttachment struct {
	ID          int    `json:"id"`
	Filename    string `json:"filename"`
	Filesize    int64  `json:"filesize"`
	ContentType string `json:"content_type"`
	Description string `json:"description"`
	ContentURL  string `json:"content_url"`
	Author      IDName `json:"author"`
	CreatedOn   string `json:"created_on"`
}

type RawJournal struct {
	ID        int    `json:"id"`
	User      IDName `json:"user"`
	Notes     string `json:"notes"`
	CreatedOn string `json:"created_on"`
}

type RawParent struct {
	ID int `json:"id"`
}

type RawRelation struct {
	ID           int    `json:"id"`
	IssueID      int    `json:"issue_id"`
	IssueToID    int    `json:"issue_to_id"`
	RelationType string `json:"relation_type"`
}

type RawIssue struct {
	ID           int              `json:"id"`
	Project      IDName           `json:"project"`
	Tracker      IDName           `json:"tracker"`
	Status       IDName           `json:"status"`
	Author       IDName           `json:"author"`
	AssignedTo   *IDName          `json:"assigned_to,omitempty"`
	Subject      string           `json:"subject"`
	Description  string           `json:"description"`
	Parent       *RawParent       `json:"parent,omitempty"`
	CustomFields []RawCustomField `json:"custom_fields,omitempty"`
	Attachments  []RawAttachment  `json:"attachments,omitempty"`
	Journals     []RawJournal     `json:"journals,omitempty"`
	Relations    []RawRelation    `json:"relations,omitempty"`
	CreatedOn    string           `json:"created_on"`
	UpdatedOn    string           `json:"updated_on"`
	LockVersion  int              `json:"lock_version"`
}

type IssuesResponse struct {
	Issues     []RawIssue `json:"issues"`
	TotalCount int        `json:"total_count"`
	Offset     int        `json:"offset"`
	Limit      int        `json:"limit"`
}

type IssueDetailResponse struct {
	Issue RawIssue `json:"issue"`
}

// CreateArticleRequest is the input for creating a new article or SOS ticket.
type CreateArticleRequest struct {
	Subject          string   `json:"subject"`
	Description      string   `json:"description"`
	KBType           string   `json:"kbType"`
	IsRoutine        bool     `json:"isRoutine"`
	Emoji            string   `json:"emoji,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	IsAnonymous      bool     `json:"isAnonymous,omitempty"`
	SummaryIDs       []int    `json:"summaryIds,omitempty"`
	ParentID         int      `json:"parentId,omitempty"`
	AuthorDisplay    string   `json:"-"`
	ForceDraftStatus bool     `json:"draft,omitempty"`
}

// UpdateArticleRequest is the input for brushing up / updating an existing article.
type UpdateArticleRequest struct {
	Subject     *string  `json:"subject,omitempty"`
	Description *string  `json:"description,omitempty"`
	KBType      *string  `json:"kbType,omitempty"`
	Emoji       *string  `json:"emoji,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	HasTags     bool     `json:"-"`
	Notes       string   `json:"notes,omitempty"`
}

// AttachmentData represents a proxied file stream/bytes.
type AttachmentData struct {
	Filename    string
	ContentType string
	Data        []byte
}

// Store is the unified interface implemented by both LiveClient and DemoStore.
type Store interface {
	ListRawIssues(ctx context.Context) ([]RawIssueWithProject, error)
	GetRawIssue(ctx context.Context, id int) (RawIssueWithProject, error)
	ToggleHelpful(ctx context.Context, id int, user string, today string) (bool, error)
	AddComment(ctx context.Context, id int, notes string, resolveSOS bool, user string) error
	SetArchived(ctx context.Context, id int, archived bool, user string) error
	CreateArticle(ctx context.Context, req CreateArticleRequest) (int, error)
	UpdateArticle(ctx context.Context, id int, req UpdateArticleRequest, user string) error
	GetAttachment(ctx context.Context, attachmentID int) (*AttachmentData, error)
	InvalidateCache()
	IsDemo() bool
}

// RawIssueWithProject pairs a RawIssue with the configured project identifier it was fetched from.
type RawIssueWithProject struct {
	ProjectID string
	Issue     RawIssue
}
