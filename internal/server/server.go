package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/digest"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
	"github.com/hsrv/redmine-knowledge-hub/internal/reactions"
	"github.com/hsrv/redmine-knowledge-hub/internal/redmine"
	"github.com/hsrv/redmine-knowledge-hub/internal/userdata"
	"github.com/hsrv/redmine-knowledge-hub/internal/views"
)

// Server wires all HTTP routes, security headers, IIS auth parsing, rate limiting, and embedded SPA serving.
type Server struct {
	cfg            *config.Config
	store          redmine.Store
	webFS          fs.FS
	views          *views.Counter
	userData       *userdata.Store
	reactions      *reactions.Store
	limiter        *FixedWindowLimiter
	trustedProxies map[string]bool
	mux            *http.ServeMux
	version        string

	baseCacheMu     sync.RWMutex
	baseRawPtr      *redmine.RawIssueWithProject
	baseRawLen      int
	baseDay         string
	baseBoard       *model.BoardData
	baseSearchDocs  []searchDoc
}

func New(cfg *config.Config, store redmine.Store, webFS fs.FS) *Server {
	trusted := make(map[string]bool, len(cfg.Server.TrustedProxies))
	for _, ip := range cfg.Server.TrustedProxies {
		ip = strings.TrimSpace(ip)
		if ip != "" {
			trusted[ip] = true
		}
	}

	var initialViews map[int]int
	viewsFile := strings.TrimSpace(cfg.Server.ViewsFile)
	userDataFile := strings.TrimSpace(cfg.Server.UserDataFile)
	reactionsFile := strings.TrimSpace(cfg.Server.ReactionsFile)
	if !store.IsDemo() && reactionsFile == "" {
		reactionsFile = "reactions.json"
	}
	if store.IsDemo() {
		viewsFile = ""
		userDataFile = ""
		reactionsFile = ""
		initialViews = map[int]int{
			1001: 84, 1002: 61, 1003: 45, 1004: 19,
			2001: 73, 2002: 38, 2003: 92, 2004: 54,
			2005: 31, 2006: 49, 2007: 17, 2008: 12,
		}
	}

	userKeyResolver, _ := redmine.BuildUserAliasResolver(cfg.Redmine.UserLoginMap)
	userDataStore := userdata.NewStore(userDataFile)
	userDataStore.SetUserResolver(userKeyResolver)
	reactionsStore := reactions.NewStore(reactionsFile)
	reactionsStore.SetUserResolver(userKeyResolver)

	s := &Server{
		cfg:            cfg,
		store:          store,
		webFS:          webFS,
		views:          views.NewCounter(viewsFile, initialViews),
		userData:       userDataStore,
		reactions:      reactionsStore,
		limiter:        NewFixedWindowLimiter(cfg.Server.RateLimitRPM, time.Minute),
		trustedProxies: trusted,
		mux:            http.NewServeMux(),
		version:        "dev",
	}
	s.registerRoutes()
	return s
}

// SetVersion sets the build version reported by GET /api/health.
func (s *Server) SetVersion(v string) {
	if trimmed := strings.TrimSpace(v); trimmed != "" {
		s.version = trimmed
	}
}

// Warmup pre-populates the Redmine issue list cache so the first user request is fast.
func (s *Server) Warmup(ctx context.Context) error {
	_, err := s.store.ListRawIssues(ctx)
	return err
}

// Flush persists all debounced local stores (views, reactions, user favorites) to disk.
func (s *Server) Flush() {
	s.views.Flush()
	s.reactions.Flush()
	s.userData.Flush()
}

func (s *Server) Handler() http.Handler {
	// Keep rate limiting and CSRF checks INSIDE StripPrefix so r.URL.Path is always "/api/..."
	// even when server.base_path (e.g. "/kb") is configured.
	var h http.Handler = s.rateLimitMiddleware(s.csrfMiddleware(gzipMiddleware(s.mux)))
	if bp := strings.TrimRight(strings.TrimSpace(s.cfg.Server.BasePath), "/"); bp != "" {
		stripped := http.StripPrefix(bp, h)
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == bp {
				target := bp + "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusPermanentRedirect)
				return
			}
			stripped.ServeHTTP(w, r)
		})
	}
	return s.securityMiddleware(h)
}

// csrfMiddleware blocks cross-site state-changing API requests (critical under IIS Windows Auth
// where browsers automatically attach NTLM/Kerberos credentials).
func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") &&
			(r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete) {
			if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs == "cross-site" {
				writeError(w, http.StatusForbidden, "cross-site request blocked")
				return
			}
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host == "" {
					writeError(w, http.StatusForbidden, "invalid Origin header")
					return
				}
				allowed := strings.EqualFold(u.Host, r.Host)
				if !allowed && s.cfg.Server.PublicURL != "" {
					if pub, err := url.Parse(s.cfg.Server.PublicURL); err == nil && strings.EqualFold(u.Host, pub.Host) {
						allowed = true
					}
				}
				if !allowed {
					writeError(w, http.StatusForbidden, "cross-origin request blocked")
					return
				}
			}
			if r.ContentLength > 0 {
				ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
				if ct != "" && !strings.HasPrefix(ct, "application/json") {
					writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/board", s.handleBoard)
	s.mux.HandleFunc("/api/index", s.handleIndex)
	s.mux.HandleFunc("/api/search", s.handleSearch)
	s.mux.HandleFunc("/api/refresh", s.handleRefresh)
	s.mux.HandleFunc("/api/user/favorites", s.handleUserFavorites)
	s.mux.HandleFunc("/api/articles/check-duplicates", s.handleCheckDuplicates)
	s.mux.HandleFunc("/api/articles", s.handleArticlesCollection)
	s.mux.HandleFunc("/api/articles/", s.handleArticleSubroutes)
	s.mux.HandleFunc("/api/attachments/", s.handleAttachmentProxy)
	s.mux.HandleFunc("/api/skills/bundle.zip", s.handleSkillBundleZip)
	s.mux.HandleFunc("/api/skills/list", s.handleSkillList)

	if s.webFS != nil {
		fileServer := http.FileServer(http.FS(s.webFS))
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.NotFound(w, r)
				return
			}
			// Serve static asset if it exists, otherwise fallback to index.html for SPA deep links.
			cleanPath := strings.TrimPrefix(r.URL.Path, "/")
			if cleanPath == "" {
				cleanPath = "index.html"
			}
			if _, err := fs.Stat(s.webFS, cleanPath); err != nil {
				w.Header().Set("Cache-Control", "no-cache")
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				fileServer.ServeHTTP(w, r2)
				return
			}
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if cleanPath == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
			// Explicit MIME types immune to missing/corrupted Windows Registry entries
			// (e.g., `.mjs` for pdf.js worker returning text/plain under `nosniff`).
			switch strings.ToLower(path.Ext(cleanPath)) {
			case ".js", ".mjs":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			case ".css":
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			case ".svg":
				w.Header().Set("Content-Type", "image/svg+xml")
			case ".wasm":
				w.Header().Set("Content-Type", "application/wasm")
			case ".json":
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
			}
			fileServer.ServeHTTP(w, r)
		})
	}
}

func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Strict CSP: script-src 'self' (required for PDF.js security and XSS mitigation).
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) rateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			key := s.rateLimitKey(r)
			if !s.limiter.Allow(key) {
				writeError(w, http.StatusTooManyRequests, "rate limit exceeded; please retry shortly")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimitKey scopes rate limiting per authenticated user (or X-Forwarded-For client IP)
// when behind a trusted reverse proxy like IIS, so all users do not share one 127.0.0.1 bucket.
func (s *Server) rateLimitKey(r *http.Request) string {
	ip := clientIP(r.RemoteAddr)
	if s.trustedProxies[ip] {
		if hdr := strings.TrimSpace(r.Header.Get(s.cfg.Server.UserHeader)); hdr != "" {
			if idx := strings.LastIndex(hdr, `\`); idx >= 0 && idx+1 < len(hdr) {
				hdr = hdr[idx+1:]
			}
			if u := strings.ToLower(strings.TrimSpace(hdr)); u != "" {
				return "user:" + u
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first := strings.TrimSpace(strings.Split(xff, ",")[0]); first != "" {
				return "xff:" + first
			}
		}
	}
	return "ip:" + ip
}

// resolveUser extracts the authenticated user from the configured IIS header ONLY if
// the request came from a trusted reverse proxy IP (e.g., 127.0.0.1 / ::1).
func (s *Server) resolveUser(r *http.Request) string {
	ip := clientIP(r.RemoteAddr)
	if s.trustedProxies[ip] {
		hdr := strings.TrimSpace(r.Header.Get(s.cfg.Server.UserHeader))
		if hdr != "" {
			// Strip Windows DOMAIN\user prefix if present.
			if idx := strings.LastIndex(hdr, `\`); idx >= 0 && idx+1 < len(hdr) {
				hdr = hdr[idx+1:]
			}
			return strings.TrimSpace(hdr)
		}
	}
	if s.store.IsDemo() {
		return "demo-user"
	}
	return "guest"
}

func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return strings.TrimSpace(remoteAddr)
	}
	return strings.TrimSpace(host)
}

func (s *Server) invalidateBaseCache() {
	s.baseCacheMu.Lock()
	s.baseRawPtr = nil
	s.baseRawLen = 0
	s.baseBoard = nil
	s.baseSearchDocs = nil
	s.baseCacheMu.Unlock()
}

// getBaseBoard caches the mapped Articles/ArticleMap/Projects/Skills (and pre-lowercased search docs)
// per cached raw issue slice, avoiding redundant 500-issue mapping & sorting on every request.
func (s *Server) getBaseBoard(ctx context.Context) (*model.BoardData, error) {
	b, _, err := s.getBaseBoardAndSearchDocs(ctx)
	return b, err
}

func (s *Server) getBaseBoardAndSearchDocs(ctx context.Context) (*model.BoardData, []searchDoc, error) {
	raw, err := s.store.ListRawIssues(ctx)
	if err != nil {
		return nil, nil, err
	}
	var ptr *redmine.RawIssueWithProject
	if len(raw) > 0 {
		ptr = &raw[0]
	}
	now := time.Now()
	today := now.Format("2006-01-02")

	s.baseCacheMu.RLock()
	if s.baseBoard != nil && s.baseRawPtr == ptr && s.baseRawLen == len(raw) && s.baseDay == today {
		cached := s.baseBoard
		docs := s.baseSearchDocs
		s.baseCacheMu.RUnlock()
		return cached, docs, nil
	}
	s.baseCacheMu.RUnlock()

	built := redmine.BuildBaseBoardData(s.cfg, raw, s.store.IsDemo(), now)
	docs := buildSearchDocs(built.Articles)
	s.baseCacheMu.Lock()
	s.baseRawPtr = ptr
	s.baseRawLen = len(raw)
	s.baseDay = today
	s.baseBoard = built
	s.baseSearchDocs = docs
	s.baseCacheMu.Unlock()
	return built, docs, nil
}

func (s *Server) buildBoard(ctx context.Context, user string) (*model.BoardData, error) {
	return s.buildBoardWithOptions(ctx, user, true)
}

func (s *Server) buildBoardWithOptions(ctx context.Context, user string, withDashboard bool) (*model.BoardData, error) {
	base, err := s.getBaseBoard(ctx)
	if err != nil {
		return nil, err
	}
	if !withDashboard {
		return base, nil
	}
	now := time.Now()
	articles := make([]model.Article, len(base.Articles))
	copy(articles, base.Articles)

	userKeyResolver, _ := redmine.BuildUserAliasResolver(s.cfg.Redmine.UserLoginMap)
	board := &model.BoardData{
		GeneratedAt:    now,
		Today:          base.Today,
		CurrentUser:    user,
		CurrentUserKey: userKeyResolver(user),
		Favorites:      s.userData.Get(user).Favorites,
		Config:         base.Config,
		Projects:       base.Projects,
		Articles:       articles,
		Skills:         base.Skills,
		ArticleMap:     base.ArticleMap,
	}
	snap := s.views.Snapshot()
	reactSnap := s.reactions.Snapshot()
	totalViews := 0
	for i := range board.Articles {
		art := &board.Articles[i]
		v := snap[art.ID]
		art.ViewCount = v
		if !art.Archived {
			totalViews += v
		}
		// Overlay local reactions.json (seeding from any legacy Redmine CF / demo data if missing).
		if r, ok := reactSnap[art.ID]; ok {
			art.Reactions = r
			art.HelpfulCount = r.HelpfulCount
			art.UniqueHelpful = len(r.Daily)
		} else if art.HelpfulCount > 0 || len(art.Reactions.Daily) > 0 {
			s.reactions.SeedIfMissing(art.ID, art.Reactions)
		}
	}
	board.Dashboard = redmine.ComputeDashboard(s.cfg, board.Articles, user, now, s.views.MonthlySnapshot(), s.store.IsDemo())
	board.Dashboard.TotalViews = totalViews
	board.Dashboard.Views30d = s.views.RecentDaysTotal(now, 30)
	if s.store.IsDemo() && board.Dashboard.Views30d == 0 && totalViews > 0 {
		board.Dashboard.Views30d = totalViews / 4
	}
	board.Spotlight = redmine.ComputeSpotlight(board.Articles, now)
	return board, nil
}

func (s *Server) handleUserFavorites(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		prefs := s.userData.Get(s.resolveUser(r))
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"favorites": prefs.Favorites,
		})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "GET or POST required")
		return
	}
	var req struct {
		ArticleID int `json:"articleId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil || req.ArticleID <= 0 {
		writeError(w, http.StatusBadRequest, "valid articleId required")
		return
	}
	added, favs := s.userData.ToggleFavorite(s.resolveUser(r), req.ArticleID)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"added":     added,
		"favorites": favs,
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":         "ok",
		"version":        s.version,
		"demo":           s.store.IsDemo(),
		"textFormatting": s.cfg.Redmine.NormalizedTextFormatting(),
		"time":           time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	user := s.resolveUser(r)
	board, err := s.buildBoard(r.Context(), user)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("failed to fetch Redmine data: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, board)
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	s.store.InvalidateCache()
	s.invalidateBaseCache()
	writeJSON(w, http.StatusOK, map[string]bool{"refreshed": true})
}

func (s *Server) handleCheckDuplicates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		Subject     string   `json:"subject"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
		Limit       int      `json:"limit"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if req.Limit <= 0 {
		req.Limit = 8
	}
	board, err := s.getBaseBoard(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	cands := redmine.FindSimilarCandidates(board.Articles, req.Subject, req.Description, req.Tags, req.Limit)
	if cands == nil {
		cands = []model.SimilarCandidate{}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"decisionModel": s.cfg.Copilot.DecisionModel,
		"candidates":    cands,
	})
}

func (s *Server) handleArticlesCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req redmine.CreateArticleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	req.Subject = strings.TrimSpace(req.Subject)
	if req.Subject == "" {
		writeError(w, http.StatusBadRequest, "subject is required")
		return
	}
	if strings.TrimSpace(req.KBType) == "" {
		req.KBType = model.TypeMemo
	}
	req.AuthorDisplay = s.resolveUser(r)

	id, err := s.store.CreateArticle(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("failed to create article: %v", err))
		return
	}
	s.invalidateBaseCache()
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"id": id,
	})
}

func (s *Server) handleArticleSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/articles/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "article id required")
		return
	}
	id, err := strconv.Atoi(parts[0])
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid article id")
		return
	}
	user := s.resolveUser(r)

	// GET /api/articles/{id} or PUT /api/articles/{id}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			board, err := s.buildBoardWithOptions(r.Context(), user, false)
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			raw, err := s.store.GetRawIssue(r.Context(), id)
			if err != nil {
				writeError(w, http.StatusNotFound, err.Error())
				return
			}
			now := time.Now()
			mapped := redmine.MapRawIssue(s.cfg, raw.ProjectID, raw.Issue, now)
			if r, ok := s.reactions.Get(id); ok {
				mapped.Reactions = r
				mapped.HelpfulCount = r.HelpfulCount
				mapped.UniqueHelpful = len(r.Daily)
			} else if mapped.HelpfulCount > 0 || len(mapped.Reactions.Daily) > 0 {
				s.reactions.SeedIfMissing(id, mapped.Reactions)
			}
			viewCount, milestone := s.views.Record(id, user, now)
			mapped.ViewCount = viewCount
			if milestone > 0 {
				go s.notifyViewMilestone(mapped, milestone)
			}
			detail := redmine.BuildArticleDetail(board, mapped)
			writeJSON(w, http.StatusOK, detail)
			return
		case http.MethodPut:
			var body struct {
				Subject     *string  `json:"subject"`
				Description *string  `json:"description"`
				KBType      *string  `json:"kbType"`
				Emoji       *string  `json:"emoji"`
				Tags        []string `json:"tags"`
				Notes       string   `json:"notes"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON payload")
				return
			}
			req := redmine.UpdateArticleRequest{
				Subject:     body.Subject,
				Description: body.Description,
				KBType:      body.KBType,
				Emoji:       body.Emoji,
				Tags:        body.Tags,
				HasTags:     body.Tags != nil,
				Notes:       body.Notes,
			}
			if err := s.store.UpdateArticle(r.Context(), id, req, user); err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			s.invalidateBaseCache()
			writeJSON(w, http.StatusOK, map[string]interface{}{"id": id, "updated": true})
			return
		default:
			writeError(w, http.StatusMethodNotAllowed, "GET or PUT required")
			return
		}
	}

	// Sub-actions: /react, /stale, /archive
	action := parts[1]
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}

	switch action {
	case "react":
		// Local reactions.json toggle (no Redmine CF write, no updated_on pollution).
		now := time.Now()
		if _, ok := s.reactions.Get(id); !ok {
			if raw, err := s.store.GetRawIssue(r.Context(), id); err == nil {
				mapped := redmine.MapRawIssue(s.cfg, raw.ProjectID, raw.Issue, now)
				s.reactions.SeedIfMissing(id, mapped.Reactions)
			}
		}
		added, updated := s.reactions.Toggle(id, user, now)
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"added":        added,
			"reactions":    updated,
			"helpfulCount": updated.HelpfulCount,
		})

	case "comments":
		var req struct {
			Notes      string `json:"notes"`
			ResolveSOS bool   `json:"resolveSos"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		if strings.TrimSpace(req.Notes) == "" {
			if !req.ResolveSOS {
				writeError(w, http.StatusBadRequest, "comment notes is required")
				return
			}
			req.Notes = "解決済みにしました"
		}
		if err := s.store.AddComment(r.Context(), id, req.Notes, req.ResolveSOS, user); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.invalidateBaseCache()
		raw, err := s.store.GetRawIssue(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
			return
		}
		mapped := redmine.MapRawIssue(s.cfg, raw.ProjectID, raw.Issue, time.Now())
		writeJSON(w, http.StatusCreated, map[string]interface{}{
			"journals":   mapped.Journals,
			"statusName": mapped.StatusName,
			"statusKind": mapped.StatusKind,
		})

	case "archive":
		var req struct {
			Archived bool `json:"archived"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		if err := s.store.SetArchived(r.Context(), id, req.Archived, user); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.invalidateBaseCache()
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"id":       id,
			"archived": req.Archived,
		})

	default:
		writeError(w, http.StatusNotFound, "unknown action")
	}
}

func (s *Server) handleAttachmentProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/attachments/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusBadRequest, "attachment id required")
		return
	}
	attID, err := strconv.Atoi(parts[0])
	if err != nil || attID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid attachment id")
		return
	}

	att, err := s.store.GetAttachment(r.Context(), attID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	ct := att.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	// Inline safe media (images / PDF when ?inline=1), force attachment download for everything else (HTML/SVG/Office/ZIP) to prevent stored XSS.
	disposition := "attachment"
	lowerCT := strings.ToLower(ct)
	isSafeImage := strings.HasPrefix(lowerCT, "image/") && !strings.Contains(lowerCT, "svg")
	isPDF := strings.Contains(lowerCT, "pdf")
	if isSafeImage || (isPDF && r.URL.Query().Get("inline") == "1") {
		disposition = "inline"
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename*=UTF-8''%s", disposition, url.PathEscape(att.Filename)))
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(att.Data)
}

func (s *Server) handleSkillBundleZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	baseURL := s.cfg.Server.PublicURL
	if baseURL == "" && r.Host != "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		baseURL = scheme + "://" + r.Host
	}
	zipBytes, err := BuildAgentSkillBundleZip(s.cfg, baseURL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="redmine-knowledge-hub-skills.zip"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(zipBytes)
}

func (s *Server) handleSkillList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	board, err := s.buildBoard(r.Context(), s.resolveUser(r))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"skills": board.Skills,
	})
}

func (s *Server) notifyViewMilestone(art model.Article, milestone int) {
	webhook := strings.TrimSpace(s.cfg.Digest.WebhookURL)
	if webhook == "" {
		log.Printf("[milestone] article #%d (%s) reached %d views (digest.webhook_url not configured)", art.ID, art.Subject, milestone)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.Redmine.Timeout())
	defer cancel()
	card := digest.BuildMilestoneAdaptiveCard(s.cfg, art, milestone)
	if err := digest.SendTeamsWebhook(ctx, webhook, card, s.cfg.Redmine.Timeout()); err != nil {
		log.Printf("[milestone] failed to send Teams notification for #%d (%d views): %v", art.ID, milestone, err)
	} else {
		log.Printf("[milestone] sent Teams notification for #%d (%d views)", art.ID, milestone)
	}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
