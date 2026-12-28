package config

import (
	"path/filepath"
	"testing"
)

func TestDefaultAndLoadMissing(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "does-not-exist.json"))
	if err != nil {
		t.Fatalf("Load missing config: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:1080" {
		t.Fatalf("unexpected listen addr: %s", cfg.ListenAddr)
	}
	if cfg.Strategy != StrategyLowestPing {
		t.Fatalf("unexpected default strategy: %s", cfg.Strategy)
	}
	if cfg.AutoFetchIntervalMin != 360 {
		t.Fatalf("expected 360 min (6h) default auto_fetch_interval_min, got %d", cfg.AutoFetchIntervalMin)
	}
	if len(cfg.WebSources) == 0 {
		t.Fatal("expected default web_sources to be populated")
	}
}

func TestSaveLoadAndValidate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Default()
	cfg.Strategy = StrategyTopNWeighted
	cfg.TopN = 5
	cfg.CheckIntervalSec = 15

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Strategy != StrategyTopNWeighted || loaded.TopN != 5 || loaded.CheckIntervalSec != 15 {
		t.Fatalf("loaded mismatch: %+v", loaded)
	}

	bad := Default()
	bad.Strategy = "invalid"
	if err := bad.NormalizeAndValidate(); err == nil {
		t.Fatal("expected error for invalid strategy")
	}
}
