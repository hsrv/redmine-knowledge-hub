package server

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
	"github.com/hsrv/redmine-knowledge-hub/internal/redmine"
)

func newTestServer() *Server {
	cfg := config.DefaultConfig()
	store := redmine.NewDemoStore(cfg)
	return New(cfg, store, nil)
}

func TestSecurityHeadersAndIISAuth(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	// 1. Trusted proxy IP (127.0.0.1) -> X-Remote-User accepted and domain stripped.
	req := httptest.NewRequest(http.MethodGet, "/api/board", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-Remote-User", `CORP\tanaka`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("expected strict CSP script-src 'self', got %q", csp)
	}
	var board model.BoardData
	if err := json.Unmarshal(rec.Body.Bytes(), &board); err != nil {
		t.Fatalf("decode board: %v", err)
	}
	if board.CurrentUser != "tanaka" {
		t.Fatalf("expected resolved user 'tanaka', got %q", board.CurrentUser)
	}

	// 2. Untrusted remote IP -> spoofed X-Remote-User MUST be ignored.
	req2 := httptest.NewRequest(http.MethodGet, "/api/board", nil)
	req2.RemoteAddr = "10.20.30.40:12345"
	req2.Header.Set("X-Remote-User", `CORP\admin`)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)

	var board2 model.BoardData
	_ = json.Unmarshal(rec2.Body.Bytes(), &board2)
	if board2.CurrentUser == "admin" {
		t.Fatalf("untrusted proxy header should have been ignored, got %q", board2.CurrentUser)
	}
}

func TestReactionsUserDataCommentsAndCreate(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	// 1. Daily helpful toggle on #1001 (first click adds, second same-day click cancels/toggles off)
	req := httptest.NewRequest(http.MethodPost, "/api/articles/1001/react", strings.NewReader(`{}`))
	req.RemoteAddr = "127.0.0.1:1111"
	req.Header.Set("X-Remote-User", "suzuki_new")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"added":true`) {
		t.Fatalf("first react failed: %d %s", rec.Code, rec.Body.String())
	}

	reqCancel := httptest.NewRequest(http.MethodPost, "/api/articles/1001/react", strings.NewReader(`{}`))
	reqCancel.RemoteAddr = "127.0.0.1:1111"
	reqCancel.Header.Set("X-Remote-User", "suzuki_new")
	recCancel := httptest.NewRecorder()
	h.ServeHTTP(recCancel, reqCancel)
	if recCancel.Code != http.StatusOK || !strings.Contains(recCancel.Body.String(), `"added":false`) {
		t.Fatalf("second same-day react should toggle off (added=false): %d %s", recCancel.Code, recCancel.Body.String())
	}

	// 2. Server-synced favorites
	reqFav := httptest.NewRequest(http.MethodPost, "/api/user/favorites", strings.NewReader(`{"articleId":1001}`))
	reqFav.RemoteAddr = "127.0.0.1:1111"
	reqFav.Header.Set("X-Remote-User", "tanaka")
	recFav := httptest.NewRecorder()
	h.ServeHTTP(recFav, reqFav)
	if recFav.Code != http.StatusOK || !strings.Contains(recFav.Body.String(), `"added":true`) {
		t.Fatalf("favorite toggle failed: %d %s", recFav.Code, recFav.Body.String())
	}
	reqGetFav := httptest.NewRequest(http.MethodGet, "/api/user/favorites", nil)
	reqGetFav.RemoteAddr = "127.0.0.1:1111"
	reqGetFav.Header.Set("X-Remote-User", "tanaka")
	recGetFav := httptest.NewRecorder()
	h.ServeHTTP(recGetFav, reqGetFav)
	if recGetFav.Code != http.StatusOK || !strings.Contains(recGetFav.Body.String(), "1001") {
		t.Fatalf("GET /api/user/favorites failed: %d %s", recGetFav.Code, recGetFav.Body.String())
	}

	// 3. One-stop comment reply + resolve SOS on #2007
	reqComment := httptest.NewRequest(http.MethodPost, "/api/articles/2007/comments", strings.NewReader(`{"notes":"@sato レビュー基準をまとめました","resolveSos":true}`))
	reqComment.RemoteAddr = "127.0.0.1:1111"
	reqComment.Header.Set("X-Remote-User", "tanaka")
	recComment := httptest.NewRecorder()
	h.ServeHTTP(recComment, reqComment)
	if recComment.Code != http.StatusCreated || !strings.Contains(recComment.Body.String(), `"statusKind":"resolved"`) {
		t.Fatalf("comment+resolve failed: %d %s", recComment.Code, recComment.Body.String())
	}

	// 4. View count increments on GET /api/articles/1001
	reqView := httptest.NewRequest(http.MethodGet, "/api/articles/1001", nil)
	reqView.RemoteAddr = "127.0.0.1:1111"
	reqView.Header.Set("X-Remote-User", "viewer_a")
	recView := httptest.NewRecorder()
	h.ServeHTTP(recView, reqView)
	if recView.Code != http.StatusOK || !strings.Contains(recView.Body.String(), `"viewCount":85`) {
		t.Fatalf("expected viewCount 85, got %d %s", recView.Code, recView.Body.String())
	}

	// 5. Create real-name SOS ticket
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/articles", strings.NewReader(`{
		"subject":"テスト困りごと",
		"description":"手順がわかりません",
		"kbType":"困りごと"
	}`))
	reqCreate.RemoteAddr = "127.0.0.1:1111"
	reqCreate.Header.Set("X-Remote-User", "watanabe")
	recCreate := httptest.NewRecorder()
	h.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", recCreate.Code, recCreate.Body.String())
	}
}

func TestSearchAPISkillZipAndPDFProxy(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	// 0. Lightweight semantic index (/api/index) returns compact catalog excluding archived #2008
	idxReq := httptest.NewRequest(http.MethodGet, "/api/index", nil)
	idxRec := httptest.NewRecorder()
	h.ServeHTTP(idxRec, idxReq)
	if idxRec.Code != http.StatusOK || !strings.Contains(idxRec.Body.String(), "1001") || strings.Contains(idxRec.Body.String(), "2008") {
		t.Fatalf("unexpected /api/index response: %d %s", idxRec.Code, idxRec.Body.String())
	}

	// 1. Fast REST search finds exact Japanese body keyword (#1003 contains "全角文字") and comment-only keyword ("app-core" in #2005 comment)
	searchReq := httptest.NewRequest(http.MethodGet, "/api/search?q=%E5%85%A8%E8%A7%92%E6%96%87%E5%AD%97", nil)
	searchRec := httptest.NewRecorder()
	h.ServeHTTP(searchRec, searchReq)
	if searchRec.Code != http.StatusOK || !strings.Contains(searchRec.Body.String(), "1003") || !strings.Contains(searchRec.Body.String(), "全角文字") {
		t.Fatalf("expected #1003 with body snippet in /api/search response: %d %s", searchRec.Code, searchRec.Body.String())
	}
	commentSearchReq := httptest.NewRequest(http.MethodGet, "/api/search?q=app-core", nil)
	commentSearchRec := httptest.NewRecorder()
	h.ServeHTTP(commentSearchRec, commentSearchReq)
	if commentSearchRec.Code != http.StatusOK || !strings.Contains(commentSearchRec.Body.String(), "2005") {
		t.Fatalf("expected #2005 from comment search in /api/search: %d %s", commentSearchRec.Code, commentSearchRec.Body.String())
	}

	// 2. REST check-duplicates
	dupReq := httptest.NewRequest(http.MethodPost, "/api/articles/check-duplicates", strings.NewReader(`{"subject":"Coverity 静的解析手順"}`))
	dupRec := httptest.NewRecorder()
	h.ServeHTTP(dupRec, dupReq)
	if dupRec.Code != http.StatusOK || !strings.Contains(dupRec.Body.String(), "1002") {
		t.Fatalf("expected #1002 in check-duplicates response: %s", dupRec.Body.String())
	}

	// 3. /mcp endpoint is retired (404)
	mcpReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	mcpRec := httptest.NewRecorder()
	h.ServeHTTP(mcpRec, mcpReq)
	if mcpRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for retired /mcp endpoint, got %d", mcpRec.Code)
	}

	// 4. Skill bundle ZIP (REST-only, 2 skill files, no mcp.json.example)
	zipReq := httptest.NewRequest(http.MethodGet, "/api/skills/bundle.zip", nil)
	zipRec := httptest.NewRecorder()
	h.ServeHTTP(zipRec, zipReq)
	if zipRec.Code != http.StatusOK {
		t.Fatalf("skill zip failed: %d", zipRec.Code)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipRec.Body.Bytes()), int64(zipRec.Body.Len()))
	if err != nil {
		t.Fatalf("invalid skill zip: %v", err)
	}
	if len(zr.File) != 3 {
		t.Fatalf("expected 3 files (2 skills + 1 configured format template) in zip, got %d", len(zr.File))
	}

	// 4b. Compact index (?compact=1) omits excerpt to minimize LLM token usage
	compactReq := httptest.NewRequest(http.MethodGet, "/api/index?compact=1", nil)
	compactRec := httptest.NewRecorder()
	h.ServeHTTP(compactRec, compactReq)
	if compactRec.Code != http.StatusOK || strings.Contains(compactRec.Body.String(), `"excerpt"`) {
		t.Fatalf("expected compact index without excerpt, got %d %s", compactRec.Code, compactRec.Body.String())
	}

	// 5. PDF attachment proxy
	pdfReq := httptest.NewRequest(http.MethodGet, "/api/attachments/9001/v2_0_Release_Overview.pdf?inline=1", nil)
	pdfRec := httptest.NewRecorder()
	h.ServeHTTP(pdfRec, pdfReq)
	if pdfRec.Code != http.StatusOK || !strings.HasPrefix(pdfRec.Body.String(), "%PDF-1.4") {
		t.Fatalf("expected valid PDF stream, got status=%d", pdfRec.Code)
	}
}

func TestStaticAssetExplicitMIMETypes(t *testing.T) {
	// Simulate a Windows PC whose Registry misconfigures .mjs as text/plain.
	_ = mime.AddExtensionType(".mjs", "text/plain; charset=utf-8")

	cfg := config.DefaultConfig()
	store := redmine.NewDemoStore(cfg)
	fakeFS := fstest.MapFS{
		"index.html":               {Data: []byte("<!doctype html><html></html>")},
		"assets/pdf.worker.min.mjs": {Data: []byte("export const ok = true;")},
		"assets/app.js":            {Data: []byte("console.log('ok');")},
		"assets/app.css":           {Data: []byte("body { color: #000; }")},
	}
	srv := New(cfg, store, fakeFS)
	h := srv.Handler()

	cases := []struct {
		path     string
		wantMime string
	}{
		{"/assets/pdf.worker.min.mjs", "text/javascript"},
		{"/assets/app.js", "text/javascript"},
		{"/assets/app.css", "text/css"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", tc.path, rec.Code)
		}
		ct := rec.Header().Get("Content-Type")
		if !strings.Contains(ct, tc.wantMime) {
			t.Fatalf("%s: expected Content-Type containing %q (under nosniff), got %q", tc.path, tc.wantMime, ct)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: expected nosniff header", tc.path)
		}
	}
}

func TestSearchORFallbackAndDashboardConsistency(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	// OR fallback: one matching token ("Coverity") + one non-existent token ("zzzz_nope_999")
	req := httptest.NewRequest(http.MethodGet, "/api/search?q=Coverity+zzzz_nope_999", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1002") {
		t.Fatalf("expected OR fallback to match #1002: %d %s", rec.Code, rec.Body.String())
	}

	// Local reaction must immediately reflect in /api/board dashboard.myBadges (G: Team Supporter)
	reactReq := httptest.NewRequest(http.MethodPost, "/api/articles/1001/react", strings.NewReader(`{}`))
	reactReq.RemoteAddr = "127.0.0.1:2222"
	reactReq.Header.Set("X-Remote-User", "badge_tester")
	reactRec := httptest.NewRecorder()
	h.ServeHTTP(reactRec, reactReq)
	if reactRec.Code != http.StatusOK {
		t.Fatalf("react failed: %d", reactRec.Code)
	}

	boardReq := httptest.NewRequest(http.MethodGet, "/api/board", nil)
	boardReq.RemoteAddr = "127.0.0.1:2222"
	boardReq.Header.Set("X-Remote-User", "badge_tester")
	boardRec := httptest.NewRecorder()
	h.ServeHTTP(boardRec, boardReq)
	var board model.BoardData
	if err := json.Unmarshal(boardRec.Body.Bytes(), &board); err != nil {
		t.Fatalf("decode board: %v", err)
	}
	foundG := false
	for _, b := range board.Dashboard.MyBadges {
		if b.Code == "G" && b.Count == 1 {
			foundG = true
		}
	}
	if !foundG {
		t.Fatalf("expected local reaction to update myBadges(G).Count=1, got %+v", board.Dashboard.MyBadges)
	}
	if board.Dashboard.BeforeAfter == nil {
		t.Fatal("expected demo dashboard to populate beforeAfter comparison")
	}
}

func TestMultiUserIISRateLimitIsolation(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.RateLimitRPM = 2
	store := redmine.NewDemoStore(cfg)
	srv := New(cfg, store, nil)
	h := srv.Handler()

	// User A exhausts their 2 req/min quota from IIS (127.0.0.1).
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.RemoteAddr = "127.0.0.1:50001"
		req.Header.Set("X-Remote-User", `CORP\alice`)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("alice req %d expected 200, got %d", i+1, rec.Code)
		}
	}
	// Alice's 3rd request must be rate-limited (429).
	reqA3 := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqA3.RemoteAddr = "127.0.0.1:50001"
	reqA3.Header.Set("X-Remote-User", `CORP\alice`)
	recA3 := httptest.NewRecorder()
	h.ServeHTTP(recA3, reqA3)
	if recA3.Code != http.StatusTooManyRequests {
		t.Fatalf("alice 3rd req expected 429, got %d", recA3.Code)
	}

	// User B arriving from the SAME IIS proxy IP (127.0.0.1) must NOT be blocked!
	reqB := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqB.RemoteAddr = "127.0.0.1:50002"
	reqB.Header.Set("X-Remote-User", `CORP\bob`)
	recB := httptest.NewRecorder()
	h.ServeHTTP(recB, reqB)
	if recB.Code != http.StatusOK {
		t.Fatalf("bob should have an isolated rate-limit bucket behind IIS, got %d", recB.Code)
	}
}

func TestGzipMiddlewareAndStaticCacheControl(t *testing.T) {
	cfg := config.DefaultConfig()
	store := redmine.NewDemoStore(cfg)
	fakeFS := fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><html><body>hi</body></html>")},
		"assets/app.js": {Data: []byte("console.log('hello world');")},
	}
	srv := New(cfg, store, fakeFS)
	h := srv.Handler()

	// 1. /api/board with Accept-Encoding: gzip -> valid gzipped JSON
	req := httptest.NewRequest(http.MethodGet, "/api/board", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzipped /api/board, got code=%d enc=%q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("invalid gzip stream: %v", err)
	}
	plain, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil {
		t.Fatalf("gzip read failed: %v", err)
	}
	var board model.BoardData
	if err := json.Unmarshal(plain, &board); err != nil || len(board.Articles) == 0 {
		t.Fatalf("decompressed JSON invalid: err=%v len=%d", err, len(board.Articles))
	}

	// 2. Binary PDF attachment must NOT be gzipped
	pdfReq := httptest.NewRequest(http.MethodGet, "/api/attachments/9001/v2_0_Release_Overview.pdf?inline=1", nil)
	pdfReq.Header.Set("Accept-Encoding", "gzip")
	pdfRec := httptest.NewRecorder()
	h.ServeHTTP(pdfRec, pdfReq)
	if pdfRec.Header().Get("Content-Encoding") != "" || !strings.HasPrefix(pdfRec.Body.String(), "%PDF-1.4") {
		t.Fatalf("attachment should not be gzipped: enc=%q", pdfRec.Header().Get("Content-Encoding"))
	}

	// 3. Static asset Cache-Control headers
	assetReq := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	assetRec := httptest.NewRecorder()
	h.ServeHTTP(assetRec, assetReq)
	if !strings.Contains(assetRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control on /assets/app.js, got %q", assetRec.Header().Get("Cache-Control"))
	}
	idxReq := httptest.NewRequest(http.MethodGet, "/", nil)
	idxRec := httptest.NewRecorder()
	h.ServeHTTP(idxRec, idxReq)
	if idxRec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("expected no-cache on /, got %q", idxRec.Header().Get("Cache-Control"))
	}
}

func TestBaseBoardCacheInvalidationOnWrites(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	// Warm baseBoard + baseSearchDocs cache
	req0 := httptest.NewRequest(http.MethodGet, "/api/search?q=unique_cache_probe_999", nil)
	rec0 := httptest.NewRecorder()
	h.ServeHTTP(rec0, req0)
	if strings.Contains(rec0.Body.String(), "unique_cache_probe_999_title") {
		t.Fatal("unexpected pre-existing hit")
	}

	// Create new article -> must invalidate baseBoard + baseSearchDocs immediately
	createReq := httptest.NewRequest(http.MethodPost, "/api/articles", strings.NewReader(`{
		"subject":"unique_cache_probe_999_title",
		"description":"キャッシュ無効化の検証用本文",
		"kbType":"業務メモ"
	}`))
	createRec := httptest.NewRecorder()
	h.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		ID int `json:"id"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)

	// Search must immediately find the new article
	req1 := httptest.NewRequest(http.MethodGet, "/api/search?q=unique_cache_probe_999_title", nil)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if !strings.Contains(rec1.Body.String(), "unique_cache_probe_999_title") {
		t.Fatalf("baseSearchDocs cache was stale after create: %s", rec1.Body.String())
	}

	// Archive the article -> must immediately disappear from /api/search
	archReq := httptest.NewRequest(http.MethodPost, "/api/articles/"+strings.TrimSpace(jsonNumber(created.ID))+"/archive", strings.NewReader(`{"archived":true}`))
	archRec := httptest.NewRecorder()
	h.ServeHTTP(archRec, archReq)
	if archRec.Code != http.StatusOK {
		t.Fatalf("archive failed: %d %s", archRec.Code, archRec.Body.String())
	}
	req2 := httptest.NewRequest(http.MethodGet, "/api/search?q=unique_cache_probe_999_title", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	var afterArch struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &afterArch)
	if afterArch.Count != 0 {
		t.Fatalf("baseSearchDocs cache was stale after archive: %s", rec2.Body.String())
	}
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestCSRFAndBasePathHardening(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.BasePath = "/kb"
	cfg.Server.RateLimitRPM = 2
	srv := New(cfg, redmine.NewDemoStore(cfg), nil)
	h := srv.Handler()

	// 1. Exact /kb without trailing slash redirects to /kb/
	redirReq := httptest.NewRequest(http.MethodGet, "/kb?article=1001", nil)
	redirRec := httptest.NewRecorder()
	h.ServeHTTP(redirRec, redirReq)
	if redirRec.Code != http.StatusPermanentRedirect || redirRec.Header().Get("Location") != "/kb/?article=1001" {
		t.Fatalf("expected 308 redirect to /kb/?article=1001, got %d %q", redirRec.Code, redirRec.Header().Get("Location"))
	}

	// 2. CSRF: cross-site Sec-Fetch-Site blocked
	csrfReq := httptest.NewRequest(http.MethodPost, "/kb/api/articles/1001/react", strings.NewReader(`{}`))
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfRec := httptest.NewRecorder()
	h.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site POST, got %d", csrfRec.Code)
	}

	// 3. CSRF: text/plain simple form submit blocked
	ctReq := httptest.NewRequest(http.MethodPost, "/kb/api/articles/1001/react", strings.NewReader(`{}`))
	ctReq.Header.Set("Content-Type", "text/plain")
	ctRec := httptest.NewRecorder()
	h.ServeHTTP(ctRec, ctReq)
	if ctRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain POST, got %d", ctRec.Code)
	}

	// 4. Rate limit works INSIDE base_path ("/kb/api/health")
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/kb/api/health", nil)
		req.RemoteAddr = "10.0.0.9:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("req %d expected 200, got %d", i+1, rec.Code)
		}
	}
	req3 := httptest.NewRequest(http.MethodGet, "/kb/api/health", nil)
	req3.RemoteAddr = "10.0.0.9:1234"
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 3rd req under /kb/api/health, got %d", rec3.Code)
	}
}
