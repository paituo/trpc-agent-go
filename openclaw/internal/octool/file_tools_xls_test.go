//
// Tencent is pleased to support the open source community by making
// trpc-agent-go available.
//
// Copyright (C) 2025 Tencent.  All rights reserved.
//
// trpc-agent-go is licensed under the Apache License Version 2.0.
//

package octool

import (
	"testing"

	legacyxls "github.com/extrame/xls"
	"github.com/stretchr/testify/require"
)

// TestLegacyRowRecoversMissingRowPanic 回归用例：extrame/xls 的
// (*WorkSheet).Row 在返回前解引用 map 查找结果（row.wb = w.wb），
// 零值 WorkSheet（rows map 为空，模拟 BIFF 稀疏空白行未命中）必
// panic。legacyRow 必须 recover 成 nil 返回，而不是击穿 flow。
func TestLegacyRowRecoversMissingRowPanic(t *testing.T) {
	require.NotPanics(t, func() {
		row := legacyRow(&legacyxls.WorkSheet{}, 0)
		require.Nil(t, row)
	})
}
