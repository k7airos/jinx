// Command jinx-memory-summarizer is a standalone, local-model-free 2-tier
// scheduled memory summarization plugin for JINX. It produces:
//   - Phase 0 combined memory.md (<= 3,200 runes) for immediate drop-in via local_policy.json knowledge_bases
//   - Phase 1 structured layer1/persona.{md,json} + snapshots/ and layer2/daily/*.md + archive/weekly-*.md
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"jinx/internal/memorysummarizer"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("jinx-memory-summarizer", flag.ContinueOnError)
	fs.SetOutput(stderr)

	cfgPath := fs.String("config", "config.json", "path to memory-summarizer JSON config")
	once := fs.Bool("once", false, "run one summarization pass and exit")
	daemon := fs.Bool("daemon", false, "run continuous daily quiet-hour scheduler with wake catch-up")
	date := fs.String("date", "", "explicit date (YYYY-MM-DD) to summarize (default: wake catch-up window)")
	container := fs.String("container", "", "explicit container ID or sanitized ID to process")
	dryRun := fs.Bool("dry-run", false, "run summarization without writing output files")
	forceLayer1 := fs.Bool("force-layer1", false, "force Layer 1 persona synthesis regardless of cadence/sample gates")
	checkConfig := fs.Bool("check-config", false, "validate config file and exit")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *once && *daemon {
		fmt.Fprintln(stderr, "error: -once and -daemon are mutually exclusive")
		return 2
	}

	absCfg, err := filepath.Abs(*cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: resolve config path: %v\n", err)
		return 1
	}
	cfg, err := memorysummarizer.LoadConfig(absCfg)
	if err != nil {
		fmt.Fprintf(stderr, "error: load config: %v\n", err)
		return 1
	}

	if *checkConfig {
		fmt.Fprintf(stdout, "config OK: provider=%s model=%s history_dir=%s memory_dir=%s daily_time=%s\n",
			cfg.LLM.Provider, cfg.LLM.Model, cfg.HistoryDir, cfg.MemoryDir, cfg.Schedule.DailyTime)
		return 0
	}

	logger := log.New(stderr, "[jinx-memory-summarizer] ", log.LstdFlags)

	var lock *memorysummarizer.FileLock
	if !*dryRun {
		lock, err = memorysummarizer.AcquireLock(cfg.MemoryDir)
		if err != nil {
			fmt.Fprintf(stderr, "error: acquire lock: %v\n", err)
			return 1
		}
		defer lock.Release()
	}

	summarizer, err := memorysummarizer.NewSummarizer(cfg, nil, logger)
	if err != nil {
		fmt.Fprintf(stderr, "error: init summarizer: %v\n", err)
		return 1
	}

	opts := memorysummarizer.RunOptions{
		Date:        *date,
		Container:   *container,
		DryRun:      *dryRun,
		ForceLayer1: *forceLayer1,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *daemon {
		if err := summarizer.RunDaemon(ctx, opts); err != nil {
			fmt.Fprintf(stderr, "error: daemon failed: %v\n", err)
			return 1
		}
		return 0
	}

	report, runErr := summarizer.RunOnce(ctx, opts)
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)
	if runErr != nil {
		fmt.Fprintf(stderr, "error: summarization pass finished with errors: %v\n", runErr)
		return 1
	}
	return 0
}
