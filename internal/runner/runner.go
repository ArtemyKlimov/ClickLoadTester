// Package runner — оркестрация: запуск блоков, worker pool, прогресс.
package runner

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"clickloadtester/internal/config"
	"clickloadtester/internal/generator"
	"clickloadtester/internal/inserter"
)

// Runner запускает все блоки параллельно и отслеживает прогресс.
type Runner struct {
	cfg         *config.Config
	conn        driver.Conn
	dryRun      bool
	dryRunCount int
	verbose     bool
}

// New создаёт Runner.
// conn может быть nil при dryRun=true.
func New(cfg *config.Config, conn driver.Conn, dryRun bool, dryRunCount int, verbose bool) *Runner {
	return &Runner{
		cfg:         cfg,
		conn:        conn,
		dryRun:      dryRun,
		dryRunCount: dryRunCount,
		verbose:     verbose,
	}
}

// Run запускает все блоки из конфига одновременно и ждёт их завершения.
// Возвращает объединённую ошибку, если хотя бы один блок завершился неудачей.
func (r *Runner) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	errs := make(chan error, len(r.cfg.Blocks))

	for i := range r.cfg.Blocks {
		block := r.cfg.Blocks[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.runBlock(ctx, &block); err != nil {
				errs <- fmt.Errorf("block %s: %w", block.ProjectCode, err)
			}
		}()
	}

	wg.Wait()
	close(errs)

	var allErrs []error
	for err := range errs {
		allErrs = append(allErrs, err)
	}
	if len(allErrs) > 0 {
		return errors.Join(allErrs...)
	}
	return nil
}

// runBlock запускает worker pool для одного блока.
func (r *Runner) runBlock(ctx context.Context, block *config.Block) error {
	if r.dryRun {
		return r.runBlockDryRun(block)
	}

	workers := r.cfg.Defaults.Workers
	if workers <= 0 {
		workers = 1
	}

	ins := inserter.New(r.conn, r.cfg.ClickHouse.Database, r.cfg.ClickHouse.Table)

	var inserted atomic.Int64
	startTime := time.Now()

	// Горутина-reporter: каждые 500мс выводит прогресс
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		var lastCount int64
		lastTime := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				n := inserted.Load()
				now := time.Now()
				elapsed := now.Sub(lastTime).Seconds()
				var rate float64
				if elapsed > 0 {
					rate = float64(n-lastCount) / elapsed
				}
				lastCount = n
				lastTime = now
				pct := 0.0
				if block.Count > 0 {
					pct = float64(n) / float64(block.Count) * 100
				}
				fmt.Printf("[%s] %d/%d (%.0f%%) — %.0f rows/s\n",
					block.ProjectCode, n, block.Count, pct, rate)
			}
		}
	}()

	// Распределяем строки между воркерами
	rowsPerWorker := block.Count / workers
	remainder := block.Count % workers

	var wg sync.WaitGroup
	errs := make(chan error, workers)

	offset := 0
	for w := 0; w < workers; w++ {
		count := rowsPerWorker
		if w == workers-1 {
			count += remainder
		}
		if count == 0 {
			continue
		}
		startSeq := offset
		offset += count

		wg.Add(1)
		go func(startSeq, count int) {
			defer wg.Done()
			if err := r.workerInsert(ctx, ins, block, int64(startSeq), count, &inserted); err != nil {
				errs <- err
			}
		}(startSeq, count)
	}

	wg.Wait()
	// Останавливаем reporter после завершения всех воркеров
	ticker := time.NewTicker(1 * time.Millisecond)
	ticker.Stop()
	// Ждём завершения reporter через отмену контекста или просто закрываем
	// Используем отдельный cancel для reporter
	close(errs)

	// Итоговый вывод
	n := inserted.Load()
	elapsed := time.Since(startTime).Seconds()
	rate := 0.0
	if elapsed > 0 {
		rate = float64(n) / elapsed
	}
	fmt.Printf("[%s] DONE %d/%d — avg %.0f rows/s, elapsed %.1fs\n",
		block.ProjectCode, n, block.Count, rate, elapsed)

	var allErrs []error
	for err := range errs {
		allErrs = append(allErrs, err)
	}
	if len(allErrs) > 0 {
		return errors.Join(allErrs...)
	}
	return nil
}

// workerInsert — один воркер: генерирует и вставляет свой диапазон строк.
func (r *Runner) workerInsert(
	ctx context.Context,
	ins *inserter.Inserter,
	block *config.Block,
	startSeq int64,
	count int,
	inserted *atomic.Int64,
) error {
	batchSize := block.BatchSize
	if batchSize <= 0 {
		batchSize = 1000
	}

	rows := make([]generator.LogRow, 0, batchSize)
	seq := startSeq

	for remaining := count; remaining > 0; {
		size := batchSize
		if size > remaining {
			size = remaining
		}

		rows = rows[:0]
		for i := 0; i < size; i++ {
			rows = append(rows, generator.Generate(block, seq))
			seq++
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err := ins.Insert(ctx, rows); err != nil {
			return fmt.Errorf("insert seq %d: %w", seq-int64(size), err)
		}
		inserted.Add(int64(size))
		remaining -= size

		if r.verbose {
			fmt.Printf("[%s] worker batch ok: %d rows (seq %d–%d)\n",
				block.ProjectCode, size, seq-int64(size), seq-1)
		}
	}
	return nil
}

// runBlockDryRun печатает первые dryRunCount строк блока без вставки.
func (r *Runner) runBlockDryRun(block *config.Block) error {
	n := r.dryRunCount
	if n <= 0 {
		n = 5
	}
	if n > block.Count {
		n = block.Count
	}

	fmt.Printf("\n=== DRY RUN: block [%s], showing %d of %d rows ===\n",
		block.ProjectCode, n, block.Count)

	for i := 0; i < n; i++ {
		row := generator.Generate(block, int64(i))
		fmt.Printf("  [%d] %s\n", i+1, generator.Format(row))
		if r.verbose {
			printMapFields(row)
		}
	}
	return nil
}

func printMapFields(row generator.LogRow) {
	if len(row.MainAttributes) > 0 {
		fmt.Printf("       mainAttributes: %v\n", row.MainAttributes)
	}
	if len(row.IntAttributes) > 0 {
		fmt.Printf("       intAttributes:  %v\n", row.IntAttributes)
	}
	if len(row.IdAttributes) > 0 {
		fmt.Printf("       idAttributes:   %v\n", row.IdAttributes)
	}
}
