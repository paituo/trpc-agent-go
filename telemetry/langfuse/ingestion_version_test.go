//
// Tencent is pleased to support the open source community by making trpc-agent-go available.
//
// Copyright (C) 2025 Tencent.  All rights reserved.
//
// trpc-agent-go is licensed under the Apache License Version 2.0.
//
//

package langfuse

import (
	"os"
	"strings"
	"testing"
)

// TestBuildHeadersIngestionVersion guards the Langfuse v4 ingestion negotiation.
//
// The header is a silent switch: when it is missing, Langfuse v4 still accepts
// the spans but routes them through the staging pipeline, which adds ~15
// minutes of delay without any error. A regression here is therefore invisible
// until someone notices the lag in the UI, so it needs an explicit assertion.
func TestBuildHeadersIngestionVersion(t *testing.T) {
	t.Run("version 4 is sent", func(t *testing.T) {
		h := buildHeaders(&config{publicKey: "pk-lf-x", secretKey: "sk-lf-y", ingestionVersion: "4"})
		if got := h[headerIngestionVersion]; got != "4" {
			t.Fatalf("header %s = %q, want %q", headerIngestionVersion, got, "4")
		}
	})

	t.Run("empty version omits the header", func(t *testing.T) {
		h := buildHeaders(&config{publicKey: "pk-lf-x", secretKey: "sk-lf-y"})
		if v, ok := h[headerIngestionVersion]; ok {
			t.Fatalf("header %s must be absent when ingestionVersion is empty, got %q", headerIngestionVersion, v)
		}
	})

	t.Run("authorization header survives either way", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			version string
		}{
			{name: "unset", version: ""},
			{name: "set", version: "4"},
		} {
			h := buildHeaders(&config{publicKey: "pk-lf-x", secretKey: "sk-lf-y", ingestionVersion: tc.version})
			if got := h["Authorization"]; !strings.HasPrefix(got, "Basic ") || len(got) <= len("Basic ") {
				t.Fatalf("%s: Authorization header malformed: %q", tc.name, got)
			}
		}
	})
}

// unsetenv clears key for the duration of the test and restores it afterwards.
func unsetenv(t *testing.T, key string) {
	t.Helper()
	old, had := os.LookupEnv(key)
	if had {
		t.Cleanup(func() { _ = os.Setenv(key, old) })
	} else {
		t.Cleanup(func() { _ = os.Unsetenv(key) })
	}
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
}

func TestNewConfigFromEnvIngestionVersionDefaultsTo4(t *testing.T) {
	unsetenv(t, "LANGFUSE_INGESTION_VERSION")
	cfg := newConfigFromEnv()
	if cfg.ingestionVersion != "4" {
		t.Fatalf("ingestionVersion = %q, want default %q", cfg.ingestionVersion, "4")
	}
	if got := buildHeaders(cfg)[headerIngestionVersion]; got != "4" {
		t.Fatalf("default config must send header %s = %q, got %q", headerIngestionVersion, "4", got)
	}
}

func TestNewConfigFromEnvIngestionVersionExplicit(t *testing.T) {
	t.Run("explicit value wins over the default", func(t *testing.T) {
		t.Setenv("LANGFUSE_INGESTION_VERSION", "3")
		if got := newConfigFromEnv().ingestionVersion; got != "3" {
			t.Fatalf("ingestionVersion = %q, want %q", got, "3")
		}
	})

	t.Run("empty value disables the header", func(t *testing.T) {
		t.Setenv("LANGFUSE_INGESTION_VERSION", "")
		cfg := newConfigFromEnv()
		if cfg.ingestionVersion != "" {
			t.Fatalf("ingestionVersion = %q, want empty", cfg.ingestionVersion)
		}
		if _, ok := buildHeaders(cfg)[headerIngestionVersion]; ok {
			t.Fatalf("header %s must be absent when disabled explicitly", headerIngestionVersion)
		}
	})
}

func TestWithIngestionVersionOption(t *testing.T) {
	t.Run("sets value", func(t *testing.T) {
		cfg := &config{}
		WithIngestionVersion("4")(cfg)
		if cfg.ingestionVersion != "4" {
			t.Fatalf("ingestionVersion = %q, want %q", cfg.ingestionVersion, "4")
		}
	})

	t.Run("empty value overrides the env default", func(t *testing.T) {
		t.Setenv("LANGFUSE_INGESTION_VERSION", "4")
		cfg := newConfigFromEnv()
		WithIngestionVersion("")(cfg)
		if _, ok := buildHeaders(cfg)[headerIngestionVersion]; ok {
			t.Fatalf("header %s must be absent after WithIngestionVersion(\"\")", headerIngestionVersion)
		}
	})
}
