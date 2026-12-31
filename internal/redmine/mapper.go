package redmine

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
)

// BuildBaseBoardData converts raw multi-project Redmine issues into mapped Articles, Projects, Skills, and ArticleMap
// without computing per-user dashboard or spotlight (ideal for caching and search/detail endpoints).
func BuildBaseBoardData(cfg *config.Config, raw []RawIssueWithProject, isDemo bool, now time.Time) *model.BoardData {
	articles := make([]model.Article, 0, len(raw))
	byID := make(map[int]int, len(raw))
	projectCounts := make(map[string]int, len(cfg.Projects))

	for _, item := range raw {
		art := MapRawIssue(cfg, item.ProjectID, item.Issue, now)
		if _, dup := byID[art.ID]; dup {
			continue
		}
		byID[art.ID] = len(articles)
		articles = append(articles, art)
	}

	// Link parent-child relationships across all fetched articles.
	childrenByParent := make(map[int][]int)
	for _, art := range articles {
		if art.ParentID > 0 {
			if _, ok := byID[art.ParentID]; ok {
				childrenByParent[art.ParentID] = append(childrenByParent[art.ParentID], art.ID)
			}
		}
	}

	for i := range articles {
		art := &articles[i]
		if kids := childrenByParent[art.ID]; len(kids) > 0 {
			sort.Ints(kids)
			art.ChildIDs = kids
		}
		hasParentKids := len(art.ChildIDs) > 0
		hasManualKids := len(art.ManualSummaryIDs) > 0
		if hasParentKids && hasManualKids {
			art.IsSummary = true
			art.SummarySource = "both"
		} else if hasParentKids {
			art.IsSummary = true
			art.SummarySource = "parent"
		} else if hasManualKids || art.KBType == model.TypeSummary {
			art.IsSummary = true
			art.SummarySource = "manual"
		}
	}

	// Sort newest updated first by default.
	sort.Slice(articles, func(i, j int) bool {
		if !articles[i].UpdatedOn.Equal(articles[j].UpdatedOn) {
			return articles[i].UpdatedOn.After(articles[j].UpdatedOn)
		}
		return articles[i].ID > articles[j].ID
	})

	// Build project summaries, article map, and standard Copilot skill pack.
	articleMap := make(map[int]model.SummaryNavItem, len(articles))
	skills := []model.SkillEntry{
		{
			ID:          "builtin-kb-bundle",
			Name:        "検索・投稿 Skills",
			Description: "GitHub Copilot から社内ナレッジを検索（kb-search）・重複確認付きで投稿（kb-submit）するための標準スキル",
			DownloadURL: cfg.Server.BasePath + "/api/skills/bundle.zip",
			Source:      "builtin",
			Filename:    "redmine-knowledge-hub-skills.zip",
		},
	}

	for _, art := range articles {
		articleMap[art.ID] = model.SummaryNavItem{
			ID:           art.ID,
			Subject:      art.Subject,
			Emoji:        art.Emoji,
			KBType:       art.KBType,
			ProjectBadge: art.ProjectBadge,
			Archived:     art.Archived,
		}
		if !art.Archived {
			projectCounts[art.ProjectID]++
		}
	}

	projSummaries := make([]model.ProjectSummary, 0, len(cfg.Projects))
	for _, p := range cfg.Projects {
		projSummaries = append(projSummaries, model.ProjectSummary{
			ID:            p.ID,
			Label:         p.Label,
			Badge:         p.Badge,
			DefaultKBType: p.DefaultKBType,
			IsRoutine:     p.IsRoutine,
			Count:         projectCounts[p.ID],
		})
	}

	return &model.BoardData{
		GeneratedAt: now,
		Today:       now.Format("2006-01-02"),
		Favorites:   []int{},
		Config: model.BoardConfigInfo{
			Title:           cfg.Server.DisplayTitle(),
			Subtitle:        cfg.Server.Subtitle,
			DemoMode:        isDemo,
			RedmineBaseURL:  cfg.Redmine.BaseURL,
			PublicURL:       cfg.Server.PublicURL,
			StaleDays:       cfg.Redmine.StaleDays,
			TextFormatting:  cfg.Redmine.NormalizedTextFormatting(),
			ArticleMacroMap: cfg.Mapping.ArticleMacroMap,
			Copilot: model.CopilotPublicInfo{
				DeepLinkBase:  cfg.Copilot.DeepLinkBase,
				SearchAgent:   cfg.Copilot.SearchAgent,
				SubmitAgent:   cfg.Copilot.SubmitAgent,
				DecisionModel: cfg.Copilot.DecisionModel,
			},
		},
		Projects:   projSummaries,
		Articles:   articles,
		Skills:     skills,
		ArticleMap: articleMap,
	}
}

// BuildBoardData converts raw multi-project Redmine issues into a unified BoardData view.
func BuildBoardData(cfg *config.Config, raw []RawIssueWithProject, currentUser string, isDemo bool, now time.Time) *model.BoardData {
	board := BuildBaseBoardData(cfg, raw, isDemo, now)
	board.CurrentUser = currentUser
	board.Dashboard = ComputeDashboard(cfg, board.Articles, currentUser, now, nil, isDemo)
	board.Spotlight = ComputeSpotlight(board.Articles, now)
	return board
}

// BuildArticleDetail enriches a single article with summary children and parent breadcrumbs/prev-next nav.
func BuildArticleDetail(board *model.BoardData, detailed model.Article) *model.ArticleDetail {
	// Preserve summary fields computed on the full board (zero map allocation).
	for i := range board.Articles {
		if board.Articles[i].ID == detailed.ID {
			detailed.ChildIDs = board.Articles[i].ChildIDs
			detailed.IsSummary = board.Articles[i].IsSummary
			detailed.SummarySource = board.Articles[i].SummarySource
			break
		}
	}

	// Gather ordered summary children (parent-child + manual summary IDs, deduplicated).
	var summaryChildren []model.SummaryNavItem
	seenChild := make(map[int]bool)
	addChild := func(id int) {
		if id == detailed.ID || seenChild[id] {
			return
		}
		if nav, ok := board.ArticleMap[id]; ok {
			seenChild[id] = true
			summaryChildren = append(summaryChildren, nav)
		}
	}
	for _, cid := range detailed.ChildIDs {
		addChild(cid)
	}
	for _, mid := range detailed.ManualSummaryIDs {
		addChild(mid)
	}

	// Find all summaries that include this article (either via parent.id or kb_summary_ids).
	var parentContexts []model.SummaryContext
	for _, cand := range board.Articles {
		if !cand.IsSummary || cand.ID == detailed.ID {
			continue
		}
		ordered := collectOrderedChildren(cand)
		idx := -1
		for i, cid := range ordered {
			if cid == detailed.ID {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		steps := make([]model.SummaryNavItem, 0, len(ordered))
		for _, sid := range ordered {
			if nav, ok := board.ArticleMap[sid]; ok {
				steps = append(steps, nav)
			}
		}
		ctx := model.SummaryContext{
			SummaryID:    cand.ID,
			SummaryTitle: cand.Subject,
			SummaryEmoji: cand.Emoji,
			Index:        idx + 1,
			Total:        len(ordered),
			Steps:        steps,
		}
		if idx > 0 {
			if prev, ok := board.ArticleMap[ordered[idx-1]]; ok {
				p := prev
				ctx.Prev = &p
			}
		}
		if idx+1 < len(ordered) {
			if next, ok := board.ArticleMap[ordered[idx+1]]; ok {
				n := next
				ctx.Next = &n
			}
		}
		parentContexts = append(parentContexts, ctx)
	}

	// Enrich standard Redmine relations with hub article metadata when present in board.ArticleMap.
	for i := range detailed.Relations {
		rel := &detailed.Relations[i]
		if nav, ok := board.ArticleMap[rel.IssueID]; ok {
			rel.InHub = true
			rel.Subject = nav.Subject
			rel.Emoji = nav.Emoji
		}
	}

	return &model.ArticleDetail{
		Article:         detailed,
		SummaryChildren: summaryChildren,
		ParentContexts:  parentContexts,
	}
}

func collectOrderedChildren(a model.Article) []int {
	var res []int
	seen := map[int]bool{}
	for _, id := range a.ChildIDs {
		if !seen[id] {
			seen[id] = true
			res = append(res, id)
		}
	}
	for _, id := range a.ManualSummaryIDs {
		if !seen[id] {
			seen[id] = true
			res = append(res, id)
		}
	}
	return res
}

// MapRawIssue maps a single Redmine RawIssue to model.Article.
func MapRawIssue(cfg *config.Config, projectID string, issue RawIssue, now time.Time) model.Article {
	proj, ok := cfg.FindProject(projectID)
	if !ok {
		proj = config.ProjectConfig{
			ID:            projectID,
			Label:         issue.Project.Name,
			DefaultKBType: model.TypeMemo,
		}
	}

	cf := cfg.Mapping.CustomFields
	kbType := strings.TrimSpace(getCFString(issue.CustomFields, cf.KBTypeID, cf.KBTypeName))
	if kbType == "" {
		// Fallback to tracker name, then project default.
		tName := strings.TrimSpace(issue.Tracker.Name)
		switch {
		case matchesName(tName, cfg.Mapping.Trackers.SOSName):
			kbType = model.TypeSOS
		case matchesName(tName, cfg.Mapping.Trackers.SummaryName):
			kbType = model.TypeSummary
		case proj.DefaultKBType != "":
			kbType = proj.DefaultKBType
		default:
			kbType = model.TypeMemo
		}
	}

	reactions := ParseReactionsJSON(getCFString(issue.CustomFields, cf.KBReactionsJSONID, cf.KBReactionsName))
	manualSummaryIDs := ParseIntList(getCFString(issue.CustomFields, cf.KBSummaryIDsID, cf.KBSummaryIDsName))

	statusKind := resolveStatusKind(cfg, issue.Status.Name, issue.Status.ID)
	archived := statusKind == model.StatusArchived

	createdOn := parseRedmineTime(issue.CreatedOn)
	updatedOn := parseRedmineTime(issue.UpdatedOn)
	if updatedOn.IsZero() {
		updatedOn = createdOn
	}

	isStaleByAge := !archived && !updatedOn.IsZero() && now.Sub(updatedOn) >= cfg.Redmine.StaleDuration()

	author := strings.TrimSpace(issue.Author.Name)
	authorKey := strings.ToLower(author)
	assignedTo := ""
	if issue.AssignedTo != nil {
		assignedTo = strings.TrimSpace(issue.AssignedTo.Name)
	}

	var parentID int
	if issue.Parent != nil {
		parentID = issue.Parent.ID
	}

	attachments := make([]model.Attachment, 0, len(issue.Attachments))
	hasPDF := false
	hasSkillZip := false
	isSkillIssue := false
	for _, sid := range cfg.Mapping.CopilotSkillIssueIDs {
		if sid == issue.ID {
			isSkillIssue = true
			break
		}
	}

	for _, att := range issue.Attachments {
		ext := strings.ToLower(filepath.Ext(att.Filename))
		isPDF := ext == ".pdf" || strings.Contains(strings.ToLower(att.ContentType), "pdf")
		isImage := ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" || ext == ".svg" || strings.HasPrefix(strings.ToLower(att.ContentType), "image/")
		isZIP := ext == ".zip" || strings.Contains(strings.ToLower(att.ContentType), "zip")
		if isPDF {
			hasPDF = true
		}
		if isZIP && isSkillIssue {
			hasSkillZip = true
		}
		attachments = append(attachments, model.Attachment{
			ID:          att.ID,
			Filename:    att.Filename,
			Filesize:    att.Filesize,
			ContentType: att.ContentType,
			Description: att.Description,
			Author:      att.Author.Name,
			CreatedOn:   att.CreatedOn,
			ProxyURL:    fmt.Sprintf("%s/api/attachments/%d/%s", cfg.Server.BasePath, att.ID, url.PathEscape(att.Filename)),
			IsPDF:       isPDF,
			IsImage:     isImage,
			IsZIP:       isZIP,
		})
	}

	emoji := strings.TrimSpace(getCFString(issue.CustomFields, cf.KBEmojiID, cf.KBEmojiName))
	if emoji == "" {
		emoji = AutoEmojiForArticle(issue.Subject, kbType, proj.IsRoutine, hasPDF)
	}

	journals := make([]model.Journal, 0, len(issue.Journals))
	for _, j := range issue.Journals {
		if strings.TrimSpace(j.Notes) == "" {
			continue
		}
		journals = append(journals, model.Journal{
			ID:        j.ID,
			Author:    j.User.Name,
			Notes:     j.Notes,
			CreatedOn: parseRedmineTime(j.CreatedOn),
		})
	}

	redmineURL := ""
	if cfg.Redmine.BaseURL != "" {
		redmineURL = fmt.Sprintf("%s/issues/%d", cfg.Redmine.BaseURL, issue.ID)
	}

	var relations []model.TicketRelation
	seenRel := map[int]bool{}
	for _, rel := range issue.Relations {
		otherID := rel.IssueToID
		if otherID == issue.ID {
			otherID = rel.IssueID
		}
		if otherID <= 0 || otherID == issue.ID || seenRel[otherID] {
			continue
		}
		seenRel[otherID] = true
		relURL := ""
		if cfg.Redmine.BaseURL != "" {
			relURL = fmt.Sprintf("%s/issues/%d", cfg.Redmine.BaseURL, otherID)
		}
		relations = append(relations, model.TicketRelation{
			IssueID:      otherID,
			RelationType: rel.RelationType,
			RedmineURL:   relURL,
		})
	}

	return model.Article{
		ID:               issue.ID,
		ProjectID:        proj.ID,
		ProjectLabel:     proj.Label,
		ProjectBadge:     proj.Badge,
		IsRoutine:        proj.IsRoutine,
		Subject:          strings.TrimSpace(issue.Subject),
		Description:      issue.Description,
		Excerpt:          BuildExcerpt(issue.Description, 140),
		KBType:           kbType,
		Emoji:            emoji,
		Author:           author,
		AuthorKey:        authorKey,
		AssignedTo:       assignedTo,
		StatusName:       issue.Status.Name,
		StatusKind:       statusKind,
		Archived:         archived,
		ParentID:         parentID,
		ManualSummaryIDs: manualSummaryIDs,
		Reactions:        reactions,
		HelpfulCount:     reactions.HelpfulCount,
		UniqueHelpful:    len(reactions.Daily),
		IsStaleByAge:     isStaleByAge,
		Attachments:      attachments,
		AttachmentCount:  len(attachments),
		HasPDF:           hasPDF,
		HasSkillZip:      hasSkillZip,
		Journals:         journals,
		Relations:        relations,
		CommentCount:     len(journals),
		CreatedOn:        createdOn,
		UpdatedOn:        updatedOn,
		LockVersion:      issue.LockVersion,
		RedmineURL:       redmineURL,
	}
}

// AutoEmojiForArticle infers a readable emoji from title keywords when kb_emoji is unset.
func AutoEmojiForArticle(subject, kbType string, isRoutine, hasPDF bool) string {
	if kbType == model.TypeSOS {
		return "🆘"
	}
	if kbType == model.TypeSummary {
		return "📚"
	}
	lower := strings.ToLower(strings.TrimSpace(subject))
	hasAny := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(lower, w) {
				return true
			}
		}
		return false
	}

	switch {
	case hasAny("リリース", "デプロイ", "公開", "release", "deploy"):
		return "🚀"
	case hasAny("エラー", "障害", "不具合", "トラブル", "バグ", "失敗", "例外", "error", "fail", "bug", "404", "500", "lnk"):
		return "⚠️"
	case hasAny("ビルド", "解析", "テスト", "build", "test", "coverity", "lint", "ci"):
		return "🔧"
	case hasAny("環境", "セットアップ", "インストール", "構築", "導入", "setup", "install", "docker", "オンボ"):
		return "💻"
	case hasAny("ネットワーク", "vpn", "iis", "proxy", "サーバー", "認証", "権限", "セキュリティ", "ssl", "tls", "auth"):
		return "🔐"
	case hasAny("翻訳", "多言語", "デザイン", "画面", "l10n", "i18n"):
		return "🌐"
	case hasAny("スキル", "copilot", "ai", "プロンプト", "自動化", "skill", "agent"):
		return "🤖"
	case hasAny("設定", "移行", "アップデート", "更新", "config", "yaml", "json"):
		return "⚙️"
	case hasAny("申請", "承認", "ライセンス", "依頼", "会議", "ルール", "規約", "棚卸"):
		return "📌"
	case hasAny("データベース", "sql", "バックアップ", "ログ", "監視", "db"):
		return "🗄️"
	case hasAny("ガイド", "マニュアル", "解説", "入門", "faq"):
		return "📘"
	case hasPDF:
		return "📑"
	default:
		return DefaultEmojiForType(kbType, isRoutine)
	}
}

func DefaultEmojiForType(kbType string, isRoutine bool) string {
	switch kbType {
	case model.TypeProcedure:
		if isRoutine {
			return "📋"
		}
		return "🛠️"
	case model.TypeMemo:
		return "📝"
	case model.TypeSOS:
		return "🆘"
	case model.TypeSummary:
		return "📚"
	default:
		return "📄"
	}
}

type badgeDef struct {
	code      string
	label     string
	condition string
	baseSteps []int
	extraStep int // infinite increment after baseSteps (e.g. +50 or +100 forever)
}

var badgeDefinitions = []badgeDef{
	{
		code:      "E",
		label:     "Knowledge Builder",
		condition: "記事執筆数",
		baseSteps: []int{1, 5, 10, 25, 50, 100},
		extraStep: 50,
	},
	{
		code:      "R",
		label:     "Doc Maintainer",
		condition: "既存記事の更新数",
		baseSteps: []int{1, 5, 10, 25, 50, 100},
		extraStep: 50,
	},
	{
		code:      "C",
		label:     "Library Architect",
		condition: "まとめ作成・整理数",
		baseSteps: []int{1, 5, 10, 25, 50, 100},
		extraStep: 50,
	},
	{
		code:      "G",
		label:     "Team Supporter",
		condition: "「役に立った」送信数",
		baseSteps: []int{1, 10, 50, 100},
		extraStep: 100,
	},
	{
		code:      "T",
		label:     "Gap Closer",
		condition: "「役に立った」獲得数",
		baseSteps: []int{1, 10, 50, 100},
		extraStep: 100,
	},
	{
		code:      "S",
		label:     "First Responder",
		condition: "困りごと・コメント返信数",
		baseSteps: []int{1, 5, 10, 25, 50, 100},
		extraStep: 50,
	},
}

// buildInfiniteBadge computes level 0..∞ with unbounded progression beyond baseSteps.
func buildInfiniteBadge(def badgeDef, count int) model.SECIBadge {
	level := 0
	prevTarget := 0
	nextTarget := def.baseSteps[0]

	for i, th := range def.baseSteps {
		if count >= th {
			level = i + 1
			prevTarget = th
		} else {
			nextTarget = th
			break
		}
	}
	lastBase := def.baseSteps[len(def.baseSteps)-1]
	if count >= lastBase {
		extra := (count - lastBase) / def.extraStep
		level = len(def.baseSteps) + extra
		prevTarget = lastBase + extra*def.extraStep
		nextTarget = prevTarget + def.extraStep
	}
	return model.SECIBadge{
		Code:       def.code,
		Label:      def.label,
		Condition:  def.condition,
		Count:      count,
		Level:      level,
		PrevTarget: prevTarget,
		NextTarget: nextTarget,
	}
}

// fiscalHalf returns a sortable half-year key ("2026-H2") and Japanese label ("2026年度 下期").
// Japanese fiscal half-years: 上期 = Apr-Sep (4..9), 下期 = Oct-Mar (10..12, 1..3).
func fiscalHalf(t time.Time) (string, string) {
	y := t.Year()
	m := int(t.Month())
	if m >= 4 && m <= 9 {
		return fmt.Sprintf("%d-H1", y), fmt.Sprintf("%d年度 上期", y)
	}
	if m >= 10 {
		return fmt.Sprintf("%d-H2", y), fmt.Sprintf("%d年度 下期", y)
	}
	return fmt.Sprintf("%d-H2", y-1), fmt.Sprintf("%d年度 下期", y-1)
}

// BuildUserAliasResolver returns (resolveKey, resolveDisplay) using redmine.user_login_map.
func BuildUserAliasResolver(loginMap map[string]string) (func(string) string, func(string) string) {
	return buildUserAliasResolver(loginMap)
}

func buildUserAliasResolver(loginMap map[string]string) (func(string) string, func(string) string) {
	// Map both keys and values (case-insensitive, domain-stripped) to a shared canonical key,
	// and remember the preferred human-readable display name from loginMap values.
	aliases := make(map[string]string, len(loginMap)*2)
	displayByKey := make(map[string]string, len(loginMap))
	stripDomain := func(s string) string {
		s = strings.TrimSpace(s)
		if idx := strings.LastIndexAny(s, `\/`); idx >= 0 && idx+1 < len(s) {
			s = s[idx+1:]
		}
		return strings.ToLower(strings.TrimSpace(s))
	}
	for k, v := range loginMap {
		ck := stripDomain(k)
		cv := stripDomain(v)
		if ck == "" || cv == "" {
			continue
		}
		aliases[ck] = cv
		aliases[cv] = cv
		if trimmedV := strings.TrimSpace(v); trimmedV != "" {
			displayByKey[cv] = trimmedV
		}
	}
	resolveKey := func(raw string) string {
		k := stripDomain(raw)
		if k == "" {
			return ""
		}
		if mapped, ok := aliases[k]; ok {
			return mapped
		}
		return k
	}
	resolveDisplay := func(raw string) string {
		k := resolveKey(raw)
		if mapped, ok := displayByKey[k]; ok {
			return mapped
		}
		return strings.TrimSpace(raw)
	}
	return resolveKey, resolveDisplay
}

// ComputeDashboard aggregates team adoption KPIs, 6-month flow trends, Redmine-era comparison, and seasonal badges.
func ComputeDashboard(cfg *config.Config, articles []model.Article, currentUser string, now time.Time, monthlyViews map[string]int, isDemo bool) model.DashboardData {
	type counts struct {
		E, R, C, G, T, S int
	}
	type authorSeasons struct {
		display          string
		hasPreferredName bool
		seasons          map[string]*counts
		before7d         counts
	}
	var loginMap map[string]string
	if cfg != nil {
		loginMap = cfg.Redmine.UserLoginMap
	}
	resolveUserKey, resolveDisplayName := buildUserAliasResolver(loginMap)

	currentSeasonKey, currentSeasonLabel := fiscalHalf(now)
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	var statsSince time.Time
	statsSinceMonth := ""
	if cfg != nil && strings.TrimSpace(cfg.Server.StatsSince) != "" {
		if parsed := parseRedmineTimeIn(cfg.Server.StatsSince, now.Location()); !parsed.IsZero() {
			statsSince = parsed
			statsSinceMonth = parsed.Format("2006-01")
		}
	}

	byAuthor := map[string]*authorSeasons{}
	addSeasonEvent := func(display string, preferDisplay bool, t time.Time, fn func(*counts)) {
		d := resolveDisplayName(display)
		k := resolveUserKey(display)
		if k == "" {
			return
		}
		if t.IsZero() {
			t = now
		}
		if !statsSince.IsZero() && t.Before(statsSince) {
			return
		}
		sk, _ := fiscalHalf(t)
		as, ok := byAuthor[k]
		if !ok {
			as = &authorSeasons{display: d, hasPreferredName: preferDisplay, seasons: map[string]*counts{}}
			byAuthor[k] = as
		} else if as.display == "" || (preferDisplay && !as.hasPreferredName) {
			as.display = d
			if preferDisplay {
				as.hasPreferredName = true
			}
		}
		c, ok := as.seasons[sk]
		if !ok {
			c = &counts{}
			as.seasons[sk] = c
		}
		fn(c)
		if sk == currentSeasonKey && t.Before(cutoff7d) {
			fn(&as.before7d)
		}
	}

	// Prepare last 6 calendar months buckets
	type monthBucket struct {
		trend    model.MonthlyTrend
		monthEnd time.Time
		users    map[string]bool
	}
	buckets := make([]*monthBucket, 6)
	bucketMap := make(map[string]*monthBucket, 6)
	baseMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	for i := 0; i < 6; i++ {
		m := baseMonth.AddDate(0, -(5 - i), 0)
		monthEnd := m.AddDate(0, 1, 0).Add(-time.Second)
		if i == 5 {
			monthEnd = now
		}
		key := m.Format("2006-01")
		b := &monthBucket{
			trend: model.MonthlyTrend{
				Month: key,
				Label: fmt.Sprintf("%d月", int(m.Month())),
			},
			monthEnd: monthEnd,
			users:    map[string]bool{},
		}
		buckets[i] = b
		bucketMap[key] = b
	}

	cutoff30d := now.Add(-30 * 24 * time.Hour)
	activeUsers30d := map[string]bool{}
	totalActive := 0
	freshActive := 0
	dash := model.DashboardData{SeasonLabel: currentSeasonLabel}
	if !statsSince.IsZero() {
		dash.StatsSince = statsSince.Format("2006-01-02")
	}

	var nonArchived []model.Article
	type histMonth struct {
		activities  int
		resolvedSOS int
		users       map[string]bool
	}
	histByMonth := map[string]*histMonth{}
	getHist := func(ym string) *histMonth {
		if ym == "" {
			return nil
		}
		h, ok := histByMonth[ym]
		if !ok {
			h = &histMonth{users: map[string]bool{}}
			histByMonth[ym] = h
		}
		return h
	}

	articleByID := make(map[int]model.Article, len(articles))
	for _, a := range articles {
		articleByID[a.ID] = a
	}

	for _, a := range articles {
		if !a.Archived {
			nonArchived = append(nonArchived, a)
			totalActive++
			if !a.IsStaleByAge {
				freshActive++
			}
			dash.TotalHelpful += a.HelpfulCount
			dash.TotalViews += a.ViewCount

			if a.KBType == model.TypeSOS {
				dash.TotalSOS++
				if a.StatusKind == model.StatusResolved {
					dash.ResolvedSOS++
					if !a.UpdatedOn.IsZero() {
						ym := a.UpdatedOn.Format("2006-01")
						if b, ok := bucketMap[ym]; ok {
							b.trend.ResolvedSOS++
						}
						getHist(ym).resolvedSOS++
					}
				} else {
					dash.OpenSOS++
				}
			}

			if !a.CreatedOn.IsZero() && (statsSince.IsZero() || !a.CreatedOn.Before(statsSince)) {
				if a.CreatedOn.After(cutoff30d) {
					dash.MonthlyFlow30d++
					if a.AuthorKey != "" {
						activeUsers30d[a.AuthorKey] = true
					}
				}
				ym := a.CreatedOn.Format("2006-01")
				if b, ok := bucketMap[ym]; ok {
					b.trend.Created++
					b.trend.Activities++
					if a.AuthorKey != "" {
						b.users[a.AuthorKey] = true
					}
				}
				h := getHist(ym)
				h.activities++
				if a.AuthorKey != "" {
					h.users[a.AuthorKey] = true
				}
			}
			if !a.UpdatedOn.IsZero() && a.UpdatedOn.Sub(a.CreatedOn) > 24*time.Hour && (statsSince.IsZero() || !a.UpdatedOn.Before(statsSince)) {
				if a.UpdatedOn.After(cutoff30d) {
					dash.MonthlyFlow30d++
					if a.AuthorKey != "" {
						activeUsers30d[a.AuthorKey] = true
					}
				}
				ym := a.UpdatedOn.Format("2006-01")
				if b, ok := bucketMap[ym]; ok {
					b.trend.Activities++
					if a.AuthorKey != "" {
						b.users[a.AuthorKey] = true
					}
				}
				h := getHist(ym)
				h.activities++
				if a.AuthorKey != "" {
					h.users[a.AuthorKey] = true
				}
			}
		}

		// Badge events are preserved even when an old article is archived so cleanup never penalizes contributors.
		if a.Author != "" {
			t := a.CreatedOn
			if t.IsZero() {
				t = a.UpdatedOn
			}
			addSeasonEvent(a.Author, true, t, func(c *counts) {
				switch a.KBType {
				case model.TypeSOS:
					c.S++
				case model.TypeSummary:
					c.C++
				default:
					c.E++
					if a.IsSummary {
						c.C++
					}
				}
			})
			// Library Architect (C): credit each unique linked child article at its curation time
			// (child.CreatedOn if newer than summary, or summary.UpdatedOn for manual additions).
			if a.KBType == model.TypeSummary || a.IsSummary {
				seenChildren := map[int]bool{a.ID: true}
				creditChild := func(cid int, isManual bool) {
					if seenChildren[cid] {
						return
					}
					seenChildren[cid] = true
					curatedAt := t
					if child, ok := articleByID[cid]; ok && !child.CreatedOn.IsZero() && child.CreatedOn.After(curatedAt) {
						curatedAt = child.CreatedOn
					} else if isManual && !a.UpdatedOn.IsZero() && a.UpdatedOn.After(curatedAt) {
						curatedAt = a.UpdatedOn
					}
					addSeasonEvent(a.Author, true, curatedAt, func(c *counts) {
						c.C++
					})
				}
				for _, cid := range a.ChildIDs {
					creditChild(cid, false)
				}
				for _, cid := range a.ManualSummaryIDs {
					creditChild(cid, true)
				}
			}
		}

		// Doc Maintainer (R): credit actual maintainers from post-creation journals on non-SOS articles
		// (deduplicated per user+day), and fall back to a.Author at UpdatedOn when edited without a journal.
		updatedDayCovered := false
		updatedDay := ""
		if !a.UpdatedOn.IsZero() {
			updatedDay = a.UpdatedOn.In(now.Location()).Format("2006-01-02")
		}
		maintSeen := map[string]bool{}
		for _, j := range a.Journals {
			addSeasonEvent(j.Author, true, j.CreatedOn, func(c *counts) {
				c.S++
			})
			if a.KBType != model.TypeSOS && !j.CreatedOn.IsZero() && !a.CreatedOn.IsZero() && j.CreatedOn.Sub(a.CreatedOn) >= 24*time.Hour {
				jDay := j.CreatedOn.In(now.Location()).Format("2006-01-02")
				if jDay == updatedDay {
					updatedDayCovered = true
				}
				mk := resolveUserKey(j.Author) + "|" + jDay
				if !maintSeen[mk] {
					maintSeen[mk] = true
					addSeasonEvent(j.Author, true, j.CreatedOn, func(c *counts) {
						c.R++
					})
				}
			}
			if !a.Archived && !j.CreatedOn.IsZero() && (statsSince.IsZero() || !j.CreatedOn.Before(statsSince)) {
				jk := resolveUserKey(j.Author)
				if j.CreatedOn.After(cutoff30d) {
					dash.MonthlyFlow30d++
					if jk != "" {
						activeUsers30d[jk] = true
					}
				}
				ym := j.CreatedOn.Format("2006-01")
				if b, ok := bucketMap[ym]; ok {
					b.trend.Comments++
					b.trend.Activities++
					if jk != "" {
						b.users[jk] = true
					}
				}
				h := getHist(ym)
				h.activities++
				if jk != "" {
					h.users[jk] = true
				}
			}
		}
		if a.Author != "" && a.KBType != model.TypeSOS && !updatedDayCovered && !a.UpdatedOn.IsZero() && !a.CreatedOn.IsZero() && a.UpdatedOn.Sub(a.CreatedOn) >= 24*time.Hour {
			addSeasonEvent(a.Author, true, a.UpdatedOn, func(c *counts) {
				c.R++
			})
		}
		// Collect per-user reaction dates from History (multi-day) with fallback to Daily.
		reactionEvents := map[string][]string{}
		for u, days := range a.Reactions.History {
			if len(days) > 0 {
				reactionEvents[u] = days
			}
		}
		for u, dayStr := range a.Reactions.Daily {
			if len(reactionEvents[u]) == 0 && dayStr != "" {
				reactionEvents[u] = []string{dayStr}
			}
		}
		if len(reactionEvents) > 0 {
			for u, days := range reactionEvents {
				for _, dayStr := range days {
					dt := parseRedmineTimeIn(dayStr, now.Location())
					if dt.IsZero() {
						dt = a.UpdatedOn
					}
					addSeasonEvent(u, false, dt, func(c *counts) {
						c.G++
					})
					if a.Author != "" {
						addSeasonEvent(a.Author, true, dt, func(c *counts) {
							c.T++
						})
					}
					if !a.Archived && !dt.IsZero() && (statsSince.IsZero() || !dt.Before(statsSince)) {
						if b, ok := bucketMap[dt.Format("2006-01")]; ok {
							b.trend.Helpful++
						}
						if dt.After(cutoff30d) {
							dash.Helpful30d++
							if uk := resolveUserKey(u); uk != "" {
								activeUsers30d[uk] = true
							}
						}
					}
				}
			}
		} else if a.HelpfulCount > 0 && a.Author != "" {
			addSeasonEvent(a.Author, true, a.UpdatedOn, func(c *counts) {
				c.T += a.HelpfulCount
			})
		}
	}

	dash.ActiveUsers30d = len(activeUsers30d)
	if totalActive > 0 {
		dash.FreshRatePct = (freshActive * 100) / totalActive
	}

	// Compute monthly fresh rate (% of existing articles updated within stale threshold as of each month end)
	staleDur := 365 * 24 * time.Hour
	if cfg != nil {
		staleDur = cfg.Redmine.StaleDuration()
	}
	for _, b := range buckets {
		if statsSinceMonth != "" && b.trend.Month < statsSinceMonth {
			continue
		}
		b.trend.ActiveUsers = len(b.users)
		if monthlyViews != nil {
			b.trend.Views = monthlyViews[b.trend.Month]
		}
		existed := 0
		fresh := 0
		for _, a := range nonArchived {
			if !a.CreatedOn.IsZero() && a.CreatedOn.After(b.monthEnd) {
				continue
			}
			existed++
			ref := a.UpdatedOn
			if ref.IsZero() || ref.After(b.monthEnd) {
				ref = a.CreatedOn
			}
			if !ref.IsZero() && b.monthEnd.Sub(ref) < staleDur {
				fresh++
			}
		}
		if existed > 0 {
			b.trend.FreshRatePct = (fresh * 100) / existed
		}
		dash.MonthlyTrends = append(dash.MonthlyTrends, b.trend)
	}

	// Optional Redmine-era vs post-launch monthly average comparison.
	launchMonth := ""
	if cfg != nil {
		launchMonth = strings.TrimSpace(cfg.Server.LaunchMonth)
	}
	if launchMonth == "" && isDemo {
		launchMonth = now.AddDate(0, -1, 0).Format("2006-01")
	}
	if len(launchMonth) == 7 && launchMonth[4] == '-' {
		var bMonths, bAct, bUsers, bSos int
		var aMonths, aAct, aUsers, aSos int
		for ym, h := range histByMonth {
			if ym < launchMonth {
				bMonths++
				bAct += h.activities
				bUsers += len(h.users)
				bSos += h.resolvedSOS
			} else {
				aMonths++
				aAct += h.activities
				aUsers += len(h.users)
				aSos += h.resolvedSOS
			}
		}
		round1 := func(sum, n int) float64 {
			if n <= 0 {
				return 0
			}
			v := float64(sum) / float64(n)
			return float64(int(v*10+0.5)) / 10
		}
		if bMonths > 0 || aMonths > 0 {
			dash.BeforeAfter = &model.BeforeAfterStats{
				LaunchMonth: launchMonth,
				Before: model.PeriodAvg{
					Months:         bMonths,
					AvgActivities:  round1(bAct, bMonths),
					AvgActiveUsers: round1(bUsers, bMonths),
					AvgResolvedSOS: round1(bSos, bMonths),
				},
				After: model.PeriodAvg{
					Months:         aMonths,
					AvgActivities:  round1(aAct, aMonths),
					AvgActiveUsers: round1(aUsers, aMonths),
					AvgResolvedSOS: round1(aSos, aMonths),
				},
			}
		}
	}

	countsToMap := func(c counts) map[string]int {
		return map[string]int{"E": c.E, "R": c.R, "C": c.C, "G": c.G, "T": c.T, "S": c.S}
	}

	buildSeasonSet := func(as *authorSeasons) []model.SECIBadge {
		cur := &counts{}
		if as != nil && as.seasons[currentSeasonKey] != nil {
			cur = as.seasons[currentSeasonKey]
		}
		curVals := countsToMap(*cur)
		out := make([]model.SECIBadge, 0, len(badgeDefinitions))
		for _, def := range badgeDefinitions {
			b := buildInfiniteBadge(def, curVals[def.code])
			bestLv := b.Level
			if as != nil {
				for _, sc := range as.seasons {
					sv := countsToMap(*sc)[def.code]
					if lv := buildInfiniteBadge(def, sv).Level; lv > bestLv {
						bestLv = lv
					}
				}
			}
			b.BestLevel = bestLv
			out = append(out, b)
		}
		return out
	}

	meKey := resolveUserKey(currentUser)
	dash.MyBadges = buildSeasonSet(byAuthor[meKey])

	// Weekly level-ups: every badge whose level genuinely increased within the last 7 days.
	var levelUps []model.RecentLevelUp
	for _, as := range byAuthor {
		cur := as.seasons[currentSeasonKey]
		if cur == nil {
			continue
		}
		curVals := countsToMap(*cur)
		prevVals := countsToMap(as.before7d)
		for _, def := range badgeDefinitions {
			nowBadge := buildInfiniteBadge(def, curVals[def.code])
			prevBadge := buildInfiniteBadge(def, prevVals[def.code])
			if nowBadge.Level > prevBadge.Level {
				levelUps = append(levelUps, model.RecentLevelUp{
					Author: as.display,
					Code:   nowBadge.Code,
					Label:  nowBadge.Label,
					Level:  nowBadge.Level,
				})
			}
		}
	}
	sort.Slice(levelUps, func(i, j int) bool {
		if levelUps[i].Level != levelUps[j].Level {
			return levelUps[i].Level > levelUps[j].Level
		}
		if levelUps[i].Code != levelUps[j].Code {
			return levelUps[i].Code < levelUps[j].Code
		}
		return levelUps[i].Author < levelUps[j].Author
	})
	if len(levelUps) > 24 {
		levelUps = levelUps[:24]
	}
	dash.RecentLevelUps = levelUps
	return dash
}

func countRecentHelpful30d(a model.Article, cutoffDay string) int {
	n := 0
	for _, day := range a.Reactions.Daily {
		if day >= cutoffDay {
			n++
		}
	}
	return n
}

// ComputeSpotlight builds non-overlapping sidebar highlights for the last 30 days.
func ComputeSpotlight(articles []model.Article, now time.Time) model.Spotlight {
	cutoff := now.Add(-30 * 24 * time.Hour)
	cutoffDay := cutoff.Format("2006-01-02")

	var used30d, usedFallback, refreshed, openSOS, mostViewed []model.Article

	for _, a := range articles {
		if a.Archived {
			continue
		}
		if r30 := countRecentHelpful30d(a, cutoffDay); r30 > 0 {
			a.RecentHelpful30d = r30
			used30d = append(used30d, a)
		} else if a.HelpfulCount > 0 {
			usedFallback = append(usedFallback, a)
		}
		if a.KBType == model.TypeSOS && a.StatusKind != model.StatusResolved {
			openSOS = append(openSOS, a)
		}
	}

	sortHelpful := func(list []model.Article) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].RecentHelpful30d != list[j].RecentHelpful30d {
				return list[i].RecentHelpful30d > list[j].RecentHelpful30d
			}
			if list[i].UniqueHelpful != list[j].UniqueHelpful {
				return list[i].UniqueHelpful > list[j].UniqueHelpful
			}
			if list[i].HelpfulCount != list[j].HelpfulCount {
				return list[i].HelpfulCount > list[j].HelpfulCount
			}
			return list[i].UpdatedOn.After(list[j].UpdatedOn)
		})
	}
	sortHelpful(used30d)
	sortHelpful(usedFallback)

	limit := func(list []model.Article, n int) []model.Article {
		if len(list) > n {
			return list[:n]
		}
		return list
	}

	used := used30d
	if len(used) == 0 {
		used = usedFallback
	}
	used = limit(used, 3)

	// Recently brushed-up existing articles (updated >= 24h after creation) or updated routine procedures.
	for _, a := range articles {
		if a.Archived || a.KBType == model.TypeSOS {
			continue
		}
		if a.UpdatedOn.IsZero() || !a.UpdatedOn.After(cutoff) {
			continue
		}
		isRevision := !a.CreatedOn.IsZero() && a.UpdatedOn.Sub(a.CreatedOn) >= 24*time.Hour
		if a.IsRoutine || isRevision {
			refreshed = append(refreshed, a)
		}
	}
	sort.Slice(refreshed, func(i, j int) bool {
		return refreshed[i].UpdatedOn.After(refreshed[j].UpdatedOn)
	})
	refreshed = limit(refreshed, 3)

	// Open SOS awaiting answers (newest first).
	sort.Slice(openSOS, func(i, j int) bool {
		return openSOS[i].UpdatedOn.After(openSOS[j].UpdatedOn)
	})
	openSOS = limit(openSOS, 3)

	// Most viewed articles (pure view-count ranking; Spotlight uses separate tabs so no cross-tab exclusion).
	for _, a := range articles {
		if a.Archived || a.ViewCount <= 0 {
			continue
		}
		mostViewed = append(mostViewed, a)
	}
	sort.Slice(mostViewed, func(i, j int) bool {
		if mostViewed[i].ViewCount != mostViewed[j].ViewCount {
			return mostViewed[i].ViewCount > mostViewed[j].ViewCount
		}
		return mostViewed[i].UpdatedOn.After(mostViewed[j].UpdatedOn)
	})
	mostViewed = limit(mostViewed, 3)

	return model.Spotlight{
		RecentlyUsed:      used,
		RecentlyRefreshed: refreshed,
		OpenSOS:           openSOS,
		MostViewed:        mostViewed,
	}
}

func resolveStatusKind(cfg *config.Config, name string, id int) string {
	s := cfg.Mapping.Statuses
	if s.ArchiveStatusID > 0 && id == s.ArchiveStatusID {
		return model.StatusArchived
	}
	if matchesAny(name, s.ArchivedNames) {
		return model.StatusArchived
	}
	if matchesAny(name, s.DraftNames) {
		return model.StatusDraft
	}
	if matchesAny(name, s.ResolvedNames) {
		return model.StatusResolved
	}
	return model.StatusPublished
}

func matchesAny(name string, list []string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, cand := range list {
		if strings.ToLower(strings.TrimSpace(cand)) == n && n != "" {
			return true
		}
	}
	return false
}

func matchesName(a, b string) bool {
	a = strings.ToLower(strings.TrimSpace(a))
	b = strings.ToLower(strings.TrimSpace(b))
	return a != "" && a == b
}

func hasTagCI(tags []string, needleLower string) bool {
	for _, t := range tags {
		if strings.ToLower(strings.TrimSpace(t)) == needleLower {
			return true
		}
	}
	return false
}

func getCFString(fields []RawCustomField, id int, name string) string {
	for _, f := range fields {
		if (id > 0 && f.ID == id) || (name != "" && strings.EqualFold(strings.TrimSpace(f.Name), strings.TrimSpace(name))) {
			return cfValueToString(f.Value)
		}
	}
	return ""
}

func cfValueToString(v interface{}) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case []interface{}:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			s := strings.TrimSpace(fmt.Sprint(item))
			if s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	default:
		return fmt.Sprint(t)
	}
}

// ParseCSVTags splits comma/full-width-comma separated tags and deduplicates them.
func ParseCSVTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	normalized := strings.NewReplacer("、", ",", "，", ",", ";", ",").Replace(raw)
	parts := strings.Split(normalized, ",")
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if !seen[key] {
			seen[key] = true
			out = append(out, t)
		}
	}
	return out
}

// ParseIntList parses comma-separated positive integers (e.g. "9031,11920,11946").
func ParseIntList(raw string) []int {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	normalized := strings.NewReplacer("、", ",", "，", ",", " ", ",").Replace(raw)
	parts := strings.Split(normalized, ",")
	var out []int
	seen := map[int]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(strings.TrimPrefix(p, "#"))
		if p == "" {
			continue
		}
		if n, err := strconv.Atoi(p); err == nil && n > 0 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// ParseReactionsJSON parses {"helpfulCount":N,"daily":{"user":"YYYY-MM-DD"}}
// and also migrates legacy {"used":[...],"thanks":[...]} payloads seamlessly.
func ParseReactionsJSON(raw string) model.Reactions {
	r := model.Reactions{
		Daily: map[string]string{},
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return r
	}
	var probe struct {
		HelpfulCount int               `json:"helpfulCount"`
		Daily        map[string]string `json:"daily"`
		Used         []string          `json:"used"`
		Thanks       []string          `json:"thanks"`
	}
	if err := json.Unmarshal([]byte(raw), &probe); err == nil {
		if probe.Daily != nil {
			r.Daily = probe.Daily
		}
		if probe.HelpfulCount > 0 || len(probe.Daily) > 0 {
			r.HelpfulCount = probe.HelpfulCount
			if r.HelpfulCount < len(r.Daily) {
				r.HelpfulCount = len(r.Daily)
			}
		} else if len(probe.Used) > 0 || len(probe.Thanks) > 0 {
			// Legacy format fallback
			r.HelpfulCount = len(probe.Used) + len(probe.Thanks)
			for _, u := range probe.Used {
				if k := strings.ToLower(strings.TrimSpace(u)); k != "" {
					r.Daily[k] = "2000-01-01"
				}
			}
			for _, u := range probe.Thanks {
				if k := strings.ToLower(strings.TrimSpace(u)); k != "" {
					r.Daily[k] = "2000-01-01"
				}
			}
		}
	}
	return r
}

// ParseStaleFlag parses either a boolean string ("1"/"true") or a JSON object {"flagged":true,...}.
func ParseStaleFlag(raw string) model.StaleFlag {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" || strings.EqualFold(raw, "false") {
		return model.StaleFlag{}
	}
	if strings.HasPrefix(raw, "{") {
		var sf model.StaleFlag
		if err := json.Unmarshal([]byte(raw), &sf); err == nil {
			return sf
		}
	}
	if raw == "1" || strings.EqualFold(raw, "true") || strings.EqualFold(raw, "yes") {
		return model.StaleFlag{Flagged: true}
	}
	return model.StaleFlag{Flagged: true, ReportedBy: raw}
}

// ParseBoolCF parses Redmine boolean custom field ("1", "true").
func ParseBoolCF(raw string) bool {
	raw = strings.TrimSpace(raw)
	return raw == "1" || strings.EqualFold(raw, "true")
}

func parseRedmineTime(s string) time.Time {
	return parseRedmineTimeIn(s, time.UTC)
}

func parseRedmineTimeIn(s string, loc *time.Location) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	if loc == nil {
		loc = time.UTC
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t
		}
	}
	return time.Time{}
}

// BuildExcerpt strips basic markup and returns a clean summary excerpt.
func BuildExcerpt(desc string, maxRunes int) string {
	clean := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(desc)
	lines := strings.Split(clean, "\n")
	var kept []string
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "{{") || strings.HasPrefix(l, "```") || strings.HasPrefix(l, "<pre>") {
			continue
		}
		l = strings.TrimLeft(l, "#*>h123456. -")
		l = strings.TrimSpace(l)
		if l != "" {
			kept = append(kept, l)
		}
		if len(kept) >= 3 {
			break
		}
	}
	joined := strings.Join(kept, " ")
	runes := []rune(joined)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return joined
}
