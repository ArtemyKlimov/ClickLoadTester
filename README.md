# ClickHouse Load Tester

Инструмент нагрузочного тестирования для вставки данных в ClickHouse. Генерирует реалистичные лог-записи по описанию в YAML-конфиге и вставляет их батчами через нативный протокол.

## Требования

- Go 1.21+
- ClickHouse (доступный по нативному порту, по умолчанию `9000` или `8123` для подключения по http или `8443` для https)
- Созданная таблица `logs_db.app_logs_v16` (DDL — `createTable_v16_fix.sql`)

## Сборка

```bash
go build -o clickloadtester.exe ./cmd/clickloadtester/
```

## Запуск

```bash
# Реальная вставка (конфиг по умолчанию)
./clickloadtester.exe -config configs/config.yaml

# Dry-run: показывает сгенерированные строки без вставки в БД
./clickloadtester.exe -config configs/config.yaml -dry-run

# Dry-run с выводом 3 строк на блок
./clickloadtester.exe -config configs/config.yaml -dry-run -dry-run-count 3

# Dry-run с подробным выводом Map-полей
./clickloadtester.exe -config configs/config.yaml -dry-run -verbose

# Переопределить число воркеров
./clickloadtester.exe -config configs/config.yaml -workers 8
```

### Флаги

| Флаг | По умолчанию | Описание |
|---|---|---|
| `-config` | `configs/config.yaml` | Путь к YAML-конфигу |
| `-dry-run` | `false` | Генерировать строки без вставки в ClickHouse |
| `-dry-run-count` | `5` | Строк для вывода на блок в dry-run режиме |
| `-workers` | `0` (из конфига) | Переопределить число воркеров |
| `-verbose` | `false` | Подробный вывод (Map-поля, per-batch прогресс) |

## Конфигурация

Конфиг — YAML-файл с тремя секциями.

### `clickhouse` — параметры подключения

```yaml
clickhouse:
  host: localhost
  port: 9000           # нативный протокол
  database: logs_db
  user: user
  password: password
  table: app_logs_v16
  secure: false        # true — TLS
  tls_skip_verify: false
  tls_ca_file: ""      # путь к CA-сертификату (PEM)
  tls_pfx_file: ""     # путь к клиентскому сертификату (PFX)
  tls_pfx_password: ""
```

### `defaults` — умолчания для всех блоков

```yaml
defaults:
  batch_size: 1000   # строк на один батч
  workers: 4         # параллельных воркеров на блок
```

### `blocks` — наборы данных

Каждый блок описывает один `projectCode`, количество строк и значения полей:

```yaml
blocks:
  - project_code: AXDP
    count: 50000       # сколько строк вставить
    batch_size: 500    # переопределяет defaults.batch_size
    fields:
      localTime: "$(CURRENT_TIMESTAMP)"
      level:     "$(one_of:INFO,ERROR,WARN)"
      text:      "$(random_text_100)"
      mainAttributes:          # Map-колонка
        threadName: "$(num:1to200)"
      intAttributes:           # Map UInt64
        statusCode: "$(one_of:200,400,500)"
```

Один конфиг может содержать несколько блоков — они выполняются параллельно.

## Плейсхолдеры

Плейсхолдеры вида `$(...)` подставляются при генерации каждой строки.

| Плейсхолдер | Пример результата | Описание |
|---|---|---|
| `$(CURRENT_TIMESTAMP)` | `2026-03-22 14:05:00.000000000` | Текущее время с наносекундами |
| `$(CURRENT_TIMESTAMP-1DAY)` | *(вчера)* | Текущее время минус N дней |
| `$(CURRENT_TIMESTAMP-2H)` | *(2 часа назад)* | Текущее время минус N часов |
| `$(CURRENT_TIMESTAMP-30M)` | *(30 минут назад)* | Текущее время минус N минут |
| `$(uuid)` | `550e8400-e29b-41d4-a716-446655440000` | Случайный UUID v4 |
| `$(seq)` | `1`, `2`, `3`, … | Порядковый номер строки в блоке |
| `$(random_ip)` | `192.168.1.42` | Случайный IP-адрес |
| `$(one_of:A,B,C)` | `B` | Случайный выбор из списка |
| `$(num:1to500)` | `247` | Случайное целое в диапазоне [min, max] |
| `$(random_text_N)` | *(N случайных символов)* | Случайная строка длиной N |
| `$(random_text_error_N)` | *(строка с "error", длина N)* | Случайная строка, содержащая подстроку `error` |
| `$(random_text_pod_N)` | *(строка с "pod", длина N)* | Случайная строка, содержащая подстроку `pod` |
| `$(random_hex_N)` | `a3f8c1d2...` | Случайная hex-строка длиной N символов |
| `$(random_word_N)` | `alpha bravo charlie` | N случайных слов из встроенного словаря |

Плейсхолдеры можно встраивать в строки:

```yaml
tslgMdc: '{"requestId":"$(uuid)","userId":"$(num:1000to9999)"}'
podName: "demo-$(seq)-pod"
```


## Проверка результатов

```sql
-- Число вставленных строк по projectCode
SELECT projectCode, count()
FROM logs_db.app_logs_v16
GROUP BY projectCode;

-- Размер таблицы на диске
SELECT
    table,
    formatReadableSize(sum(bytes_on_disk)) AS size,
    sum(rows) AS rows
FROM system.parts
WHERE table = 'app_logs_v16' AND active
GROUP BY table;
```

