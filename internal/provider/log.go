// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"context"
	"path"
	"slices"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/status"

	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
)

// logCalls returns what logs each call to a provider, with details. It has neither
// the values nor the messages of the provider: both can have secrets, as can the ID
// of an object to import.
func logCalls(details []any) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, request, response any, connection *grpc.ClientConn, call grpc.UnaryInvoker, options ...grpc.CallOption) error {
		about := append(slices.Clone(details), "call", path.Base(method))
		if one, ok := request.(interface{ GetTypeName() string }); ok {
			about = append(about, "type", one.GetTypeName())
		}
		logging.Trace("calling a provider", about...)
		start := time.Now()
		err := call(ctx, method, request, response, connection, options...)
		about = append(about, "code", status.Code(err).String())
		if one, ok := response.(interface {
			GetDiagnostics() []*tfplugin5.Diagnostic
		}); ok && err == nil {
			about = append(about, "diagnostics", len(one.GetDiagnostics()))
		}
		logging.Debug("provider called", append(about, logging.Since(start))...)
		return err
	}
}
