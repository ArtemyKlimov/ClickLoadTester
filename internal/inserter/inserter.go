// Package inserter — batch-вставка строк в ClickHouse через PrepareBatch.
package inserter

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"clickloadtester/internal/generator"
)

// insertColumns — явный список колонок INSERT (исключены DEFAULT-колонки timeBucket10s и snowLogId).
const insertColumns = `localTime, projectCode, risCode, appType, level, appName, levelInt, text, stack, namespace, ` +
	`source_type, hostAddress, hostName, podName, traceId, eventId, messageId, callId, extEventId, ` +
	`tslgMdc, tslgOtherFields, mdmId, spanId, msgUID, requestId, operationId, sessionId, ` +
	`requestBody, responseBody, environment, error, ` +
	`idAttributes, lowCardinalityAttributes, mainAttributes, intAttributes, resourcesAttributes, otherFields`

// Inserter выполняет batch-вставку строк в ClickHouse.
type Inserter struct {
	conn    driver.Conn
	query   string
	retries int
}

// New создаёт Inserter для таблицы database.table.
func New(conn driver.Conn, database, table string) *Inserter {
	return &Inserter{
		conn:    conn,
		query:   fmt.Sprintf("INSERT INTO %s.%s (%s)", database, table, insertColumns),
		retries: 3,
	}
}

// Insert вставляет срез строк одним batch'ем. При ошибке делает до 3 попыток с экспоненциальной паузой.
func (ins *Inserter) Insert(ctx context.Context, rows []generator.LogRow) error {
	var lastErr error
	for attempt := 0; attempt < ins.retries; attempt++ {
		if attempt > 0 {
			pause := time.Duration(attempt*attempt) * 300 * time.Millisecond
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pause):
			}
		}

		if err := ins.insertOnce(ctx, rows); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return fmt.Errorf("insert failed after %d attempts: %w", ins.retries, lastErr)
}

func (ins *Inserter) insertOnce(ctx context.Context, rows []generator.LogRow) error {
	batch, err := ins.conn.PrepareBatch(ctx, ins.query)
	if err != nil {
		return fmt.Errorf("prepare batch: %w", err)
	}

	for i := range rows {
		if err := batch.AppendStruct(&rows[i]); err != nil {
			_ = batch.Abort()
			return fmt.Errorf("append row %d: %w", i, err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("send batch: %w", err)
	}
	return nil
}
