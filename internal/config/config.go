// Package config — загрузка и валидация конфига config.yaml.
package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config — корневая структура конфигурационного файла.
type Config struct {
	ClickHouse CHConfig  `yaml:"clickhouse"`
	Defaults   Defaults  `yaml:"defaults"`
	Blocks     []Block   `yaml:"blocks"`
}

// CHConfig — параметры подключения к ClickHouse.
type CHConfig struct {
	Host           string `yaml:"host"`
	Port           int    `yaml:"port"`
	Database       string `yaml:"database"`
	User           string `yaml:"user"`
	Password       string `yaml:"password"`
	Table          string `yaml:"table"`
	Secure         bool   `yaml:"secure"`
	TLSSkipVerify  bool   `yaml:"tls_skip_verify"`
	TLSCAFile      string `yaml:"tls_ca_file"`
	TLSPfxFile     string `yaml:"tls_pfx_file"`
	TLSPfxPassword string `yaml:"tls_pfx_password"`
}

// Defaults — значения по умолчанию для всех блоков.
type Defaults struct {
	BatchSize int `yaml:"batch_size"`
	Workers   int `yaml:"workers"`
}

// Block — описание одного набора данных для конкретного projectCode.
// Fields может содержать строковые значения (с плейсхолдерами) и вложенные карты для Map-колонок.
type Block struct {
	ProjectCode string                 `yaml:"project_code"`
	Count       int                    `yaml:"count"`
	BatchSize   int                    `yaml:"batch_size"` // переопределяет defaults.batch_size
	Fields      map[string]interface{} `yaml:"fields"`
}

// Load читает YAML-конфиг из файла, применяет defaults и валидирует.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	// Defaults
	if cfg.Defaults.BatchSize <= 0 {
		cfg.Defaults.BatchSize = 1000
	}
	if cfg.Defaults.Workers <= 0 {
		cfg.Defaults.Workers = 4
	}
	if cfg.ClickHouse.Port == 0 {
		cfg.ClickHouse.Port = 9000
	}
	if cfg.ClickHouse.Database == "" {
		cfg.ClickHouse.Database = "default"
	}
	if cfg.ClickHouse.Table == "" {
		cfg.ClickHouse.Table = "app_logs_v16"
	}

	for i := range cfg.Blocks {
		if cfg.Blocks[i].BatchSize <= 0 {
			cfg.Blocks[i].BatchSize = cfg.Defaults.BatchSize
		}
		if cfg.Blocks[i].Count <= 0 {
			return nil, fmt.Errorf("block[%d] (%s): count must be > 0", i, cfg.Blocks[i].ProjectCode)
		}
		if cfg.Blocks[i].ProjectCode == "" {
			return nil, fmt.Errorf("block[%d]: project_code is required", i)
		}
	}

	// Validation
	if cfg.ClickHouse.Host == "" {
		return nil, fmt.Errorf("clickhouse.host is required")
	}
	if len(cfg.Blocks) == 0 {
		return nil, fmt.Errorf("at least one block is required")
	}

	return &cfg, nil
}
