package redmine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

func TestLiveClientOmitsZeroLockVersionOnUpdate(t *testing.T) {
	var sawLockVersionKey bool
	var putCount int

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/issues/101.json":
			// Standard Redmine GET /issues/{id}.json omits lock_version.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issue":{"id":101,"project":{"id":1,"name":"team_knowledge"},"subject":"Test","status":{"id":1,"name":"公開中"}}}`))
		case r.Method == http.MethodPut && r.URL.Path == "/issues/101.json":
			putCount++
			var body struct {
				Issue map[string]interface{} `json:"issue"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode PUT body: %v", err)
			}
			if _, exists := body.Issue["lock_version"]; exists {
				sawLockVersionKey = true
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = ts.URL
	cfg.Redmine.APIKey = "test-key"
	cfg.Mapping.Statuses.ArchiveStatusID = 9
	client := NewLiveClient(cfg)

	if err := client.AddComment(context.Background(), 101, "テストコメント", false, "sato"); err != nil {
		t.Fatalf("AddComment failed: %v", err)
	}
	if err := client.SetArchived(context.Background(), 101, true, "sato"); err != nil {
		t.Fatalf("SetArchived failed: %v", err)
	}
	if putCount != 2 {
		t.Fatalf("expected 2 PUT calls, got %d", putCount)
	}
	if sawLockVersionKey {
		t.Fatal("PUT payload must NOT include lock_version when Redmine omitted it (0)")
	}
}

func TestLiveClientGetAttachmentFallsBackWhenMetaReturns406(t *testing.T) {
	var tsURL string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/attachments/555.json":
			// Simulate Redmine returning HTTP 406 Not Acceptable on /attachments/{id}.json
			http.Error(w, "Not Acceptable", http.StatusNotAcceptable)
		case "/issues.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"total_count":1,"issues":[{"id":101,"project":{"id":1,"name":"team_knowledge"},"subject":"With PDF","attachments":[{"id":555,"filename":"guide.pdf","content_type":"application/pdf","content_url":"` + tsURL + `/attachments/download/555/guide.pdf"}]}]}`))
		case "/attachments/download/555/guide.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF-1.4 sample"))
		default:
			http.NotFound(w, r)
		}
	}))
	tsURL = ts.URL
	defer ts.Close()

	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = ts.URL
	cfg.Redmine.APIKey = "test-key"
	cfg.Projects = []config.ProjectConfig{{ID: "team_knowledge", Label: "ナレッジ"}}
	client := NewLiveClient(cfg)

	att, err := client.GetAttachment(context.Background(), 555)
	if err != nil {
		t.Fatalf("GetAttachment should succeed via content_url fallback on 406, got error: %v", err)
	}
	if att.Filename != "guide.pdf" || string(att.Data) != "%PDF-1.4 sample" {
		t.Fatalf("unexpected attachment payload: %+v", att)
	}
}

func TestLiveClientUnarchiveResolvesPublishedStatusID(t *testing.T) {
	var putStatusID float64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/issue_statuses.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issue_statuses":[{"id":4,"name":"公開中","is_closed":false},{"id":9,"name":"アーカイブ","is_closed":true}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/issues/101.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issue":{"id":101,"project":{"id":1,"name":"team_knowledge"},"subject":"Test","status":{"id":9,"name":"アーカイブ"}}}`))
		case r.Method == http.MethodPut && r.URL.Path == "/issues/101.json":
			var body struct {
				Issue map[string]interface{} `json:"issue"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			putStatusID, _ = body.Issue["status_id"].(float64)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = ts.URL
	cfg.Redmine.APIKey = "test-key"
	client := NewLiveClient(cfg)

	if err := client.SetArchived(context.Background(), 101, false, "sato"); err != nil {
		t.Fatalf("SetArchived(false) failed: %v", err)
	}
	if int(putStatusID) != 4 {
		t.Fatalf("expected unarchive to resolve published status_id=4, got %v", putStatusID)
	}
}

func TestLiveClientGetRawIssueSucceedsDuringExpiredSWRWindow(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/issues.json":
			_, _ = w.Write([]byte(`{"total_count":1,"issues":[{"id":201,"project":{"id":42,"name":"社内ナレッジ（日本語名）"},"subject":"テスト記事"}]}`))
		case "/issues/201.json":
			_, _ = w.Write([]byte(`{"issue":{"id":201,"project":{"id":42,"name":"社内ナレッジ（日本語名）"},"subject":"テスト記事"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = ts.URL
	cfg.Redmine.APIKey = "test-key"
	cfg.Redmine.CacheTTLSeconds = 1
	// Configured ID & Label intentionally differ from Redmine's project.name so projectIDMap is required.
	cfg.Projects = []config.ProjectConfig{{ID: "team_kb", Label: "KB"}}
	client := NewLiveClient(cfg)

	// Populate projectIDMap via initial list, then invalidate listCache to simulate expired SWR window.
	if _, err := client.ListRawIssues(context.Background()); err != nil {
		t.Fatalf("initial ListRawIssues failed: %v", err)
	}
	client.listCache.Invalidate()

	// GetRawIssue must still resolve project #42 -> "team_kb" without failing!
	raw, err := client.GetRawIssue(context.Background(), 201)
	if err != nil {
		t.Fatalf("GetRawIssue failed during expired listCache: %v", err)
	}
	if raw.ProjectID != "team_kb" {
		t.Fatalf("expected ProjectID=team_kb, got %q", raw.ProjectID)
	}
}
