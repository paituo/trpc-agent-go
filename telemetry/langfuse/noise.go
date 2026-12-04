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

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"trpc.group/trpc-go/trpc-agent-go/codeexecutor"
	itelemetry "trpc.group/trpc-go/trpc-agent-go/internal/telemetry"
	semconvtrace "trpc.group/trpc-go/trpc-agent-go/telemetry/semconv/trace"
)

// keepSuccessNoiseSpansEnv opts out of the success-path noise filter. It exists
// for troubleshooting only: setting it to "1" restores the historic behaviour
// where every workspace lifecycle and embedding span was exported.
const keepSuccessNoiseSpansEnv = "TRPC_LANGFUSE_KEEP_NOISE_SPANS"

// successNoiseSpanNames lists the workspace lifecycle spans that carry no
// signal on the success path. A single workspace_exec call fans out into
// create/stage/run/collect/cleanup children, each finishing in milliseconds,
// which turns the Langfuse tree into noise. Failures are always exported.
var successNoiseSpanNames = map[string]struct{}{
	codeexecutor.SpanWorkspaceCreate:     {},
	codeexecutor.SpanWorkspaceCleanup:    {},
	codeexecutor.SpanWorkspaceStageFiles: {},
	codeexecutor.SpanWorkspaceStageDir:   {},
	codeexecutor.SpanWorkspaceRun:        {},
	codeexecutor.SpanWorkspaceCollect:    {},
	codeexecutor.SpanWorkspaceInline:     {},
}

// isSuccessNoiseSpan reports whether span should be dropped before export.
//
// Only two families are filtered, and both are dropped exclusively when they
// completed successfully:
//   - workspace lifecycle spans (children of workspace_exec)
//   - embedding spans (one per embedding batch during knowledge ingestion)
//
// Anything that reports an error status is kept so that failed exec calls and
// failed embedding calls remain diagnosable.
func isSuccessNoiseSpan(span sdktrace.ReadOnlySpan) bool {
	if span == nil {
		return false
	}
	if os.Getenv(keepSuccessNoiseSpansEnv) == "1" {
		return false
	}
	if span.Status().Code == codes.Error {
		return false
	}
	if _, ok := successNoiseSpanNames[span.Name()]; ok {
		return true
	}
	return spanOperationName(span) == itelemetry.OperationEmbeddings
}

// spanOperationName returns the gen_ai.operation.name attribute of span.
func spanOperationName(span sdktrace.ReadOnlySpan) string {
	for _, kv := range span.Attributes() {
		if string(kv.Key) == semconvtrace.KeyGenAIOperationName {
			return kv.Value.AsString()
		}
	}
	return ""
}
