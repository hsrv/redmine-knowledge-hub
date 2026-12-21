package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/model"
	"github.com/hsrv/redmine-knowledge-hub/internal/redmine"
)

type benchStore struct {
	raw []redmine.RawIssueWithProject
}

func newBenchStore(n int) *benchStore {
	now := time.Now()
	users := []redmine.IDName{
		{ID: 1, Name: "佐藤 健太"},
		{ID: 2, Name: "田中 美咲"},
		{ID: 3, Name: "鈴木 大輔"},
		{ID: 4, Name: "山田 花子"},
		{ID: 5, Name: "渡辺 翔"},
	}
	kbTypes := []string{model.TypeProcedure, model.TypeMemo, model.TypeSOS, model.TypeSummary}
	body := strings.Repeat("## 手順セクション\nこれはベンチマーク用の現実的な本文テキストです。ビルド手順やエラー対処（LNK1104）と判断理由（Why）を記載します。\n\n", 12)

	raw := make([]redmine.RawIssueWithProject, 0, n)
	for i := 1; i <= n; i++ {
		u := users[i%len(users)]
		projID := "team_knowledge"
		if i%5 == 0 {
			projID = "team_routine"
		}
		created := now.AddDate(0, 0, -(i % 450)).Format(time.RFC3339)
		updated := now.AddDate(0, 0, -(i % 120)).Format(time.RFC3339)
		raw = append(raw, redmine.RawIssueWithProject{
			ProjectID: projID,
			Issue: redmine.RawIssue{
				ID:          i,
				Project:     redmine.IDName{ID: 1, Name: projID},
				Tracker:     redmine.IDName{ID: 1, Name: "ナレッジ"},
				Status:      redmine.IDName{ID: 1, Name: "公開中"},
				Author:      u,
				Subject:     fmt.Sprintf("社内ナレッジ記事 #%d Coverity ビルド手順と運用メモ", i),
				Description: body,
				CustomFields: []redmine.RawCustomField{
					{ID: 1, Name: "kb_type", Value: kbTypes[i%len(kbTypes)]},
				},
				Journals: []redmine.RawJournal{
					{ID: i * 10, User: users[(i+1)%len(users)], Notes: "確認しました。app-core を先にビルドしてください。", CreatedOn: updated},
				},
				CreatedOn:   created,
				UpdatedOn:   updated,
				LockVersion: 1,
			},
		})
	}
	return &benchStore{raw: raw}
}

func (b *benchStore) IsDemo() bool { return false }
func (b *benchStore) ListRawIssues(ctx context.Context) ([]redmine.RawIssueWithProject, error) {
	return b.raw, nil
}
func (b *benchStore) GetRawIssue(ctx context.Context, id int) (redmine.RawIssueWithProject, error) {
	if id >= 1 && id <= len(b.raw) {
		return b.raw[id-1], nil
	}
	return redmine.RawIssueWithProject{}, fmt.Errorf("not found")
}
func (b *benchStore) ToggleHelpful(ctx context.Context, id int, user string, today string) (bool, error) {
	return true, nil
}
func (b *benchStore) AddComment(ctx context.Context, id int, notes string, resolveSOS bool, user string) error {
	return nil
}
func (b *benchStore) SetArchived(ctx context.Context, id int, archived bool, user string) error {
	return nil
}
func (b *benchStore) CreateArticle(ctx context.Context, req redmine.CreateArticleRequest) (int, error) {
	return 9999, nil
}
func (b *benchStore) UpdateArticle(ctx context.Context, id int, req redmine.UpdateArticleRequest, user string) error {
	return nil
}
func (b *benchStore) GetAttachment(ctx context.Context, attachmentID int) (*redmine.AttachmentData, error) {
	return nil, fmt.Errorf("not found")
}
func (b *benchStore) InvalidateCache() {}

func newBenchServer500() http.Handler {
	cfg := config.DefaultConfig()
	cfg.Server.RateLimitRPM = 0 // disable rate limit for benchmark
	cfg.Server.ViewsFile = ""
	cfg.Server.UserDataFile = ""
	cfg.Server.ReactionsFile = ""
	srv := New(cfg, newBenchStore(500), nil)
	return srv.Handler()
}

func BenchmarkAPI_Board_500(b *testing.B) {
	h := newBenchServer500()
	var lastBytes int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/board", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
		lastBytes = rec.Body.Len()
	}
	b.ReportMetric(float64(lastBytes)/1024.0, "KB/resp")
}

func BenchmarkAPI_ArticleDetail_500(b *testing.B) {
	h := newBenchServer500()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/articles/42", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkAPI_Search_500(b *testing.B) {
	h := newBenchServer500()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/search?q=Coverity+LNK1104", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkAPI_Index_500(b *testing.B) {
	h := newBenchServer500()
	var lastBytes int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/index", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
		lastBytes = rec.Body.Len()
	}
	b.ReportMetric(float64(lastBytes)/1024.0, "KB/resp")
}
