//
// Tencent is pleased to support the open source community by making
// trpc-agent-go available.
//
// Copyright (C) 2025 Tencent.  All rights reserved.
//
// trpc-agent-go is licensed under the Apache License Version 2.0.
//

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/baggage"
	oteltrace "go.opentelemetry.io/otel/trace"

	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/openclaw/internal/debugrecorder"
	"trpc.group/trpc-go/trpc-agent-go/openclaw/internal/gateway"
	"trpc.group/trpc-go/trpc-agent-go/openclaw/runtimeprofile"
	langfuseobs "trpc.group/trpc-go/trpc-agent-go/telemetry/langfuse"
)

func TestBuildLangfuseAdminStatus_UsesEnvFallbacks(t *testing.T) {
	t.Setenv(langfuseHostEnv, "127.0.0.1:3000")
	t.Setenv(langfuseInsecureEnv, "true")
	t.Setenv(langfuseInitProjectEnv, "local-dev")

	status := buildLangfuseAdminStatus(runOptions{
		LangfuseEnabled: true,
	})
	require.True(t, status.Enabled)
	require.Equal(t, "http://127.0.0.1:3000", status.UIBaseURL)
	require.Equal(
		t,
		"http://127.0.0.1:3000/project/local-dev/traces/{{trace_id}}",
		status.TraceURLTemplate,
	)
}

func TestMaybeEnableLangfuse_OptionalFailureReturnsStatus(t *testing.T) {
	restore := langfuseStart
	t.Cleanup(func() {
		langfuseStart = restore
	})
	langfuseStart = func(
		context.Context,
		...langfuseobs.Option,
	) (func(context.Context) error, error) {
		return nil, errors.New("boom")
	}

	rt, err := maybeEnableLangfuse(context.Background(), runOptions{
		LangfuseEnabled: true,
	})
	require.NoError(t, err)
	require.NotNil(t, rt)
	require.True(t, rt.adminStatus.Enabled)
	require.False(t, rt.adminStatus.Ready)
	require.Equal(t, "boom", rt.adminStatus.Error)
	// A non-nil resolver is expected even on failure: maybeEnableLangfuse
	// always chains in the debug-recorder resolver so OTel trace IDs keep
	// reaching the debug recorder regardless of Langfuse startup status.
	require.NotNil(t, rt.runOptionResolver)
}

func TestMaybeEnableLangfuse_RequiredFailureReturnsError(t *testing.T) {
	restore := langfuseStart
	t.Cleanup(func() {
		langfuseStart = restore
	})
	langfuseStart = func(
		context.Context,
		...langfuseobs.Option,
	) (func(context.Context) error, error) {
		return nil, errors.New("boom")
	}

	_, err := maybeEnableLangfuse(context.Background(), runOptions{
		LangfuseEnabled:  true,
		LangfuseRequired: true,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "boom")
}

func TestMaybeEnableLangfuse_SuccessBuildsResolver(t *testing.T) {
	restore := langfuseStart
	t.Cleanup(func() {
		langfuseStart = restore
	})
	langfuseStart = func(
		context.Context,
		...langfuseobs.Option,
	) (func(context.Context) error, error) {
		return func(context.Context) error { return nil }, nil
	}

	rt, err := maybeEnableLangfuse(context.Background(), runOptions{
		AppName:         "openclaw",
		LangfuseEnabled: true,
	})
	require.NoError(t, err)
	require.NotNil(t, rt)
	require.True(t, rt.adminStatus.Enabled)
	require.True(t, rt.adminStatus.Ready)
	require.NotNil(t, rt.runOptionResolver)
	require.NotNil(t, rt.shutdown)
}

func TestMaybeEnableLangfuse_DisabledReturnsStatusOnly(t *testing.T) {
	t.Parallel()

	rt, err := maybeEnableLangfuse(context.Background(), runOptions{
		LangfuseEnabled: false,
	})
	require.NoError(t, err)
	require.NotNil(t, rt)
	require.False(t, rt.adminStatus.Enabled)
	require.False(t, rt.adminStatus.Ready)
	// Langfuse disabled still yields a non-nil resolver: it is the
	// debug-recorder resolver used for trace-ID propagation.
	require.NotNil(t, rt.runOptionResolver)
	require.Nil(t, rt.shutdown)
}

func TestResolvedLangfuseUIBaseURL(t *testing.T) {
	t.Run("uses configured base url", func(t *testing.T) {
		t.Setenv(langfuseHostEnv, "")

		got := resolvedLangfuseUIBaseURL(runOptions{
			LangfuseUIBaseURL: " http://127.0.0.1:3000/ ",
		})
		require.Equal(t, "http://127.0.0.1:3000", got)
	})

	t.Run("defaults to https", func(t *testing.T) {
		t.Setenv(langfuseHostEnv, "langfuse.example.com")
		t.Setenv(langfuseInsecureEnv, "")

		got := resolvedLangfuseUIBaseURL(runOptions{})
		require.Equal(t, "https://langfuse.example.com", got)
	})

	t.Run("keeps explicit scheme", func(t *testing.T) {
		t.Setenv(langfuseHostEnv, "https://langfuse.example.com/")

		got := resolvedLangfuseUIBaseURL(runOptions{})
		require.Equal(t, "https://langfuse.example.com", got)
	})

	t.Run("empty without host", func(t *testing.T) {
		t.Setenv(langfuseHostEnv, "")

		got := resolvedLangfuseUIBaseURL(runOptions{})
		require.Empty(t, got)
	})
}

func TestResolvedLangfuseTraceURLTemplate(t *testing.T) {
	t.Run("uses configured template", func(t *testing.T) {
		got := resolvedLangfuseTraceURLTemplate(
			runOptions{
				LangfuseTraceURLTemplate: " http://ui/traces/{{trace_id}} ",
			},
			"http://ignored",
		)
		require.Equal(t, "http://ui/traces/{{trace_id}}", got)
	})

	t.Run("builds from ui base url and project", func(t *testing.T) {
		t.Setenv(langfuseInitProjectEnv, "local-dev")

		got := resolvedLangfuseTraceURLTemplate(
			runOptions{},
			"http://127.0.0.1:3000",
		)
		require.Equal(
			t,
			"http://127.0.0.1:3000/project/local-dev/traces/{{trace_id}}",
			got,
		)
	})

	t.Run("empty without project", func(t *testing.T) {
		t.Setenv(langfuseInitProjectEnv, "")

		got := resolvedLangfuseTraceURLTemplate(
			runOptions{},
			"http://127.0.0.1:3000",
		)
		require.Empty(t, got)
	})
}

func TestBuildLangfuseRunOptionResolver_SetsTraceID(t *testing.T) {
	rec, err := debugrecorder.New(t.TempDir(), "")
	require.NoError(t, err)

	trace, err := rec.Start(debugrecorder.TraceStart{
		Channel:   "wecom",
		SessionID: "s1",
		RequestID: "req-1",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, trace.Close(debugrecorder.TraceEnd{
			Status: "ok",
		}))
	})

	// Trace-ID propagation moved to the debug-recorder resolver, which
	// maybeEnableLangfuse always chains ahead of the Langfuse resolver.
	resolver := chainRunOptionResolvers(
		buildDebugRecorderRunOptionResolver(runOptions{}),
		buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"}),
	)
	ctx, runOpts, err := resolver(context.Background(), gateway.RunOptionInput{
		Inbound: gateway.InboundMessage{
			Channel:   "wecom",
			MessageID: "msg-1",
		},
		UserID:    "u1",
		SessionID: "s1",
		RequestID: "req-1",
		Trace:     trace,
	})
	require.NoError(t, err)

	bag := baggage.FromContext(ctx)
	require.Equal(t, "u1", bag.Member(langfuseUserIDKey).Value())
	require.Equal(
		t,
		"s1",
		bag.Member(langfuseSessionIDKey).Value(),
	)
	require.Equal(
		t,
		"openclaw",
		bag.Member(langfuseMetadataAppName).Value(),
	)
	require.Equal(
		t,
		"wecom",
		bag.Member(langfuseMetadataChannel).Value(),
	)
	require.Equal(
		t,
		"req-1",
		bag.Member(langfuseMetadataRequestID).Value(),
	)
	require.Equal(
		t,
		"msg-1",
		bag.Member(langfuseMetadataMessageID).Value(),
	)
	// The trace name carries the local hostname suffix, so derive the
	// expectation from the production helper instead of hard-coding it.
	expectedTraceName := buildLangfuseTraceName(
		"openclaw",
		gateway.RunOptionInput{
			Inbound: gateway.InboundMessage{
				Channel:   "wecom",
				MessageID: "msg-1",
			},
			UserID:    "u1",
			SessionID: "s1",
			RequestID: "req-1",
		},
		localLangfuseHostname(),
	)
	require.Equal(
		t,
		expectedTraceName,
		bag.Member(langfuseTraceNameKey).Value(),
	)

	opts := &agent.RunOptions{}
	for _, opt := range runOpts {
		opt(opts)
	}
	foundTraceName := false
	for _, attr := range opts.SpanAttributes {
		if string(attr.Key) != langfuseTraceNameKey {
			continue
		}
		require.Equal(t, expectedTraceName, attr.Value.AsString())
		foundTraceName = true
	}
	require.True(t, foundTraceName)
	require.NotEmpty(t, opts.TraceStartedCallbacks)

	traceID, err := oteltrace.TraceIDFromHex(
		"0123456789abcdef0123456789abcdef",
	)
	require.NoError(t, err)
	spanID, err := oteltrace.SpanIDFromHex("0123456789abcdef")
	require.NoError(t, err)
	for _, callback := range opts.TraceStartedCallbacks {
		callback(oteltrace.NewSpanContext(
			oteltrace.SpanContextConfig{
				TraceID:    traceID,
				SpanID:     spanID,
				TraceFlags: oteltrace.FlagsSampled,
			},
		))
	}

	metaPath := filepath.Join(trace.Dir(), "meta.json")
	metaRaw, err := os.ReadFile(metaPath)
	require.NoError(t, err)

	var meta map[string]any
	require.NoError(t, json.Unmarshal(metaRaw, &meta))
	require.Equal(
		t,
		traceID.String(),
		meta["trace_id"],
	)

	refPaths, err := filepath.Glob(
		filepath.Join(
			rec.Dir(),
			"by-session",
			"s1",
			"*",
			"*",
			"trace.json",
		),
	)
	require.NoError(t, err)
	require.Len(t, refPaths, 1)

	refRaw, err := os.ReadFile(refPaths[0])
	require.NoError(t, err)

	var ref map[string]any
	require.NoError(t, json.Unmarshal(refRaw, &ref))
	require.Equal(
		t,
		traceID.String(),
		ref["trace_id"],
	)
}

func TestBuildLangfuseRunOptionResolver_WithoutTraceSkipsCallback(
	t *testing.T,
) {
	t.Parallel()

	resolver := buildLangfuseRunOptionResolver(runOptions{
		AppName: "openclaw",
	})

	ctx, runOpts, err := resolver(context.Background(), gateway.RunOptionInput{
		Inbound: gateway.InboundMessage{
			Channel: "wecom",
		},
		UserID:    "u1",
		SessionID: "s1",
		RequestID: "req-1",
	})
	require.NoError(t, err)

	require.NotNil(t, ctx)

	opts := &agent.RunOptions{}
	for _, opt := range runOpts {
		opt(opts)
	}
	require.Len(t, opts.SpanAttributes, 1)
	require.Empty(t, opts.TraceStartedCallbacks)
}

func TestBuildLangfuseRunOptionResolver_UsesRuntimeProfile(
	t *testing.T,
) {
	t.Parallel()

	resolver := buildLangfuseRunOptionResolver(runOptions{
		AppName: "openclaw",
	})
	ctx := runtimeprofile.WithProfile(
		context.Background(),
		runtimeprofile.Profile{
			ID:      "retail",
			Version: "v2",
			AppName: "retail-app",
		},
	)
	ctx, runOpts, err := resolver(ctx, gateway.RunOptionInput{
		Inbound: gateway.InboundMessage{
			Channel: "wecom",
		},
		UserID:    "u1",
		SessionID: "s1",
		RequestID: "req-1",
	})
	require.NoError(t, err)

	bag := baggage.FromContext(ctx)
	require.Equal(
		t,
		"retail-app",
		bag.Member(langfuseMetadataAppName).Value(),
	)
	require.Equal(t, "retail", bag.Member(
		langfuseMetadataProfileID,
	).Value())
	require.Equal(t, "v2", bag.Member(
		langfuseMetadataProfileVersion,
	).Value())
	// The trace name carries a "@hostname" suffix when the local hostname is
	// resolvable (see buildLangfuseRunOptionResolver), so derive the expected
	// value instead of hard-coding it — otherwise this test fails on any
	// machine whose hostname is non-empty.
	expectedTraceName := buildLangfuseTraceName("retail-app", gateway.RunOptionInput{
		Inbound:   gateway.InboundMessage{Channel: "wecom"},
		UserID:    "u1",
		RequestID: "req-1",
	}, localLangfuseHostname())

	require.Equal(
		t,
		expectedTraceName,
		bag.Member(langfuseTraceNameKey).Value(),
	)

	opts := &agent.RunOptions{}
	for _, opt := range runOpts {
		opt(opts)
	}
	foundTraceName := false
	for _, attr := range opts.SpanAttributes {
		if string(attr.Key) != langfuseTraceNameKey {
			continue
		}
		require.Equal(t, expectedTraceName, attr.Value.AsString())
		foundTraceName = true
	}
	require.True(t, foundTraceName)
}

func TestBuildLangfuseRunOptionResolver_InvalidSpanContext(
	t *testing.T,
) {
	rec, err := debugrecorder.New(t.TempDir(), "")
	require.NoError(t, err)

	trace, err := rec.Start(debugrecorder.TraceStart{
		Channel:   "wecom",
		SessionID: "s1",
		RequestID: "req-1",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, trace.Close(debugrecorder.TraceEnd{
			Status: "ok",
		}))
	})

	// The trace-ID callback lives in the debug-recorder resolver, which
	// maybeEnableLangfuse always chains ahead of the Langfuse resolver. Use the
	// same composition here so the callback under test is actually installed.
	resolver := chainRunOptionResolvers(
		buildDebugRecorderRunOptionResolver(runOptions{}),
		buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"}),
	)
	_, runOpts, err := resolver(context.Background(), gateway.RunOptionInput{
		Inbound: gateway.InboundMessage{
			Channel: "wecom",
		},
		SessionID: "s1",
		RequestID: "req-1",
		Trace:     trace,
	})
	require.NoError(t, err)

	opts := &agent.RunOptions{}
	for _, opt := range runOpts {
		opt(opts)
	}
	require.Len(t, opts.TraceStartedCallbacks, 1)

	opts.TraceStartedCallbacks[0](oteltrace.SpanContext{})

	metaRaw, err := os.ReadFile(filepath.Join(trace.Dir(), "meta.json"))
	require.NoError(t, err)
	require.NotContains(t, string(metaRaw), "\"trace_id\"")
}

func TestBuildLangfuseTraceName_Fallbacks(t *testing.T) {
	t.Parallel()

	require.Equal(
		t,
		"wecom request",
		buildLangfuseTraceName("", gateway.RunOptionInput{
			Inbound:   gateway.InboundMessage{Channel: "wecom"},
			RequestID: "req-1",
		}, ""),
	)
	require.Equal(
		t,
		"wecom request",
		buildLangfuseTraceName("", gateway.RunOptionInput{
			Inbound: gateway.InboundMessage{Channel: "wecom"},
		}, ""),
	)
	require.Equal(
		t,
		"custom-app request",
		buildLangfuseTraceName("custom-app", gateway.RunOptionInput{}, ""),
	)
	require.Equal(
		t,
		"wecom user-abc request",
		buildLangfuseTraceName("", gateway.RunOptionInput{
			Inbound:   gateway.InboundMessage{Channel: "wecom"},
			UserID:    "user-abc",
			RequestID: "req-1",
		}, ""),
	)
	require.Equal(
		t,
		"wecom user-abc request",
		buildLangfuseTraceName("", gateway.RunOptionInput{
			Inbound: gateway.InboundMessage{Channel: "wecom"},
			UserID:  "user-abc",
		}, ""),
	)
	// Hostname is appended when non-empty.
	require.Equal(
		t,
		"wecom user-abc request @tst-liuyue",
		buildLangfuseTraceName("", gateway.RunOptionInput{
			Inbound: gateway.InboundMessage{Channel: "wecom"},
			UserID:  "user-abc",
		}, "tst-liuyue"),
	)
}

func TestSetLangfuseBaggageMember_IgnoresEmptyInput(t *testing.T) {
	t.Parallel()

	bag, err := baggage.New()
	require.NoError(t, err)
	bag = setLangfuseBaggageMember(bag, "", "value")
	require.Empty(t, bag.Members())

	bag = setLangfuseBaggageMember(bag, "langfuse.user.id", "")
	require.Empty(t, bag.Members())
}

// TestBuildLangfuseRunOptionResolver_AppendsAgentName verifies FR-1/FR-2: when a
// resolved runtime profile carries a readable agent name, the Langfuse trace
// name is decorated with it and the agent identity is surfaced in metadata.
func TestBuildLangfuseRunOptionResolver_AppendsAgentName(t *testing.T) {
	resolver := buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"})

	ctx := runtimeprofile.WithProfile(context.Background(), runtimeprofile.Profile{
		AgentName: "AIZJ",
	})
	ctx, runOpts, err := resolver(ctx, gateway.RunOptionInput{
		Inbound:   gateway.InboundMessage{Channel: "wecom", MessageID: "msg-1"},
		UserID:    "u1",
		RequestID: "req-1",
	})
	require.NoError(t, err)

	bag := baggage.FromContext(ctx)
	expectedTraceName := buildLangfuseTraceName(
		"openclaw",
		gateway.RunOptionInput{
			Inbound: gateway.InboundMessage{
				Channel:   "wecom",
				MessageID: "msg-1",
			},
			UserID:    "u1",
			RequestID: "req-1",
		},
		localLangfuseHostname(),
	) + " [AIZJ]"
	require.Equal(
		t,
		expectedTraceName,
		bag.Member(langfuseTraceNameKey).Value(),
	)
	require.Equal(
		t,
		"AIZJ",
		bag.Member(langfuseMetadataAgentName).Value(),
	)
	// trace name is also applied as a span attribute
	require.NotEmpty(t, runOpts)
}

// TestBuildLangfuseRunOptionResolver_NoAgentNameKeepsPlainTraceName verifies
// backward compatibility: without a resolved profile, the trace name is
// unchanged and agent metadata is empty (not written).
func TestBuildLangfuseRunOptionResolver_NoAgentNameKeepsPlainTraceName(t *testing.T) {
	resolver := buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"})

	ctx, _, err := resolver(context.Background(), gateway.RunOptionInput{
		Inbound:   gateway.InboundMessage{Channel: "wecom", MessageID: "msg-1"},
		UserID:    "u1",
		RequestID: "req-1",
	})
	require.NoError(t, err)

	bag := baggage.FromContext(ctx)
	expectedTraceName := buildLangfuseTraceName(
		"openclaw",
		gateway.RunOptionInput{
			Inbound: gateway.InboundMessage{
				Channel:   "wecom",
				MessageID: "msg-1",
			},
			UserID:    "u1",
			RequestID: "req-1",
		},
		localLangfuseHostname(),
	)
	require.Equal(t, expectedTraceName, bag.Member(langfuseTraceNameKey).Value())
	require.Empty(t, bag.Member(langfuseMetadataAgentName).Value())
}

// TestBuildLangfuseRunOptionResolver_PropagatesParentCorrelation verifies
// FR-3/FR-4: parent trace ID / parent session carried in incoming baggage are
// surfaced as subagent_of / parent_trace_id metadata on the sub-agent trace.
func TestBuildLangfuseRunOptionResolver_PropagatesParentCorrelation(t *testing.T) {
	// Simulate a sub-agent run whose context baggage was inherited from the
	// parent (taskrun mergeObservabilityContext forwards baggage, not spans).
	ptID, err := baggage.NewMemberRaw(langfuseParentTraceIDBaggage, "abc123")
	require.NoError(t, err)
	psID, err := baggage.NewMemberRaw(langfuseParentSessionBaggage, "bowei:dm:parent-1")
	require.NoError(t, err)
	bag, err := baggage.New(ptID, psID)
	require.NoError(t, err)
	ctx := baggage.ContextWithBaggage(context.Background(), bag)

	resolver := buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"})
	ctx, _, err = resolver(ctx, gateway.RunOptionInput{
		Inbound:   gateway.InboundMessage{Channel: "wecom", MessageID: "msg-1"},
		UserID:    "u1",
		RequestID: "req-1",
	})
	require.NoError(t, err)

	out := baggage.FromContext(ctx)
	require.Equal(
		t,
		"abc123",
		out.Member(langfuseMetadataParentTraceID).Value(),
	)
	require.Equal(
		t,
		"bowei:dm:parent-1",
		out.Member(langfuseMetadataSubagentOf).Value(),
	)
}

// TestBuildLangfuseRunOptionResolver_ParentConversationNoSubagentMarkers verifies
// FR-4: a normal parent-conversation run (no inherited parent baggage) must not
// carry subagent_of / parent_trace_id metadata.
func TestBuildLangfuseRunOptionResolver_ParentConversationNoSubagentMarkers(t *testing.T) {
	resolver := buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"})
	ctx, _, err := resolver(context.Background(), gateway.RunOptionInput{
		Inbound:   gateway.InboundMessage{Channel: "wecom", MessageID: "msg-1"},
		UserID:    "u1",
		RequestID: "req-1",
	})
	require.NoError(t, err)

	bag := baggage.FromContext(ctx)
	require.Empty(t, bag.Member(langfuseMetadataParentTraceID).Value())
	require.Empty(t, bag.Member(langfuseMetadataSubagentOf).Value())
}

func TestNormalizeLangfuseEnvironment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "whitespace", in: "   ", want: ""},
		// Windows computer names are typically uppercase with dashes.
		{name: "uppercase windows host", in: "DESKTOP-ABC123", want: "desktop-abc123"},
		{name: "lowercase host", in: "my-pc-01", want: "my-pc-01"},
		// Dots/spaces (netbios vs fqdn) must map to '-'.
		{name: "fqdn dots", in: "WorkStation01.example.com", want: "workstation01-example-com"},
		{name: "leading/trailing invalid trimmed", in: ".my-pc.", want: "my-pc"},
		// Reserved "langfuse" prefix must be avoided.
		{name: "reserved langfuse prefix", in: "langfuse-host", want: "host-langfuse-host"},
		// Over 40 chars is truncated.
		{name: "over 40 chars truncated", in: strings.Repeat("a", 50), want: strings.Repeat("a", 40)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, normalizeLangfuseEnvironment(tt.in))
		})
	}
}

// TestBuildLangfuseRunOptionResolver_SetsEnvironment verifies that the Langfuse
// environment baggage member is populated. When LANGFUSE_ENVIRONMENT is unset it
// falls back to the local host name (normalized); when set it uses that value.
func TestBuildLangfuseRunOptionResolver_SetsEnvironment(t *testing.T) {
	t.Setenv("LANGFUSE_ENVIRONMENT", "")
	host, err := os.Hostname()
	require.NoError(t, err)

	resolver := buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"})
	ctx, _, err := resolver(context.Background(), gateway.RunOptionInput{
		Inbound:   gateway.InboundMessage{Channel: "wecom", MessageID: "msg-1"},
		UserID:    "u1",
		RequestID: "req-1",
	})
	require.NoError(t, err)
	bag := baggage.FromContext(ctx)
	want := normalizeLangfuseEnvironment(host)
	require.NotEmpty(t, want)
	require.Equal(t, want, bag.Member(langfuseEnvironmentKey).Value())

	// Explicit override wins over host name.
	t.Setenv("LANGFUSE_ENVIRONMENT", "Site-B-9")
	resolver2 := buildLangfuseRunOptionResolver(runOptions{AppName: "openclaw"})
	ctx2, _, err := resolver2(context.Background(), gateway.RunOptionInput{
		Inbound: gateway.InboundMessage{Channel: "wecom", MessageID: "msg-1"},
	})
	require.NoError(t, err)
	require.Equal(
		t,
		"site-b-9",
		baggage.FromContext(ctx2).Member(langfuseEnvironmentKey).Value(),
	)
}
