// Package chclient — клиент ClickHouse (native-протокол: подключение, запросы, EXPLAIN, сбор метрик).
package chclient

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"golang.org/x/crypto/pkcs12"
)

// Client интерфейс для выполнения запросов к ClickHouse.
type Client interface {
	Ping(ctx context.Context) error
	Query(ctx context.Context, query string) (rows int, readRows, readBytes uint64, stats *QueryStats, err error)
	Explain(ctx context.Context, query string) (explainText string, err error)
	Close() error
}

// ConnectOptions — параметры подключения (из конфига).
type ConnectOptions struct {
	Host           string
	Port           int
	Database       string
	User           string
	Password       string
	Table          string // для запроса system.parts по партициям из query_log (опционально)
	Secure         bool
	TLSSkipVerify  *bool
	TLSCAFile      string
	TLSPfxFile     string
	TLSPfxPassword string
}

// PartitionInfo — сведения о партиции из system.parts (partition, rows, bytes).
type PartitionInfo struct {
	Partition string
	Rows      uint64
	Bytes     uint64
}

// QueryStats — метрики из query_log (и system.parts по партициям запроса).
type QueryStats struct {
	QueryID          string          // ID запроса для поиска в system.query_log
	ReadRows         uint64
	ReadBytes        uint64
	MemoryUsage      uint64
	Partitions       []string        // partition ID из query_log
	PartitionDetails []PartitionInfo // строки/байты по каждой партиции из system.parts
}

// nativeClient — реализация Client через clickhouse-go/v2 (native или HTTP/HTTPS).
type nativeClient struct {
	conn    driver.Conn
	useHTTP bool
	db      string
	table   string // для запроса system.parts по партициям
}

// Стандартные порты ClickHouse.
const (
	PortHTTP        = 8123 // HTTP-интерфейс
	PortHTTPS       = 8443 // HTTPS-интерфейс
	PortNative      = 9000 // native-протокол
	PortNativeTLS   = 9440 // native-протокол + TLS
)

// New создаёт клиент и подключается к ClickHouse.
// HTTP-протокол используется если: порт 8123/8443 ИЛИ secure=true на нестандартном порту (не 9000/9440).
func New(ctx context.Context, opt ConnectOptions) (Client, error) {
	if opt.Port == 0 {
		opt.Port = 9000
	}
	addr := fmt.Sprintf("%s:%d", opt.Host, opt.Port)

	nativePort := opt.Port == PortNative || opt.Port == PortNativeTLS
	useHTTP := opt.Port == PortHTTP || opt.Port == PortHTTPS || (opt.Secure && !nativePort)
	maxOpen := 2
	if useHTTP {
		maxOpen = 1
	}
	opts := &clickhouse.Options{
		Addr: []string{addr},
		Auth: clickhouse.Auth{
			Database: opt.Database,
			Username: opt.User,
			Password: opt.Password,
		},
		DialTimeout:  10 * time.Second,
		MaxOpenConns: maxOpen,
		MaxIdleConns: 1,
	}

	if useHTTP {
		opts.Protocol = clickhouse.HTTP
		opts.Settings = clickhouse.Settings{"session_id": "ct-" + hex.EncodeToString(mustRand(8))}
	}

	if opt.Secure || opt.Port == PortHTTPS {
		tlsCfg, err := buildTLSConfig(opt.TLSSkipVerify, opt.TLSCAFile, opt.TLSPfxFile, opt.TLSPfxPassword)
		if err != nil {
			return nil, fmt.Errorf("tls: %w", err)
		}
		opts.TLS = tlsCfg
	}

	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("clickhouse open: %w", err)
	}

	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("clickhouse ping: %w", err)
	}

	return &nativeClient{conn: conn, useHTTP: useHTTP, db: opt.Database, table: opt.Table}, nil
}

// NewDriverConn создаёт прямое соединение driver.Conn для batch-вставок.
// HTTP-протокол используется если: порт 8123/8443 ИЛИ secure=true на нестандартном порту (не 9000/9440).
// MaxOpenConns настроен под параллельную вставку (workers * blocks).
func NewDriverConn(ctx context.Context, opt ConnectOptions) (driver.Conn, error) {
	if opt.Port == 0 {
		opt.Port = 9000
	}
	addr := fmt.Sprintf("%s:%d", opt.Host, opt.Port)

	nativePort := opt.Port == PortNative || opt.Port == PortNativeTLS
	useHTTP := opt.Port == PortHTTP || opt.Port == PortHTTPS || (opt.Secure && !nativePort)
	maxOpen := 20
	if useHTTP {
		maxOpen = 10 // HTTP не поддерживает мультиплексирование запросов на уровне протокола
	}

	opts := &clickhouse.Options{
		Addr: []string{addr},
		Auth: clickhouse.Auth{
			Database: opt.Database,
			Username: opt.User,
			Password: opt.Password,
		},
		DialTimeout:     10 * time.Second,
		MaxOpenConns:    maxOpen,
		MaxIdleConns:    5,
		ConnMaxLifetime: time.Hour,
	}

	if useHTTP {
		opts.Protocol = clickhouse.HTTP
		// session_id намеренно не задаётся: несколько воркеров делают PrepareBatch конкурентно,
		// а HTTP-сессия ClickHouse эксклюзивна (SESSION_IS_LOCKED при конкурентном использовании).
		// Для batch-вставок сессионное состояние не нужно — каждый батч независим.
	}

	if opt.Secure || opt.Port == PortHTTPS {
		tlsCfg, err := buildTLSConfig(opt.TLSSkipVerify, opt.TLSCAFile, opt.TLSPfxFile, opt.TLSPfxPassword)
		if err != nil {
			return nil, fmt.Errorf("tls: %w", err)
		}
		opts.TLS = tlsCfg
	}

	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("clickhouse open: %w", err)
	}

	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("clickhouse ping: %w", err)
	}

	return conn, nil
}

// buildTLSConfig собирает tls.Config: CA для проверки сервера, опционально клиентский сертификат из PFX/P12.
func buildTLSConfig(skipVerify *bool, caFile, pfxFile, pfxPassword string) (*tls.Config, error) {
	insecure := skipVerify == nil || *skipVerify
	cfg := &tls.Config{InsecureSkipVerify: insecure, MinVersion: tls.VersionTLS12} //nolint:gosec
	if caFile != "" {
		pemData, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read ca file: %w", err)
		}
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(pemData)
		cfg.RootCAs = pool
		cfg.InsecureSkipVerify = false
	}
	if pfxFile != "" {
		pfxData, err := os.ReadFile(pfxFile)
		if err != nil {
			return nil, fmt.Errorf("read pfx file: %w", err)
		}
		cert, err := loadPFXAsTLSCert(pfxData, pfxPassword)
		if err != nil {
			return nil, fmt.Errorf("decode pfx: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

// loadPFXAsTLSCert загружает клиентский сертификат из PFX/P12.
func loadPFXAsTLSCert(pfxData []byte, password string) (tls.Certificate, error) {
	blocks, err := pkcs12.ToPEM(pfxData, password)
	if err != nil {
		return tls.Certificate{}, err
	}
	var pemData []byte
	for _, b := range blocks {
		pemData = append(pemData, pem.EncodeToMemory(b)...)
	}
	return tls.X509KeyPair(pemData, pemData)
}

// Ping проверяет соединение.
func (c *nativeClient) Ping(ctx context.Context) error {
	return c.conn.Ping(ctx)
}

// Query выполняет запрос и возвращает число строк результата, read_rows и read_bytes.
func (c *nativeClient) Query(ctx context.Context, query string) (rows int, readRows, readBytes uint64, stats *QueryStats, err error) {
	queryID := generateQueryID()
	var progressMu sync.Mutex
	progressRows := uint64(0)
	progressBytes := uint64(0)

	ctx = clickhouse.Context(ctx,
		clickhouse.WithQueryID(queryID),
		clickhouse.WithProgress(func(p *clickhouse.Progress) {
			progressMu.Lock()
			progressRows += p.Rows
			progressBytes += p.Bytes
			progressMu.Unlock()
		}))

	rowIter, err := c.conn.Query(ctx, query)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	defer func() { _ = rowIter.Close() }()

	for rowIter.Next() {
		rows++
	}
	if err = rowIter.Err(); err != nil {
		return rows, 0, 0, nil, err
	}

	progressMu.Lock()
	readRows = progressRows
	readBytes = progressBytes
	progressMu.Unlock()

	if c.useHTTP && readRows == 0 && readBytes == 0 {
		_ = rowIter.Close()
		stats, _ = c.queryLogStats(ctx, queryID)
		if stats != nil {
			readRows = stats.ReadRows
			readBytes = stats.ReadBytes
		}
	}
	if stats == nil {
		stats = &QueryStats{}
	}
	stats.QueryID = queryID

	return rows, readRows, readBytes, stats, nil
}

func generateQueryID() string {
	return "ct-" + hex.EncodeToString(mustRand(16))
}

func mustRand(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return []byte(fmt.Sprintf("%d", time.Now().UnixNano()))
	}
	return b
}

// queryLogStats возвращает метрики из query_log.
func (c *nativeClient) queryLogStats(ctx context.Context, queryID string) (*QueryStats, error) {
	bg, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var lastErr error
	qSelect := "SELECT read_rows, read_bytes, memory_usage, arrayStringConcat(partitions, '\\t') AS parts FROM system.query_log WHERE query_id = '%s' AND type = 2 LIMIT 1"

	tryRow := func(q string) (r, b, mem uint64, partsStr string, ok bool) {
		rowIter, qErr := c.conn.Query(bg, q)
		if qErr != nil {
			lastErr = qErr
			return 0, 0, 0, "", false
		}
		defer func() { _ = rowIter.Close() }()
		if !rowIter.Next() {
			lastErr = nil
			return 0, 0, 0, "", false
		}
		var parts string
		if qErr = rowIter.Scan(&r, &b, &mem, &parts); qErr != nil {
			lastErr = qErr
			return 0, 0, 0, "", false
		}
		lastErr = nil
		return r, b, mem, parts, true
	}

	_ = c.conn.Exec(bg, "SYSTEM FLUSH LOGS")

	qLocal := fmt.Sprintf(qSelect, queryID)
	for _, d := range []time.Duration{0, 50 * time.Millisecond, 150 * time.Millisecond} {
		if d > 0 {
			time.Sleep(d)
		}
		if r, b, mem, partsStr, ok := tryRow(qLocal); ok {
			return c.buildStats(r, b, mem, partsStr), nil
		}
	}

	for _, clusterName := range []string{"default", "cluster"} {
		q := fmt.Sprintf("SELECT read_rows, read_bytes, memory_usage, arrayStringConcat(partitions, '\\t') AS parts FROM clusterAllReplicas('%s', system.query_log) WHERE query_id = '%s' AND type = 2 LIMIT 1 SETTINGS skip_unavailable_shards = 1", clusterName, queryID)
		if r, b, mem, partsStr, ok := tryRow(q); ok {
			return c.buildStats(r, b, mem, partsStr), nil
		}
	}

	if lastErr != nil {
		log.Printf("[chclient] HTTP: запрос к query_log: %v", lastErr)
	}
	return nil, nil
}

func (c *nativeClient) buildStats(readRows, readBytes, memoryUsage uint64, partitionsConcat string) *QueryStats {
	stats := &QueryStats{ReadRows: readRows, ReadBytes: readBytes, MemoryUsage: memoryUsage}
	if partitionsConcat != "" {
		stats.Partitions = strings.Split(partitionsConcat, "\t")
	}
	if c.table == "" || c.db == "" || len(stats.Partitions) == 0 {
		return stats
	}
	partitionIDs := make([]string, 0, len(stats.Partitions))
	seen := make(map[string]struct{})
	for _, p := range stats.Partitions {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		pid := p
		if idx := strings.LastIndex(p, "."); idx >= 0 && idx < len(p)-1 {
			pid = p[idx+1:]
		}
		if pid == "" {
			continue
		}
		if _, exists := seen[pid]; exists {
			continue
		}
		seen[pid] = struct{}{}
		partitionIDs = append(partitionIDs, "'"+strings.ReplaceAll(pid, "'", "''")+"'")
	}
	if len(partitionIDs) == 0 {
		return stats
	}
	qParts := fmt.Sprintf("SELECT partition, sum(rows) AS r, sum(bytes_on_disk) AS b FROM system.parts WHERE database = '%s' AND table = '%s' AND partition_id IN (%s) AND active GROUP BY partition ORDER BY partition",
		strings.ReplaceAll(c.db, "'", "''"), strings.ReplaceAll(c.table, "'", "''"), strings.Join(partitionIDs, ","))
	rowIter, err := c.conn.Query(context.Background(), qParts)
	if err != nil {
		return stats
	}
	defer func() { _ = rowIter.Close() }()
	for rowIter.Next() {
		var part string
		var r, b uint64
		if rowIter.Scan(&part, &r, &b) != nil {
			continue
		}
		stats.PartitionDetails = append(stats.PartitionDetails, PartitionInfo{Partition: part, Rows: r, Bytes: b})
	}
	return stats
}

// Explain выполняет EXPLAIN indexes=1 для запроса.
func (c *nativeClient) Explain(ctx context.Context, query string) (string, error) {
	explainQuery := "EXPLAIN indexes=1 " + query
	rowIter, err := c.conn.Query(ctx, explainQuery)
	if err != nil {
		return "", err
	}
	defer func() { _ = rowIter.Close() }()

	cols := rowIter.Columns()
	dest := make([]any, len(cols))
	for i := range dest {
		var s string
		dest[i] = &s
	}

	var sb strings.Builder
	for rowIter.Next() {
		if err := rowIter.Scan(dest...); err != nil {
			continue
		}
		for i, d := range dest {
			if i > 0 {
				sb.WriteString("\t")
			}
			if p, ok := d.(*string); ok && p != nil {
				sb.WriteString(*p)
			}
		}
		sb.WriteString("\n")
	}
	if err = rowIter.Err(); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// Close закрывает соединение.
func (c *nativeClient) Close() error {
	return c.conn.Close()
}

// GranulesRegex — паттерн для строк вида "Granules: 123/456".
var GranulesRegex = regexp.MustCompile(`Granules:\s*(\d+)/(\d+)`)

// ProjectionUsed возвращает true, если в выводе EXPLAIN встречается упоминание проекции.
func ProjectionUsed(explainText string) bool {
	return strings.Contains(strings.ToLower(explainText), "projection")
}

// ExtractGranules извлекает минимальное число гранул из вывода EXPLAIN.
func ExtractGranules(explainText string) int {
	matches := GranulesRegex.FindAllStringSubmatch(explainText, -1)
	if len(matches) == 0 {
		return 0
	}
	minVal := 0
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		var x int
		if _, err := fmt.Sscanf(m[1], "%d", &x); err == nil {
			if minVal == 0 || x < minVal {
				minVal = x
			}
		}
	}
	return minVal
}
