//
// Tencent is pleased to support the open source community by making
// trpc-agent-go available.
//
// Copyright (C) 2025 Tencent.  All rights reserved.
//
// trpc-agent-go is licensed under the Apache License Version 2.0.
//

package file

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"trpc.group/trpc-go/trpc-agent-go/agent"
	"trpc.group/trpc-go/trpc-agent-go/session"
)

// TestBaseDirFor_FallsBackNoSession ensures baseDirFor returns the static
// container base dir when ctx carries no invocation/session.
func TestBaseDirFor_FallsBackNoSession(t *testing.T) {
	dir := t.TempDir()
	fts := &fileToolSet{baseDir: dir, sessionScopedBaseDir: true}
	require.Equal(t, dir, fts.baseDirFor(context.Background()))
}

// TestSessionBaseDir_SessionScoped ensures a session id produces the
// per-session workspace root <baseDir>/<sanitized session id>, matching the
// local workspace runtime layout.
func TestBaseDirFor_SessionScoped(t *testing.T) {
	dir := t.TempDir()
	fts := &fileToolSet{baseDir: dir, sessionScopedBaseDir: true}
	inv := agent.NewInvocation(
		agent.WithInvocationSession(&session.Session{ID: "sess-abc"}),
	)
	ctx := agent.NewInvocationContext(context.Background(), inv)
	require.Equal(t, filepath.Join(dir, "sess-abc"), fts.baseDirFor(ctx))
}

// TestSessionBaseDir_SanitizesID ensures unusual session id characters are
// cleaned identically to codeexecutor/local/workspace_runtime.go so fs tools
// and skill_run / workspace_exec share the same per-session directory.
func TestBaseDirFor_SanitizesID(t *testing.T) {
	dir := t.TempDir()
	fts := &fileToolSet{baseDir: dir, sessionScopedBaseDir: true}
	inv := agent.NewInvocation(
		agent.WithInvocationSession(&session.Session{ID: "a:b/c d"}),
	)
	ctx := agent.NewInvocationContext(context.Background(), inv)
	require.Equal(t, "a_b_c_d", sanitizeWorkspaceID("a:b/c d"))
	require.Equal(t, filepath.Join(dir, "a_b_c_d"), fts.baseDirFor(ctx))
}

// TestResolvePathCtx_SessionScoped ensures relative paths resolve under the
// per-session base dir when the ctx carries a session id.
func TestResolvePathCtx_SessionScoped(t *testing.T) {
	dir := t.TempDir()
	fts := &fileToolSet{baseDir: dir, sessionScopedBaseDir: true}
	inv := agent.NewInvocation(
		agent.WithInvocationSession(&session.Session{ID: "sess-abc"}),
	)
	ctx := agent.NewInvocationContext(context.Background(), inv)
	p, err := fts.resolvePathCtx(ctx, "out/x.txt")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "sess-abc", "out", "x.txt"), p)
}

// TestResolvePathCtx_NoSessionFallsBack ensures ctx without a session still
// resolves against the static container base dir (back-compat).
func TestResolvePathCtx_NoSessionFallsBack(t *testing.T) {
	dir := t.TempDir()
	fts := &fileToolSet{baseDir: dir, sessionScopedBaseDir: true}
	p, err := fts.resolvePathCtx(context.Background(), "out/x.txt")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "out", "x.txt"), p)
}

// TestSessionScopedBaseDir_DefaultOff ensures the option defaults to off so
// existing library users keep the static base directory semantics.
func TestSessionScopedBaseDir_DefaultOff(t *testing.T) {
	dir := t.TempDir()
	ts, err := NewToolSet(WithBaseDir(dir))
	require.NoError(t, err)
	fts, ok := ts.(*fileToolSet)
	require.True(t, ok)
	require.False(t, fts.sessionScopedBaseDir)

	inv := agent.NewInvocation(
		agent.WithInvocationSession(&session.Session{ID: "sess-abc"}),
	)
	ctx := agent.NewInvocationContext(context.Background(), inv)
	require.Equal(t, filepath.Clean(dir), fts.baseDirFor(ctx))
}

// TestSessionScopedBaseDir_OptionEnables ensures the option switches the
// per-session layout on for session-oriented hosts.
func TestSessionScopedBaseDir_OptionEnables(t *testing.T) {
	dir := t.TempDir()
	ts, err := NewToolSet(WithBaseDir(dir), WithSessionScopedBaseDir(true))
	require.NoError(t, err)
	fts, ok := ts.(*fileToolSet)
	require.True(t, ok)

	inv := agent.NewInvocation(
		agent.WithInvocationSession(&session.Session{ID: "sess-abc"}),
	)
	ctx := agent.NewInvocationContext(context.Background(), inv)
	require.Equal(t, filepath.Join(dir, "sess-abc"), fts.baseDirFor(ctx))
}
