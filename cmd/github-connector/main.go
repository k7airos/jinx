// Command github-connector is JINX's self-hosted Reference Connector for
// monitoring authorized GitHub repository issues and comments via Action
// Connector HTTP v1. It defaults to dry_run=true, fails closed on missing
// authentication, rate limits, locked issues, or missing resources, and invokes
// the local `gh` CLI via exec.CommandContext without shell interpolation.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"jinx/internal/connector"
	ghconn "jinx/internal/connector/github"
)

func main() {
	cfgPath := flag.String("config", "config.json", "github connector config path")
	once := flag.Bool("once", false, "run one issue/comment poll pass and exit")
	skipRelay := flag.Bool("skip-relay", false, "with -once, fetch items without pushing to Relay or writing cursor/watermark/stats")
	backfill := flag.Bool("backfill", false, "with -once, include historical items older than max_initial_age_sec")
	backfillLimit := flag.Int("backfill-limit", 0, "with -once, maximum number of items to forward (0 means unlimited)")
	showItems := flag.Bool("show-items", false, "with -once, print human-readable summary of fetched items")
	jsonOut := flag.Bool("json", false, "with -once, print structured JSON report to stdout")
	flag.Parse()

	absCfg, err := filepath.Abs(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := ghconn.LoadConfig(absCfg)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if err := os.MkdirAll(cfg.StateDir, 0700); err != nil {
		log.Fatalf("create state_dir: %v", err)
	}
	conn, err := ghconn.NewConnector(cfg, nil)
	if err != nil {
		log.Fatalf("init connector: %v", err)
	}
	conn.SetConfigPath(absCfg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *once {
		if err := runOnce(ctx, conn, ghconn.PollOptions{
			SkipRelay:         *skipRelay,
			IncludeHistorical: *backfill,
			MaxForward:        *backfillLimit,
		}, *showItems, *jsonOut, os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	}

	lockPath := filepath.Join(cfg.StateDir, ".github-connector.lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		log.Fatalf("open lock: %v", err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		log.Fatal("another github-connector instance is already running")
	}

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.ListenAddr, err)
	}
	defer ln.Close()

	srv := &http.Server{
		Handler:           conn.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      time.Duration(cfg.GH.TimeoutSec+15) * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	var regClient *connector.RegistryClient
	regDone := make(chan struct{})
	if cfg.Registry.URL != "" {
		regClient, err = connector.NewRegistryClient(cfg.Registry, ln.Addr().String(), conn, conn.IsDryRun)
		if err != nil {
			log.Fatalf("init registry client: %v", err)
		}
		go func() {
			defer close(regDone)
			regClient.Run(ctx)
		}()
	} else {
		close(regDone)
	}

	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		runPollLoop(ctx, conn, time.Duration(cfg.PollIntervalSec)*time.Second)
	}()

	go func() {
		<-ctx.Done()
		if regClient != nil {
			unregCtx, unregCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = regClient.Unregister(unregCtx)
			unregCancel()
		}
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	log.Printf("github-connector listening on http://%s (dry_run=%t, targets=%d)", ln.Addr(), cfg.IsDryRun(), len(cfg.Targets))
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("http server error: %v", err)
		stop()
	}
	<-pollDone
	<-regDone
	fmt.Fprintln(os.Stderr, "github-connector stopped")
}

func runOnce(ctx context.Context, conn *ghconn.Connector, opts ghconn.PollOptions, showItems, jsonOut bool, w io.Writer) error {
	report, err := conn.PollOnceWithOptions(ctx, opts)
	if jsonOut {
		out := struct {
			Report ghconn.PollReport `json:"report"`
			Items  []ghconn.Item     `json:"items,omitempty"`
			Error  string            `json:"error,omitempty"`
		}{
			Report: report,
		}
		if showItems {
			out.Items = report.FetchedItems
		}
		if err != nil {
			out.Error = err.Error()
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
	} else {
		log.Printf("github-connector once report={polled:%d fetched:%d forwarded:%d relay_blocked:%d seen:%d hist:%d push_errors:%d} err=%v",
			report.TargetsPolled, report.ItemsFetched, report.Forwarded, report.RelayBlocked, report.SkippedSeen, report.SkippedHistorical, report.PushErrors, err)
		if showItems {
			printItems(w, report.FetchedItems)
		}
	}
	return err
}

func printItems(w io.Writer, items []ghconn.Item) {
	for i, item := range items {
		ts := ""
		if item.CreatedAtMS > 0 {
			ts = time.UnixMilli(item.CreatedAtMS).UTC().Format("2006-01-02 15:04:05Z")
		}
		msg := strings.Join(strings.Fields(item.Content), " ")
		if len(msg) > 160 {
			msg = msg[:160] + "..."
		}
		fmt.Fprintf(w, "[%d] %s/%s#%d (%s:%s) %s | %s | %s\n",
			i+1, item.Owner, item.Repo, item.IssueNumber, item.ItemKind, item.ID, ts, item.SenderLogin, msg)
	}
}

func runPollLoop(ctx context.Context, conn *ghconn.Connector, interval time.Duration) {
	run := func() {
		report, err := conn.PollOnce(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("[poll] forwarded=%d relay_blocked=%d seen=%d hist=%d errors=%d err=%v",
				report.Forwarded, report.RelayBlocked, report.SkippedSeen, report.SkippedHistorical, report.PushErrors, err)
		} else if report.Forwarded > 0 || report.RelayBlocked > 0 {
			log.Printf("[poll] fetched=%d forwarded=%d relay_blocked=%d",
				report.ItemsFetched, report.Forwarded, report.RelayBlocked)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
