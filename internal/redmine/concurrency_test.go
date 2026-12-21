package redmine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
)

func TestLiveClientConcurrentUpdatesSerializedPerIssue(t *testing.T) {
	var mu sync.Mutex
	lockVersion := 1
	updates := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			mu.Lock()
			lv := lockVersion
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"issue": map[string]interface{}{
					"id":           1001,
					"lock_version": lv,
					"project":      map[string]interface{}{"id": 1, "name": "定型業務"},
					"subject":      "Test",
				},
			})
		case http.MethodPut:
			var body struct {
				Issue struct {
					LockVersion int `json:"lock_version"`
				} `json:"issue"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			defer mu.Unlock()
			if body.Issue.LockVersion != lockVersion {
				w.WriteHeader(http.StatusConflict)
				return
			}
			lockVersion++
			updates++
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = srv.URL
	cfg.Redmine.APIKey = "test-key"
	client := NewLiveClient(cfg)

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := client.AddComment(context.Background(), 1001, "hi", false, "tanaka"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("unexpected concurrent AddComment error: %v", err)
	}
	if updates != workers {
		t.Fatalf("expected %d serialized updates, got %d", workers, updates)
	}
}

func TestLiveClientBlocksRedirectSSRF(t *testing.T) {
	evilHit := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	redmineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer redmineSrv.Close()

	cfg := config.DefaultConfig()
	cfg.Redmine.BaseURL = redmineSrv.URL
	cfg.Redmine.APIKey = "secret-key"
	client := NewLiveClient(cfg)

	_, err := client.GetRawIssue(context.Background(), 1)
	if err == nil {
		t.Fatal("expected 302 redirect from Redmine to fail instead of following")
	}
	if evilHit {
		t.Fatal("SSRF/API-key leak: httpClient followed 302 redirect to external host")
	}
}
