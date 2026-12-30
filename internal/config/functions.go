// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import "github.com/zclconf/go-cty/cty/function"

// Functions returns the functions that the expressions can call, to describe them.
func Functions() map[string]function.Function { return functions("", nil) }
