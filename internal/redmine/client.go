package redmine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/cache"
	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

const (
	maxLockRetries       = 3
	maxAttachmentBytes   = 32 << 20 // 32 MiB proxy limit
	redminePageLimit     = 100
	maxProjectConcurrent = 4
)

var (
	errConflict = errors.New("redmine lock_version conflict (HTTP 409)")
	errNoop     = errors.New("no-op update")
)

type cachedDetail struct {
	item      RawIssueWithProject
	expiresAt time.Time
}

type cachedJournals struct {
	updatedOn string
	journals  []RawJournal
}

// LiveClient talks to a real Redmine REST API across multiple projects with singleflight TTL+SWR caching.
type LiveClient struct {
	cfg          *config.Config
	httpClient   *http.Client
	listCache    *cache.TTLCache[[]RawIssueWithProject]
	detailMu     sync.RWMutex
	detailCache  map[int]cachedDetail
	journalMu    sync.RWMutex
	journalCache map[int]cachedJournals
	attachMu     sync.RWMutex
	attachCache  map[int]RawAttachment
	projMapMu    sync.RWMutex
	projectIDMap map[int]string // Redmine numeric project.id -> configured project.id (never expires on SWR)
	issueLocksMu sync.Mutex
	issueLocks   map[int]*sync.Mutex
}

func NewLiveClient(cfg *config.Config) *LiveClient {
	return &LiveClient{
		cfg:          cfg,
		detailCache:  make(map[int]cachedDetail),
		journalCache: make(map[int]cachedJournals),
		attachCache:  make(map[int]RawAttachment),
		projectIDMap: make(map[int]string),
		issueLocks:   make(map[int]*sync.Mutex),
		httpClient: &http.Client{
			Timeout: cfg.Redmine.Timeout(),
			// Prevent following 3xx redirects to arbitrary hosts (SSRF & API key leak hardening).
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		listCache: cache.New[[]RawIssueWithProject](cfg.Redmine.CacheTTL()),
	}
}

func (c *LiveClient) lockIssue(id int) func() {
	c.issueLocksMu.Lock()
	if c.issueLocks == nil {
		c.issueLocks = make(map[int]*sync.Mutex)
	}
	m, ok := c.issueLocks[id]
	if !ok {
		m = &sync.Mutex{}
		c.issueLocks[id] = m
	}
	c.issueLocksMu.Unlock()
	m.Lock()
	return m.Unlock
}

func (c *LiveClient) IsDemo() bool { return false }
func (c *LiveClient) InvalidateCache() {
	c.listCache.Invalidate()
	c.detailMu.Lock()
	c.detailCache = make(map[int]cachedDetail)
	c.detailMu.Unlock()
}

// ListRawIssues fetches all issues across all configured projects in parallel using singleflight SWR caching.
func (c *LiveClient) ListRawIssues(ctx context.Context) ([]RawIssueWithProject, error) {
	staleWindow := c.cfg.Redmine.CacheTTL() * 5
	return c.listCache.GetOrFetchSWR(ctx, staleWindow, func(fetchCtx context.Context) ([]RawIssueWithProject, error) {
		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			all     []RawIssueWithProject
			firstMu sync.Mutex
			firstEr error
		)
		sem := make(chan struct{}, maxProjectConcurrent)

		for _, proj := range c.cfg.Projects {
			p := proj
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				issues, err := c.fetchProjectIssues(fetchCtx, p.ID)
				if err != nil {
					firstMu.Lock()
					if firstEr == nil {
						firstEr = fmt.Errorf("fetch project %s: %w", p.ID, err)
					}
					firstMu.Unlock()
					return
				}
				mu.Lock()
				for _, iss := range issues {
					all = append(all, RawIssueWithProject{ProjectID: p.ID, Issue: iss})
				}
				mu.Unlock()
				c.recordProjectIDs(p.ID, issues...)
				c.cacheIssueAttachments(issues...)
			}()
		}
		wg.Wait()
		if firstEr != nil {
			return nil, firstEr
		}
		// Redmine GET /issues.json cannot include journals; enrich recent issues from
		// journalCache (keyed by updated_on) and fetch missing journals for recently updated issues.
		c.enrichListJournals(fetchCtx, all)
		return all, nil
	})
}

func (c *LiveClient) enrichListJournals(ctx context.Context, all []RawIssueWithProject) {
	cutoff := time.Now().Add(-185 * 24 * time.Hour) // cover current fiscal half-year
	const maxFetchPerRefresh = 60
	var needFetch []int

	c.journalMu.RLock()
	for i := range all {
		iss := &all[i].Issue
		if len(iss.Journals) > 0 {
			continue
		}
		if entry, ok := c.journalCache[iss.ID]; ok && entry.updatedOn == iss.UpdatedOn {
			iss.Journals = entry.journals
			continue
		}
		if len(needFetch) < maxFetchPerRefresh {
			if upd := parseRedmineTime(iss.UpdatedOn); !upd.IsZero() && upd.After(cutoff) {
				needFetch = append(needFetch, i)
			}
		}
	}
	c.journalMu.RUnlock()

	if len(needFetch) == 0 {
		return
	}

	jCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	sem := make(chan struct{}, maxProjectConcurrent)
	for _, idx := range needFetch {
		i := idx
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-jCtx.Done():
				return
			}
			defer func() { <-sem }()

			issID := all[i].Issue.ID
			u := fmt.Sprintf("%s/issues/%d.json?include=journals", c.cfg.Redmine.BaseURL, issID)
			var resp IssueDetailResponse
			if err := c.doJSON(jCtx, http.MethodGet, u, nil, &resp); err != nil {
				return
			}
			c.journalMu.Lock()
			c.journalCache[issID] = cachedJournals{
				updatedOn: all[i].Issue.UpdatedOn,
				journals:  resp.Issue.Journals,
			}
			c.journalMu.Unlock()
			all[i].Issue.Journals = resp.Issue.Journals
		}()
	}
	wg.Wait()
}

func (c *LiveClient) fetchProjectIssues(ctx context.Context, projectID string) ([]RawIssue, error) {
	var result []RawIssue
	offset := 0
	for {
		u := fmt.Sprintf("%s/issues.json?project_id=%s&status_id=*&include=attachments&limit=%d&offset=%d",
			c.cfg.Redmine.BaseURL, url.QueryEscape(projectID), redminePageLimit, offset)
		var page IssuesResponse
		if err := c.doJSON(ctx, http.MethodGet, u, nil, &page); err != nil {
			return nil, err
		}
		result = append(result, page.Issues...)
		offset += len(page.Issues)
		if len(page.Issues) == 0 || offset >= page.TotalCount {
			break
		}
	}
	return result, nil
}

// GetRawIssue fetches a single issue with attachments, journals, and relations using a short TTL cache.
func (c *LiveClient) GetRawIssue(ctx context.Context, id int) (RawIssueWithProject, error) {
	now := time.Now()
	c.detailMu.RLock()
	if entry, ok := c.detailCache[id]; ok && !now.After(entry.expiresAt) {
		c.detailMu.RUnlock()
		return entry.item, nil
	}
	c.detailMu.RUnlock()

	item, err := c.fetchRawIssueUncached(ctx, id)
	if err != nil {
		return RawIssueWithProject{}, err
	}
	c.detailMu.Lock()
	if len(c.detailCache) > 256 {
		for k, v := range c.detailCache {
			if now.After(v.expiresAt) {
				delete(c.detailCache, k)
			}
		}
	}
	c.detailCache[id] = cachedDetail{item: item, expiresAt: now.Add(c.cfg.Redmine.CacheTTL())}
	c.detailMu.Unlock()
	return item, nil
}

func (c *LiveClient) fetchRawIssueUncached(ctx context.Context, id int) (RawIssueWithProject, error) {
	u := fmt.Sprintf("%s/issues/%d.json?include=attachments,journals,relations", c.cfg.Redmine.BaseURL, id)
	var resp IssueDetailResponse
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &resp); err != nil {
		return RawIssueWithProject{}, err
	}
	// Keep journalCache and attachCache warm whenever an article detail is fetched.
	c.journalMu.Lock()
	c.journalCache[resp.Issue.ID] = cachedJournals{
		updatedOn: resp.Issue.UpdatedOn,
		journals:  resp.Issue.Journals,
	}
	c.journalMu.Unlock()
	c.cacheIssueAttachments(resp.Issue)

	// Resolve project identifier against configured projects (SWR-safe: uses permanent projectIDMap
	// and inspects the returned list slice directly rather than relying on non-expired listCache.Get()).
	projID := c.matchProjectID(resp.Issue.Project)
	if projID == "" {
		if list, listErr := c.ListRawIssues(ctx); listErr == nil {
			for _, item := range list {
				if item.Issue.Project.ID == resp.Issue.Project.ID {
					projID = item.ProjectID
					c.recordProjectIDs(item.ProjectID, item.Issue)
					break
				}
			}
			if projID == "" {
				projID = c.matchProjectID(resp.Issue.Project)
			}
		}
	}
	if projID == "" {
		return RawIssueWithProject{}, fmt.Errorf("issue #%d does not belong to configured projects", id)
	}
	return RawIssueWithProject{ProjectID: projID, Issue: resp.Issue}, nil
}

func (c *LiveClient) recordProjectIDs(cfgProjectID string, issues ...RawIssue) {
	if cfgProjectID == "" {
		return
	}
	c.projMapMu.Lock()
	if c.projectIDMap == nil {
		c.projectIDMap = make(map[int]string)
	}
	for _, iss := range issues {
		if iss.Project.ID > 0 {
			c.projectIDMap[iss.Project.ID] = cfgProjectID
		}
	}
	c.projMapMu.Unlock()
}

func (c *LiveClient) matchProjectID(p IDName) string {
	for _, cfgP := range c.cfg.Projects {
		if strings.EqualFold(cfgP.ID, p.Name) || cfgP.ID == strconv.Itoa(p.ID) || strings.EqualFold(cfgP.Label, p.Name) {
			return cfgP.ID
		}
	}
	if p.ID > 0 {
		c.projMapMu.RLock()
		mapped := c.projectIDMap[p.ID]
		c.projMapMu.RUnlock()
		if mapped != "" {
			return mapped
		}
	}
	// Fallback: check cached list to see which configured project owns this project ID.
	if cached, ok := c.listCache.Get(); ok {
		for _, item := range cached {
			if item.Issue.Project.ID == p.ID {
				return item.ProjectID
			}
		}
	}
	return ""
}

// ToggleHelpful increments helpfulCount on a new day, or cancels/toggles off when clicked again on the same day.
func (c *LiveClient) ToggleHelpful(ctx context.Context, id int, user string, today string) (bool, error) {
	cfID := c.cfg.Mapping.CustomFields.KBReactionsJSONID
	cfName := c.cfg.Mapping.CustomFields.KBReactionsName
	var added bool

	err := c.updateWithLockRetry(ctx, id, "", func(issue RawIssue) (map[string]interface{}, error) {
		fieldID := resolveCFID(issue.CustomFields, cfID, cfName)
		if fieldID <= 0 {
			return nil, fmt.Errorf("custom field %q not found on issue #%d", cfName, id)
		}
		raw := getCFString(issue.CustomFields, cfID, cfName)
		reac := ParseReactionsJSON(raw)
		added = toggleDailyHelpful(&reac, user, today)
		encoded, err := json.Marshal(reac)
		if err != nil {
			return nil, err
		}
		payload := map[string]interface{}{
			"custom_fields": []map[string]interface{}{
				{"id": fieldID, "value": string(encoded)},
			},
		}
		if issue.LockVersion > 0 {
			payload["lock_version"] = issue.LockVersion
		}
		return payload, nil
	})
	if err == nil {
		c.InvalidateCache()
	}
	return added, err
}

var mentionRe = regexp.MustCompile(`(?:^|[\s(（])@([a-zA-Z0-9._-]+)`)

// AddComment posts a journal comment as the real user (via X-Redmine-Switch-User when enabled),
// automatically adds @mentioned users as Redmine watchers for native email notification,
// and appends the Knowledge Hub article URL to the comment footer.
func (c *LiveClient) AddComment(ctx context.Context, id int, notes string, resolveSOS bool, user string) error {
	switchUser := c.cfg.ResolveRedmineLogin(user)
	bodyText := strings.TrimSpace(notes)

	for _, m := range mentionRe.FindAllStringSubmatch(bodyText, 5) {
		if len(m) > 1 {
			c.tryAddWatcherByName(ctx, id, m[1])
		}
	}

	if switchUser == "" && user != "" {
		bodyText = fmt.Sprintf("[%s]\n%s", user, bodyText)
	}
	if c.cfg.Server.PublicURL != "" {
		bodyText = fmt.Sprintf("%s\n\n---\nKnowledge Hub: %s/?article=%d", bodyText, c.cfg.Server.PublicURL, id)
	}

	err := c.updateWithLockRetry(ctx, id, switchUser, func(issue RawIssue) (map[string]interface{}, error) {
		payload := map[string]interface{}{
			"notes": bodyText,
		}
		if issue.LockVersion > 0 {
			payload["lock_version"] = issue.LockVersion
		}
		if resolveSOS && c.cfg.Mapping.Statuses.ResolvedStatusID > 0 {
			payload["status_id"] = c.cfg.Mapping.Statuses.ResolvedStatusID
		}
		return payload, nil
	})
	if err == nil {
		c.InvalidateCache()
	}
	return err
}

func (c *LiveClient) tryAddWatcherByName(ctx context.Context, issueID int, name string) {
	u := fmt.Sprintf("%s/users.json?name=%s&limit=1", c.cfg.Redmine.BaseURL, url.QueryEscape(name))
	var resp struct {
		Users []struct {
			ID int `json:"id"`
		} `json:"users"`
	}
	if err := c.doJSON(ctx, http.MethodGet, u, nil, &resp); err != nil || len(resp.Users) == 0 {
		return
	}
	watchURL := fmt.Sprintf("%s/issues/%d/watchers.json", c.cfg.Redmine.BaseURL, issueID)
	_ = c.doJSON(ctx, http.MethodPost, watchURL, map[string]int{"user_id": resp.Users[0].ID}, nil)
}

// SetArchived changes the Redmine status to archived (or back to published).
func (c *LiveClient) SetArchived(ctx context.Context, id int, archived bool, user string) error {
	statusID := c.cfg.Mapping.Statuses.ArchiveStatusID
	if archived && statusID <= 0 {
		return errors.New("mapping.statuses.archive_status_id must be configured to archive issues in Redmine")
	}
	unarchiveStatusID := c.cfg.Mapping.Statuses.PublishedStatusID
	if !archived && unarchiveStatusID <= 0 {
		unarchiveStatusID = c.resolvePublishedStatusID(ctx)
	}
	err := c.updateWithLockRetry(ctx, id, c.cfg.ResolveRedmineLogin(user), func(issue RawIssue) (map[string]interface{}, error) {
		payload := map[string]interface{}{}
		if issue.LockVersion > 0 {
			payload["lock_version"] = issue.LockVersion
		}
		if archived {
			payload["status_id"] = statusID
			payload["notes"] = fmt.Sprintf("ナレッジサイトよりアーカイブされました（操作者: %s）", user)
		} else {
			payload["status_id"] = unarchiveStatusID
			payload["notes"] = fmt.Sprintf("ナレッジサイトよりアーカイブ解除されました（操作者: %s）", user)
		}
		return payload, nil
	})
	if err == nil {
		c.InvalidateCache()
	}
	return err
}

func (c *LiveClient) resolvePublishedStatusID(ctx context.Context) int {
	var resp struct {
		IssueStatuses []struct {
			ID       int    `json:"id"`
			Name     string `json:"name"`
			IsClosed bool   `json:"is_closed"`
		} `json:"issue_statuses"`
	}
	if err := c.doJSON(ctx, http.MethodGet, c.cfg.Redmine.BaseURL+"/issue_statuses.json", nil, &resp); err == nil {
		for _, s := range resp.IssueStatuses {
			if matchesAny(s.Name, c.cfg.Mapping.Statuses.PublishedNames) {
				return s.ID
			}
		}
		for _, s := range resp.IssueStatuses {
			if !s.IsClosed {
				return s.ID
			}
		}
	}
	return 1
}

// CreateArticle creates a new Redmine issue with server-side project_id routing enforcement.
func (c *LiveClient) CreateArticle(ctx context.Context, req CreateArticleRequest) (int, error) {
	proj, err := c.cfg.ResolveCreateProject(req.KBType, req.IsRoutine)
	if err != nil {
		return 0, err
	}

	issuePayload := map[string]interface{}{
		"project_id":  proj.ID,
		"subject":     strings.TrimSpace(req.Subject),
		"description": req.Description,
	}

	// Tracker ID selection
	switch req.KBType {
	case model.TypeSOS:
		if c.cfg.Mapping.Trackers.SOSID > 0 {
			issuePayload["tracker_id"] = c.cfg.Mapping.Trackers.SOSID
		}
	case model.TypeSummary:
		if c.cfg.Mapping.Trackers.SummaryID > 0 {
			issuePayload["tracker_id"] = c.cfg.Mapping.Trackers.SummaryID
		}
	default:
		if proj.DefaultTrackerID > 0 {
			issuePayload["tracker_id"] = proj.DefaultTrackerID
		} else if c.cfg.Mapping.Trackers.KnowledgeID > 0 {
			issuePayload["tracker_id"] = c.cfg.Mapping.Trackers.KnowledgeID
		}
	}

	if req.ParentID > 0 {
		issuePayload["parent_issue_id"] = req.ParentID
	}

	cf := c.cfg.Mapping.CustomFields
	var cfList []map[string]interface{}
	addCF := func(id int, val string) {
		if id > 0 && val != "" {
			cfList = append(cfList, map[string]interface{}{"id": id, "value": val})
		}
	}
	addCF(cf.KBTypeID, req.KBType)
	addCF(cf.KBEmojiID, req.Emoji)
	addCF(cf.KBTagsID, strings.Join(req.Tags, ","))
	if req.IsAnonymous && cf.KBAnonymousID > 0 {
		cfList = append(cfList, map[string]interface{}{"id": cf.KBAnonymousID, "value": "1"})
	}
	if len(req.SummaryIDs) > 0 && cf.KBSummaryIDsID > 0 {
		strs := make([]string, 0, len(req.SummaryIDs))
		for _, sid := range req.SummaryIDs {
			strs = append(strs, strconv.Itoa(sid))
		}
		cfList = append(cfList, map[string]interface{}{"id": cf.KBSummaryIDsID, "value": strings.Join(strs, ",")})
	}
	if len(cfList) > 0 {
		issuePayload["custom_fields"] = cfList
	}

	body := map[string]interface{}{"issue": issuePayload}
	var resp IssueDetailResponse
	u := fmt.Sprintf("%s/issues.json", c.cfg.Redmine.BaseURL)
	if err := c.doJSONAs(ctx, http.MethodPost, u, body, &resp, c.cfg.ResolveRedmineLogin(req.AuthorDisplay)); err != nil {
		return 0, err
	}
	c.InvalidateCache()
	return resp.Issue.ID, nil
}

// UpdateArticle updates an existing article (e.g. brushing up instead of creating a duplicate).
func (c *LiveClient) UpdateArticle(ctx context.Context, id int, req UpdateArticleRequest, user string) error {
	cf := c.cfg.Mapping.CustomFields
	err := c.updateWithLockRetry(ctx, id, c.cfg.ResolveRedmineLogin(user), func(issue RawIssue) (map[string]interface{}, error) {
		payload := map[string]interface{}{}
		if issue.LockVersion > 0 {
			payload["lock_version"] = issue.LockVersion
		}
		if req.Subject != nil && strings.TrimSpace(*req.Subject) != "" {
			payload["subject"] = strings.TrimSpace(*req.Subject)
		}
		if req.Description != nil {
			payload["description"] = *req.Description
		}
		if strings.TrimSpace(req.Notes) != "" {
			payload["notes"] = req.Notes
		} else if user != "" {
			payload["notes"] = fmt.Sprintf("ナレッジサイト経由で更新（%s）", user)
		}
		var cfList []map[string]interface{}
		if req.KBType != nil && strings.TrimSpace(*req.KBType) != "" {
			if fid := resolveCFID(issue.CustomFields, cf.KBTypeID, cf.KBTypeName); fid > 0 {
				cfList = append(cfList, map[string]interface{}{"id": fid, "value": *req.KBType})
			}
		}
		if req.Emoji != nil {
			if fid := resolveCFID(issue.CustomFields, cf.KBEmojiID, cf.KBEmojiName); fid > 0 {
				cfList = append(cfList, map[string]interface{}{"id": fid, "value": *req.Emoji})
			}
		}
		if req.HasTags {
			if fid := resolveCFID(issue.CustomFields, cf.KBTagsID, cf.KBTagsName); fid > 0 {
				cfList = append(cfList, map[string]interface{}{"id": fid, "value": strings.Join(req.Tags, ",")})
			}
		}
		if len(cfList) > 0 {
			payload["custom_fields"] = cfList
		}
		return payload, nil
	})
	if err == nil {
		c.InvalidateCache()
	}
	return err
}

func (c *LiveClient) cacheIssueAttachments(issues ...RawIssue) {
	c.attachMu.Lock()
	defer c.attachMu.Unlock()
	if c.attachCache == nil {
		c.attachCache = make(map[int]RawAttachment)
	}
	for _, iss := range issues {
		for _, att := range iss.Attachments {
			if att.ID > 0 {
				c.attachCache[att.ID] = att
			}
		}
	}
}

func (c *LiveClient) getCachedAttachment(attachmentID int) (RawAttachment, bool) {
	c.attachMu.RLock()
	defer c.attachMu.RUnlock()
	att, ok := c.attachCache[attachmentID]
	return att, ok
}

// GetAttachment fetches attachment metadata and binary content from Redmine (SSRF-safe).
// Prefers cached attachment metadata (content_url from /issues?include=attachments) to avoid
// redundant round-trips and Redmine environments where GET /attachments/{id}.json returns HTTP 406.
func (c *LiveClient) GetAttachment(ctx context.Context, attachmentID int) (*AttachmentData, error) {
	meta, haveMeta := c.getCachedAttachment(attachmentID)
	if !haveMeta {
		metaURL := fmt.Sprintf("%s/attachments/%d.json", c.cfg.Redmine.BaseURL, attachmentID)
		var resp struct {
			Attachment RawAttachment `json:"attachment"`
		}
		if err := c.doJSON(ctx, http.MethodGet, metaURL, nil, &resp); err == nil && resp.Attachment.ID > 0 {
			meta = resp.Attachment
			haveMeta = true
			c.attachMu.Lock()
			if c.attachCache == nil {
				c.attachCache = make(map[int]RawAttachment)
			}
			c.attachCache[attachmentID] = meta
			c.attachMu.Unlock()
		} else {
			// Fallback: refresh issue list once to populate attachCache from include=attachments.
			if _, listErr := c.ListRawIssues(ctx); listErr == nil {
				meta, haveMeta = c.getCachedAttachment(attachmentID)
			}
		}
	}

	contentURL := strings.TrimSpace(meta.ContentURL)
	if contentURL == "" {
		if meta.Filename != "" {
			contentURL = fmt.Sprintf("%s/attachments/download/%d/%s", c.cfg.Redmine.BaseURL, attachmentID, url.PathEscape(meta.Filename))
		} else {
			contentURL = fmt.Sprintf("%s/attachments/download/%d", c.cfg.Redmine.BaseURL, attachmentID)
		}
	}
	// SSRF guard: ensure contentURL stays on configured Redmine base_url host/scheme.
	if err := c.validateRedmineURL(contentURL); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, contentURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Redmine-API-Key", c.cfg.Redmine.APIKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("redmine attachment download HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachmentBytes))
	if err != nil {
		return nil, err
	}
	ct := meta.ContentType
	if ct == "" {
		ct = resp.Header.Get("Content-Type")
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	filename := meta.Filename
	if filename == "" {
		filename = fmt.Sprintf("attachment-%d", attachmentID)
	}
	return &AttachmentData{
		Filename:    filename,
		ContentType: ct,
		Data:        data,
	}, nil
}

func (c *LiveClient) validateRedmineURL(target string) error {
	base, err := url.Parse(c.cfg.Redmine.BaseURL)
	if err != nil {
		return err
	}
	u, err := url.Parse(target)
	if err != nil {
		return err
	}
	if u.User != nil {
		return fmt.Errorf("blocked URL with userinfo")
	}
	if !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return fmt.Errorf("blocked cross-origin attachment URL: %s", u.Host)
	}
	basePath := strings.TrimRight(base.Path, "/")
	if basePath != "" && u.Path != basePath && !strings.HasPrefix(u.Path, basePath+"/") {
		return fmt.Errorf("blocked URL outside redmine base path: %s", u.Path)
	}
	return nil
}

func (c *LiveClient) updateWithLockRetry(ctx context.Context, id int, switchUser string, build func(RawIssue) (map[string]interface{}, error)) error {
	unlock := c.lockIssue(id)
	defer unlock()
	for attempt := 0; attempt < maxLockRetries; attempt++ {
		raw, err := c.fetchRawIssueUncached(ctx, id)
		if err != nil {
			return err
		}
		issuePayload, err := build(raw.Issue)
		if err != nil {
			return err
		}
		u := fmt.Sprintf("%s/issues/%d.json", c.cfg.Redmine.BaseURL, id)
		err = c.doJSONAs(ctx, http.MethodPut, u, map[string]interface{}{"issue": issuePayload}, nil, switchUser)
		if err == nil {
			return nil
		}
		if errors.Is(err, errConflict) {
			time.Sleep(time.Duration(attempt+1) * 100 * time.Millisecond)
			continue
		}
		return err
	}
	return fmt.Errorf("failed to update issue #%d after %d lock_version retries", id, maxLockRetries)
}

func (c *LiveClient) doJSON(ctx context.Context, method, targetURL string, reqBody interface{}, out interface{}) error {
	return c.doJSONAs(ctx, method, targetURL, reqBody, out, "")
}

func (c *LiveClient) doJSONAs(ctx context.Context, method, targetURL string, reqBody interface{}, out interface{}, switchUser string) error {
	if err := c.validateRedmineURL(targetURL); err != nil {
		return err
	}
	var encodedBody []byte
	if reqBody != nil {
		var err error
		encodedBody, err = json.Marshal(reqBody)
		if err != nil {
			return err
		}
	}

	maxAttempts := 1
	if method == http.MethodGet {
		maxAttempts = 2 // retry once on transient idle keep-alive EOF / connection reset
	}
	var resp *http.Response
	var doErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		var bodyReader io.Reader
		if encodedBody != nil {
			bodyReader = bytes.NewReader(encodedBody)
		}
		req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
		if err != nil {
			return err
		}
		req.Header.Set("X-Redmine-API-Key", c.cfg.Redmine.APIKey)
		if switchUser != "" {
			req.Header.Set("X-Redmine-Switch-User", switchUser)
		}
		req.Header.Set("Accept", "application/json")
		if encodedBody != nil {
			req.Header.Set("Content-Type", "application/json; charset=utf-8")
		}
		resp, doErr = c.httpClient.Do(req)
		if doErr == nil {
			break
		}
		if ctx.Err() != nil || attempt+1 >= maxAttempts {
			return doErr
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusConflict {
		return errConflict
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBytes))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return fmt.Errorf("redmine %s %s returned HTTP %d: %s", method, targetURL, resp.StatusCode, msg)
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("decode redmine response: %w", err)
		}
	}
	return nil
}

func resolveCFID(fields []RawCustomField, configuredID int, name string) int {
	if configuredID > 0 {
		return configuredID
	}
	for _, f := range fields {
		if name != "" && strings.EqualFold(strings.TrimSpace(f.Name), strings.TrimSpace(name)) {
			return f.ID
		}
	}
	return 0
}
