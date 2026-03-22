// Command clickloadtester — CLI для нагрузочного тестирования вставки в ClickHouse.
//
// Использование:
//
//	clickloadtester -config configs/config.yaml
//	clickloadtester -config configs/config.yaml -dry-run -dry-run-count 5
//	clickloadtester -config configs/config.yaml -workers 8
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"clickloadtester/internal/chclient"
	"clickloadtester/internal/config"
	"clickloadtester/internal/runner"
)

func main() {
	configPath := flag.String("config", "configs/config.yaml", "Path to YAML config file")
	dryRun := flag.Bool("dry-run", false, "Dry run: generate and print rows without inserting")
	dryRunCount := flag.Int("dry-run-count", 5, "Number of sample rows to print per block in dry-run mode")
	workers := flag.Int("workers", 0, "Override workers count from config (0 = use config value)")
	verbose := flag.Bool("verbose", false, "Verbose output (per-batch progress)")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	if *workers > 0 {
		cfg.Defaults.Workers = *workers
	}

	// Обработка сигналов для graceful shutdown
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if *dryRun {
		r := runner.New(cfg, nil, true, *dryRunCount, *verbose)
		if err := r.Run(ctx); err != nil {
			log.Fatalf("dry-run: %v", err)
		}
		return
	}

	// Подключение к ClickHouse
	skipVerify := cfg.ClickHouse.TLSSkipVerify
	conn, err := chclient.NewDriverConn(ctx, chclient.ConnectOptions{
		Host:           cfg.ClickHouse.Host,
		Port:           cfg.ClickHouse.Port,
		Database:       cfg.ClickHouse.Database,
		User:           cfg.ClickHouse.User,
		Password:       cfg.ClickHouse.Password,
		Secure:         cfg.ClickHouse.Secure,
		TLSSkipVerify:  &skipVerify,
		TLSCAFile:      cfg.ClickHouse.TLSCAFile,
		TLSPfxFile:     cfg.ClickHouse.TLSPfxFile,
		TLSPfxPassword: cfg.ClickHouse.TLSPfxPassword,
	})
	if err != nil {
		log.Fatalf("connect to ClickHouse %s:%d: %v", cfg.ClickHouse.Host, cfg.ClickHouse.Port, err)
	}
	defer func() { _ = conn.Close() }()

	protocol := "native"
	nativePort := cfg.ClickHouse.Port == chclient.PortNative || cfg.ClickHouse.Port == chclient.PortNativeTLS
	if cfg.ClickHouse.Port == chclient.PortHTTPS || (cfg.ClickHouse.Secure && !nativePort) {
		protocol = "https"
	} else if cfg.ClickHouse.Port == chclient.PortHTTP {
		protocol = "http"
	}
	fmt.Printf("Connected to ClickHouse %s:%d (db=%s, table=%s, protocol=%s)\n",
		cfg.ClickHouse.Host, cfg.ClickHouse.Port,
		cfg.ClickHouse.Database, cfg.ClickHouse.Table, protocol)
	fmt.Printf("Blocks: %d | Workers per block: %d\n\n", len(cfg.Blocks), cfg.Defaults.Workers)

	start := time.Now()
	r := runner.New(cfg, conn, false, 0, *verbose)
	if err := r.Run(ctx); err != nil {
		log.Fatalf("run failed: %v", err)
	}

	fmt.Printf("\nTotal elapsed: %.1fs\n", time.Since(start).Seconds())
}
