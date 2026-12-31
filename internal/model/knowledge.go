package model

import "time"

// Article types (kb_type)
const (
	TypeProcedure = "手順書"
	TypeMemo      = "業務メモ"
	TypeSOS       = "困りごと"
	TypeSummary   = "まとめ"
)

// Status kinds
const (
	StatusPublished = "published"
	StatusDraft     = "draft"
	StatusResolved  = "resolved"
	StatusArchived  = "archived"
)

// Reactions stores unified daily-repeatable "helpful" reaction counts in kb_reactions_json / reactions.json.
// Daily maps lowercased user -> last clicked date ("YYYY-MM-DD").
// History maps lowercased user -> sorted unique clicked dates ("YYYY-MM-DD") for multi-day badge counting.
type Reactions struct {
	HelpfulCount int                 `json:"helpfulCount"`
	Daily        map[string]string   `json:"daily,omitempty"`
	History      map[string][]string `json:"history,omitempty"`
}

// StaleFlag stores stale report metadata (with optional reason) and latest verification metadata.
type StaleFlag struct {
	Flagged    bool   `json:"flagged"`
	Reason     string `json:"reason,omitempty"`
	ReportedAt string `json:"reportedAt,omitempty"`
	ReportedBy string `json:"reportedBy,omitempty"`
	VerifiedAt string `json:"verifiedAt,omitempty"`
	VerifiedBy string `json:"verifiedBy,omitempty"`
}

// Attachment represents a Redmine issue attachment served via backend proxy.
type Attachment struct {
	ID          int    `json:"id"`
	Filename    string `json:"filename"`
	Filesize    int64  `json:"filesize"`
	ContentType string `json:"contentType"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	CreatedOn   string `json:"createdOn,omitempty"`
	ProxyURL    string `json:"proxyUrl"`
	IsPDF       bool   `json:"isPdf"`
	IsImage     bool   `json:"isImage"`
	IsZIP       bool   `json:"isZip"`
}

// Journal represents a comment/reply on a Redmine issue.
type Journal struct {
	ID        int       `json:"id"`
	Author    string    `json:"author"`
	Notes     string    `json:"notes"`
	CreatedOn time.Time `json:"createdOn"`
}

// SECIBadge represents an infinitely leveled half-year seasonal badge with all-time best level.
type SECIBadge struct {
	Code       string `json:"code"`       // "S", "E", "C", "I"
	Label      string `json:"label"`      // e.g. "ナレッジ執筆者"
	Condition  string `json:"condition"`  // short condition label
	Count      int    `json:"count"`      // current half-year count
	Level      int    `json:"level"`      // current half-year level (0..∞)
	BestLevel  int    `json:"bestLevel"`  // all-time highest half-year level
	PrevTarget int    `json:"prevTarget"` // threshold for current level
	NextTarget int    `json:"nextTarget"` // always > Count (infinite leveling)
}

// RecentLevelUp highlights a team member's badge milestone without creating a competitive ranking.
type RecentLevelUp struct {
	Author string `json:"author"`
	Code   string `json:"code"`
	Label  string `json:"label"`
	Level  int    `json:"level"`
}

// MonthlyTrend holds flow & adoption metrics for a single calendar month (YYYY-MM).
type MonthlyTrend struct {
	Month        string `json:"month"`        // "2026-12"
	Label        string `json:"label"`        // "12月"
	Created      int    `json:"created"`      // newly created articles
	Comments     int    `json:"comments"`     // comments posted
	Activities   int    `json:"activities"`   // created + updated + comments
	ActiveUsers  int    `json:"activeUsers"`  // unique participating members
	FreshRatePct int    `json:"freshRatePct"` // % of articles updated within 1 year as of month end
	ResolvedSOS  int    `json:"resolvedSos"`  // SOS resolved in this month
	Views        int    `json:"views"`        // recorded views in this month
	Helpful      int    `json:"helpful"`      // helpful reactions in this month
}

// PeriodAvg holds monthly average metrics for before/after launch comparison.
type PeriodAvg struct {
	Months         int     `json:"months"`
	AvgActivities  float64 `json:"avgActivities"`
	AvgActiveUsers float64 `json:"avgActiveUsers"`
	AvgResolvedSOS float64 `json:"avgResolvedSos"`
}

// BeforeAfterStats compares pre-launch (Redmine-only) vs post-launch monthly averages.
type BeforeAfterStats struct {
	LaunchMonth string    `json:"launchMonth"`
	Before      PeriodAvg `json:"before"`
	After       PeriodAvg `json:"after"`
}

// DashboardData aggregates adoption KPIs, 6-month flow trends, and half-year seasonal badges.
type DashboardData struct {
	SeasonLabel    string            `json:"seasonLabel"`
	StatsSince     string            `json:"statsSince,omitempty"`
	ActiveUsers30d int               `json:"activeUsers30d"`
	FreshRatePct   int             `json:"freshRatePct"`
	MonthlyFlow30d int             `json:"monthlyFlow30d"`
	Views30d       int             `json:"views30d"`
	TotalViews     int             `json:"totalViews"`
	Helpful30d     int             `json:"helpful30d"`
	TotalHelpful   int             `json:"totalHelpful"`
	TotalSOS       int             `json:"totalSos"`
	ResolvedSOS    int             `json:"resolvedSos"`
	OpenSOS        int             `json:"openSos"`
	MonthlyTrends  []MonthlyTrend    `json:"monthlyTrends"`
	BeforeAfter    *BeforeAfterStats `json:"beforeAfter,omitempty"`
	MyBadges       []SECIBadge       `json:"myBadges"`
	RecentLevelUps []RecentLevelUp `json:"recentLevelUps"`
}

// Article is the unified representation of a Redmine issue across configured projects.
type Article struct {
	ID               int          `json:"id"`
	ProjectID        string       `json:"projectId"`
	ProjectLabel     string       `json:"projectLabel"`
	ProjectBadge     string       `json:"projectBadge,omitempty"`
	IsRoutine        bool         `json:"isRoutine"`
	Subject          string       `json:"subject"`
	Description      string       `json:"description"`
	Excerpt          string       `json:"excerpt"`
	KBType           string       `json:"kbType"`
	Emoji            string       `json:"emoji"`
	Tags             []string     `json:"tags"`
	Author           string       `json:"author"`
	AuthorKey        string       `json:"authorKey"`
	AssignedTo       string       `json:"assignedTo,omitempty"`
	StatusName       string       `json:"statusName"`
	StatusKind       string       `json:"statusKind"`
	Archived         bool         `json:"archived"`
	ParentID         int          `json:"parentId,omitempty"`
	ChildIDs         []int        `json:"childIds,omitempty"`
	ManualSummaryIDs []int        `json:"manualSummaryIds,omitempty"`
	IsSummary        bool         `json:"isSummary"`
	SummarySource    string       `json:"summarySource,omitempty"` // "parent" | "manual" | "both"
	Reactions        Reactions    `json:"reactions"`
	HelpfulCount     int          `json:"helpfulCount"`
	UniqueHelpful    int          `json:"uniqueHelpful"`
	RecentHelpful30d int          `json:"recentHelpful30d,omitempty"`
	ViewCount        int          `json:"viewCount"`
	IsStaleByAge     bool         `json:"isStaleByAge"`
	Attachments      []Attachment `json:"attachments,omitempty"`
	AttachmentCount  int          `json:"attachmentCount"`
	HasPDF           bool         `json:"hasPdf"`
	HasSkillZip      bool         `json:"hasSkillZip"`
	Journals         []Journal        `json:"journals,omitempty"`
	Relations        []TicketRelation `json:"relations,omitempty"`
	CommentCount     int              `json:"commentCount"`
	CreatedOn        time.Time    `json:"createdOn"`
	UpdatedOn        time.Time    `json:"updatedOn"`
	LockVersion      int          `json:"lockVersion"`
	RedmineURL       string       `json:"redmineUrl"`
}

// SummaryNavItem is a lightweight step reference inside a Summary Knowledge view.
type SummaryNavItem struct {
	ID           int    `json:"id"`
	Subject      string `json:"subject"`
	Emoji        string `json:"emoji"`
	KBType       string `json:"kbType"`
	ProjectBadge string `json:"projectBadge,omitempty"`
	Archived     bool   `json:"archived"`
}

// SummaryContext gives a child article breadcrumbs, prev/next navigation, and full step outline.
type SummaryContext struct {
	SummaryID    int              `json:"summaryId"`
	SummaryTitle string           `json:"summaryTitle"`
	SummaryEmoji string           `json:"summaryEmoji"`
	Index        int              `json:"index"`
	Total        int              `json:"total"`
	Prev         *SummaryNavItem  `json:"prev,omitempty"`
	Next         *SummaryNavItem  `json:"next,omitempty"`
	Steps        []SummaryNavItem `json:"steps,omitempty"`
}

// TicketRelation represents a Redmine standard issue relation (relates, blocks, duplicates, etc.).
type TicketRelation struct {
	IssueID      int    `json:"issueId"`
	RelationType string `json:"relationType"`
	InHub        bool   `json:"inHub"`
	Subject      string `json:"subject,omitempty"`
	Emoji        string `json:"emoji,omitempty"`
	RedmineURL   string `json:"redmineUrl,omitempty"`
}

// ArticleDetail is returned by GET /api/articles/{id}.
type ArticleDetail struct {
	Article         Article          `json:"article"`
	SummaryChildren []SummaryNavItem `json:"summaryChildren,omitempty"`
	ParentContexts  []SummaryContext `json:"parentContexts,omitempty"`
}

// Spotlight groups non-competitive highlights for the sidebar.
type Spotlight struct {
	RecentlyUsed      []Article `json:"recentlyUsed"`
	RecentlyRefreshed []Article `json:"recentlyRefreshed"`
	OpenSOS           []Article `json:"openSos"`
	MostViewed        []Article `json:"mostViewed"`
}

// SkillEntry represents a downloadable Agent Skill (built-in or from Copilotスキル tagged article).
type SkillEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	DownloadURL string `json:"downloadUrl"`
	Source      string `json:"source"` // "builtin" | "article"
	ArticleID   int    `json:"articleId,omitempty"`
	Filename    string `json:"filename"`
	Filesize    int64  `json:"filesize,omitempty"`
}

// SimilarCandidate represents a primary duplicate-check hit across all projects.
type SimilarCandidate struct {
	ID           int      `json:"id"`
	ProjectID    string   `json:"projectId"`
	ProjectBadge string   `json:"projectBadge,omitempty"`
	KBType       string   `json:"kbType"`
	Emoji        string   `json:"emoji"`
	Subject      string   `json:"subject"`
	Tags         []string `json:"tags"`
	Excerpt      string   `json:"excerpt"`
	Score        float64  `json:"score"`
	Reasons      []string `json:"reasons"`
	RedmineURL   string   `json:"redmineUrl"`
}

// BoardConfigInfo exposes safe non-secret metadata to the frontend.
type BoardConfigInfo struct {
	Title           string            `json:"title"`
	Subtitle        string            `json:"subtitle"`
	DemoMode        bool              `json:"demoMode"`
	RedmineBaseURL  string            `json:"redmineBaseUrl"`
	PublicURL       string            `json:"publicUrl"`
	StaleDays       int               `json:"staleDays"`
	TextFormatting  string            `json:"textFormatting"`
	ArticleMacroMap map[string]string `json:"articleMacroMap"`
	Copilot         CopilotPublicInfo `json:"copilot"`
}

type CopilotPublicInfo struct {
	DeepLinkBase  string `json:"deepLinkBase"`
	SearchAgent   string `json:"searchAgent,omitempty"`
	SubmitAgent   string `json:"submitAgent,omitempty"`
	DecisionModel string `json:"decisionModel"`
}

type ProjectSummary struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Badge         string `json:"badge,omitempty"`
	DefaultKBType string `json:"defaultKbType"`
	IsRoutine     bool   `json:"isRoutine"`
	Count         int    `json:"count"`
}

// BoardData is the main payload returned by GET /api/board.
type BoardData struct {
	GeneratedAt    time.Time              `json:"generatedAt"`
	Today          string                 `json:"today"`
	CurrentUser    string                 `json:"currentUser"`
	CurrentUserKey string                 `json:"currentUserKey,omitempty"`
	Favorites      []int                  `json:"favorites"`
	Config      BoardConfigInfo        `json:"config"`
	Projects    []ProjectSummary       `json:"projects"`
	Articles    []Article              `json:"articles"`
	Spotlight   Spotlight              `json:"spotlight"`
	Dashboard   DashboardData          `json:"dashboard"`
	Skills      []SkillEntry           `json:"skills"`
	ArticleMap  map[int]SummaryNavItem `json:"articleMap"`
}

type TagCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}
