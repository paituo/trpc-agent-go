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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"trpc.group/trpc-go/trpc-agent-go/codeexecutor"
	itelemetry "trpc.group/trpc-go/trpc-agent-go/internal/telemetry"
	semconvtrace "trpc.group/trpc-go/trpc-agent-go/telemetry/semconv/trace"
)

// recordSpans runs fn and returns every span that reached the exporter.
func recordSpans(t *testing.T, fn func(tp *sdktrace.TracerProvider)) []sdktrace.ReadOnlySpan {
	t.Helper()
	exp := &recordingExporter{}
	sp := newSpanProcessor(exp)
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sp))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	fn(tp)
	require.NoError(t, tp.ForceFlush(context.Background()))
	return exp.snapshot()
}

func TestSpanProcessor_DropsSuccessfulWorkspaceSpans(t *testing.T) {
	spans := recordSpans(t, func(tp *sdktrace.TracerProvider) {
		tr := tp.Tracer("test")
		_, span := tr.Start(context.Background(), codeexecutor.SpanWorkspaceRun)
		span.SetAttributes(attribute.Int(codeexecutor.AttrExitCode, 0))
		span.End()

		_, collect := tr.Start(context.Background(), codeexecutor.SpanWorkspaceCollect)
		collect.End()

		_, tool := tr.Start(context.Background(), itelemetry.NewExecuteToolSpanName("workspace_exec"))
		tool.End()
	})

	require.Len(t, spans, 1)
	assert.Equal(t, itelemetry.NewExecuteToolSpanName("workspace_exec"), spans[0].Name())
}

func TestSpanProcessor_KeepsFailedWorkspaceSpans(t *testing.T) {
	spans := recordSpans(t, func(tp *sdktrace.TracerProvider) {
		tr := tp.Tracer("test")
		_, span := tr.Start(context.Background(), codeexecutor.SpanWorkspaceRun)
		span.SetStatus(codes.Error, "exit status 1")
		span.End()
	})

	require.Len(t, spans, 1)
	assert.Equal(t, codeexecutor.SpanWorkspaceRun, spans[0].Name())
}

func TestSpanProcessor_DropsSuccessfulEmbeddingSpans(t *testing.T) {
	spans := recordSpans(t, func(tp *sdktrace.TracerProvider) {
		tr := tp.Tracer("test")
		_, span := tr.Start(context.Background(), "embeddings bge-m3")
		span.SetAttributes(
			attribute.String(semconvtrace.KeyGenAIOperationName, itelemetry.OperationEmbeddings),
			attribute.Int64(semconvtrace.KeyGenAIUsageInputTokens, 276),
		)
		span.End()
	})

	assert.Empty(t, spans)
}

func TestSpanProcessor_KeepsFailedEmbeddingSpans(t *testing.T) {
	spans := recordSpans(t, func(tp *sdktrace.TracerProvider) {
		tr := tp.Tracer("test")
		_, span := tr.Start(context.Background(), "embeddings bge-m3")
		span.SetAttributes(attribute.String(semconvtrace.KeyGenAIOperationName, itelemetry.OperationEmbeddings))
		span.SetStatus(codes.Error, "404")
		span.End()
	})

	require.Len(t, spans, 1)
}

func TestSpanProcessor_KeepsNoiseWhenOptedOut(t *testing.T) {
	t.Setenv(keepSuccessNoiseSpansEnv, "1")

	spans := recordSpans(t, func(tp *sdktrace.TracerProvider) {
		tr := tp.Tracer("test")
		_, span := tr.Start(context.Background(), codeexecutor.SpanWorkspaceRun)
		span.End()

		_, emb := tr.Start(context.Background(), "embeddings bge-m3")
		emb.SetAttributes(attribute.String(semconvtrace.KeyGenAIOperationName, itelemetry.OperationEmbeddings))
		emb.End()
	})

	assert.Len(t, spans, 2)
}
