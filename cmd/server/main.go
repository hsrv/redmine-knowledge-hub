package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	knowledgehub "github.com/hsrv/redmine-knowledge-hub"
	"github.com/hsrv/redmine-knowledge-hub/internal/config"
	"github.com/hsrv/redmine-knowledge-hub/internal/digest"
	"github.com/hsrv/redmine-knowledge-hub/internal/reactions"
	"github.com/hsrv/redmine-knowledge-hub/internal/redmine"
	"github.com/hsrv/redmine-knowledge-hub/internal/report"
	"github.com/hsrv/redmine-knowledge-hub/internal/server"
	"github.com/hsrv/redmine-knowledge-hub/internal/views"
)

// Version is injected at build time via -ldflags "-X main.Version=vX.Y.Z".
var Version = "dev"

func main() {
	var (
		showVersion        = flag.Bool("version", false, "Print version and exit")
		configPath         = flag.String("config", "config.yaml", "Path to YAML configuration file")
		listenOverride     = flag.String("listen", "", "Override server.listen_addr (e.g. 127.0.0.1:8080)")
		demoMode           = flag.Bool("demo", false, "Run with built-in multi-project demo data (no Redmine required)")
		checkConfig        = flag.Bool("check-config", false, "Validate config.yaml and test Redmine connectivity, then exit")
		discoverRedmine    = flag.Bool("discover-redmine", false, "Inspect Redmine and print auto-generated config.yaml to stdout (or -out file)")
		discoverURL        = flag.String("redmine-url", "", "Redmine base URL for -discover-redmine (or REDMINE_BASE_URL env)")
		discoverProjects   = flag.String("projects", "team_routine,team_knowledge", "Comma-separated project IDs for -discover-redmine")
		outFile            = flag.String("out", "", "Output file path (UTF-8 without BOM) for -discover-redmine")
		notifyDigest       = flag.Bool("notify-digest", false, "Send periodic Teams Adaptive Card digest and exit")
		notifyDigestDryRun = flag.Bool("notify-digest-dry-run", false, "Build Teams Adaptive Card digest and print JSON to stdout without sending")
		monthlyReport      = flag.Bool("monthly-report", false, "Print monthly adoption report (Markdown or CSV) and exit")
		reportMonths       = flag.Int("months", 6, "Number of months to include in -monthly-report (1-36)")
		reportFormat       = flag.String("format", "md", "Output format for -monthly-report: md or csv")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("redmine-knowledge-hub %s\n", Version)
		return
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// 1. Discover mode
	if *discoverRedmine {
		baseURL := strings.TrimSpace(*discoverURL)
		if baseURL == "" {
			baseURL = strings.TrimSpace(os.Getenv("REDMINE_BASE_URL"))
		}
		apiKey := strings.TrimSpace(os.Getenv("REDMINE_API_KEY"))
		if baseURL == "" || apiKey == "" {
			log.Fatalf("-discover-redmine requires -redmine-url (or REDMINE_BASE_URL) and REDMINE_API_KEY env")
		}
		var pids []string
		for _, p := range strings.Split(*discoverProjects, ",") {
			if p = strings.TrimSpace(p); p != "" {
				pids = append(pids, p)
			}
		}
		yamlText, err := redmine.DiscoverConfig(ctx, baseURL, apiKey, pids)
		if err != nil {
			log.Fatalf("discover failed: %v", err)
		}
		if dst := strings.TrimSpace(*outFile); dst != "" {
			if err := os.WriteFile(dst, []byte(yamlText), 0o644); err != nil {
				log.Fatalf("failed to write %s: %v", dst, err)
			}
			fmt.Printf("Wrote %s (UTF-8)\n", dst)
			return
		}
		fmt.Print(yamlText)
		return
	}

	// Load configuration (in demo mode, config.yaml is optional).
	var cfg *config.Config
	if *demoMode {
		if loaded, err := config.Load(*configPath); err == nil {
			cfg = loaded
		} else {
			cfg = config.DefaultConfig()
			cfg.ApplyDefaultsAndEnv()
		}
	} else {
		var err error
		cfg, err = config.Load(*configPath)
		if err != nil {
			log.Fatalf("failed to load config (%s): %v\nHint: copy config.example.yaml to config.yaml or run with -demo", *configPath, err)
		}
	}

	if strings.TrimSpace(*listenOverride) != "" {
		cfg.Server.ListenAddr = strings.TrimSpace(*listenOverride)
	}

	// 2. Check-config mode
	if *checkConfig {
		if err := redmine.CheckConfig(ctx, cfg); err != nil {
			log.Fatalf("config check failed: %v", err)
		}
		fmt.Println("Configuration check succeeded.")
		return
	}

	// Build store
	var store redmine.Store
	if *demoMode {
		store = redmine.NewDemoStore(cfg)
	} else {
		if err := cfg.Validate(); err != nil {
			log.Fatalf("invalid config: %v", err)
		}
		store = redmine.NewLiveClient(cfg)
	}

	// 3. Teams Digest CLI mode
	if *notifyDigest || *notifyDigestDryRun {
		raw, err := store.ListRawIssues(ctx)
		if err != nil {
			log.Fatalf("failed to fetch issues for digest: %v", err)
		}
		now := time.Now()
		board := redmine.BuildBoardData(cfg, raw, "digest-bot", store.IsDemo(), now)
		if !store.IsDemo() {
			reactFile := strings.TrimSpace(cfg.Server.ReactionsFile)
			if reactFile == "" {
				reactFile = "reactions.json"
			}
			rs := reactions.NewStore(reactFile)
			reactSnap := rs.Snapshot()
			vc := views.NewCounter(strings.TrimSpace(cfg.Server.ViewsFile), nil)
			viewSnap := vc.Snapshot()
			totalViews := 0
			for i := range board.Articles {
				art := &board.Articles[i]
				art.ViewCount = viewSnap[art.ID]
				if !art.Archived {
					totalViews += art.ViewCount
				}
				if r, ok := reactSnap[art.ID]; ok {
					art.Reactions = r
					art.HelpfulCount = r.HelpfulCount
					art.UniqueHelpful = len(r.Daily)
				}
			}
			board.Dashboard = redmine.ComputeDashboard(cfg, board.Articles, "digest-bot", now, vc.MonthlySnapshot(), false)
			board.Dashboard.TotalViews = totalViews
			board.Dashboard.Views30d = vc.RecentDaysTotal(now, 30)
		}
		summary := digest.BuildSummary(board, now, cfg.Digest.WindowDays, cfg.Digest.MaxStaleItems)
		card := digest.BuildTeamsAdaptiveCard(cfg, summary)

		if *notifyDigestDryRun {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(card); err != nil {
				log.Fatalf("encode digest json: %v", err)
			}
			return
		}
		if err := digest.SendTeamsWebhook(ctx, cfg.Digest.WebhookURL, card, cfg.Redmine.Timeout()); err != nil {
			log.Fatalf("send Teams webhook failed: %v", err)
		}
		log.Printf("Teams digest sent successfully (new=%d, open_sos=%d, levelups=%d)",
			len(summary.NewlyAdded), len(summary.OpenSOS), len(summary.RecentLevelUps))
		return
	}

	// 3.5 Monthly report CLI mode
	if *monthlyReport {
		raw, err := store.ListRawIssues(ctx)
		if err != nil {
			log.Fatalf("monthly-report: failed to fetch issues: %v", err)
		}
		now := time.Now()
		board := redmine.BuildBoardData(cfg, raw, "report-bot", store.IsDemo(), now)
		var monthlyViews map[string]int
		if !store.IsDemo() && strings.TrimSpace(cfg.Server.ViewsFile) != "" {
			vc := views.NewCounter(strings.TrimSpace(cfg.Server.ViewsFile), nil)
			monthlyViews = vc.MonthlySnapshot()
		}
		rows := report.BuildMonthlyRows(cfg, board.Articles, monthlyViews, now, *reportMonths)
		if strings.EqualFold(strings.TrimSpace(*reportFormat), "csv") {
			fmt.Print(report.FormatCSV(rows))
			return
		}
		fmt.Print(report.FormatMarkdown(rows))
		return
	}

	// 4. Web server mode
	var webFS fs.FS
	if sub, err := knowledgehub.WebDistFS(); err == nil {
		webFS = sub
	} else {
		log.Printf("warning: embedded web/dist unavailable: %v", err)
	}

	srv := server.New(cfg, store, webFS)
	srv.SetVersion(Version)
	go func() {
		warmCtx, warmCancel := context.WithTimeout(context.Background(), cfg.Redmine.Timeout())
		defer warmCancel()
		if err := srv.Warmup(warmCtx); err != nil {
			log.Printf("initial cache warmup skipped: %v", err)
		}
	}()
	httpServer := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	modeLabel := "LIVE Redmine"
	if *demoMode {
		modeLabel = "DEMO"
	}
	log.Printf("Redmine Knowledge Hub (%s) listening on http://%s", modeLabel, cfg.Server.ListenAddr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		srv.Flush()
		log.Fatalf("server error: %v", err)
	}
	// Always flush debounced stores synchronously in the main goroutine before exit.
	srv.Flush()
}
