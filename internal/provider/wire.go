// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package provider

import (
	"context"
	"errors"

	"github.com/hashicorp/go-plugin"
	"github.com/hashicorp/hcl/v2"
	"google.golang.org/grpc"

	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
	"github.com/opentofa/opentofa/internal/provider/tfplugin6"
)

// calls are those of the version 5 of the protocol that tofa makes.
type calls interface {
	PrepareProviderConfig(context.Context, *tfplugin5.PrepareProviderConfig_Request, ...grpc.CallOption) (*tfplugin5.PrepareProviderConfig_Response, error)
	Configure(context.Context, *tfplugin5.Configure_Request, ...grpc.CallOption) (*tfplugin5.Configure_Response, error)
	ValidateResourceTypeConfig(context.Context, *tfplugin5.ValidateResourceTypeConfig_Request, ...grpc.CallOption) (*tfplugin5.ValidateResourceTypeConfig_Response, error)
	UpgradeResourceState(context.Context, *tfplugin5.UpgradeResourceState_Request, ...grpc.CallOption) (*tfplugin5.UpgradeResourceState_Response, error)
	ReadResource(context.Context, *tfplugin5.ReadResource_Request, ...grpc.CallOption) (*tfplugin5.ReadResource_Response, error)
	PlanResourceChange(context.Context, *tfplugin5.PlanResourceChange_Request, ...grpc.CallOption) (*tfplugin5.PlanResourceChange_Response, error)
	ApplyResourceChange(context.Context, *tfplugin5.ApplyResourceChange_Request, ...grpc.CallOption) (*tfplugin5.ApplyResourceChange_Response, error)
	ValidateDataSourceConfig(context.Context, *tfplugin5.ValidateDataSourceConfig_Request, ...grpc.CallOption) (*tfplugin5.ValidateDataSourceConfig_Response, error)
	ReadDataSource(context.Context, *tfplugin5.ReadDataSource_Request, ...grpc.CallOption) (*tfplugin5.ReadDataSource_Response, error)
	ImportResourceState(context.Context, *tfplugin5.ImportResourceState_Request, ...grpc.CallOption) (*tfplugin5.ImportResourceState_Response, error)
}

// wire is a connection to a provider, in one version of the protocol.
type wire interface {
	calls
	// schemas returns those of the provider, of its resources and of its data
	// sources.
	schemas(context.Context) (config *Schema, resources, data map[string]*Schema, diags hcl.Diagnostics, err error)
}

// service gives the client of a connection to a provider.
type service struct {
	plugin.NetRPCUnsupportedPlugin
	client func(*grpc.ClientConn) wire
}

// services are the versions of the protocol that tofa speaks: a provider that
// has several uses the newest one.
var services = map[int]plugin.PluginSet{
	5: {pluginName: service{client: func(connection *grpc.ClientConn) wire {
		client := tfplugin5.NewProviderClient(connection)
		return wire5{calls: client, client: client}
	}}},
	6: {pluginName: service{client: func(connection *grpc.ClientConn) wire { return wire6{connection} }}},
}

func (service) GRPCServer(*plugin.GRPCBroker, *grpc.Server) error {
	return errors.New("this program is not a provider")
}

func (s service) GRPCClient(_ context.Context, _ *plugin.GRPCBroker, connection *grpc.ClientConn) (any, error) {
	return s.client(connection), nil
}

type wire5 struct {
	calls
	client tfplugin5.ProviderClient
}

func (w wire5) schemas(ctx context.Context) (config *Schema, resources, data map[string]*Schema, diags hcl.Diagnostics, err error) {
	response, err := w.client.GetSchema(ctx, &tfplugin5.GetProviderSchema_Request{})
	if err != nil {
		return nil, nil, nil, nil, failure(err)
	}
	return readSchemas(readSchema5, response.Diagnostics, response.Provider, response.ResourceSchemas, response.DataSourceSchemas)
}

// wire6 speaks the version 6. Its calls have other names, but what tofa sends
// and reads has the same form as in the version 5: a test checks it. Only the
// schemas differ.
type wire6 struct{ connection *grpc.ClientConn }

func (w wire6) schemas(ctx context.Context) (config *Schema, resources, data map[string]*Schema, diags hcl.Diagnostics, err error) {
	response, err := tfplugin6.NewProviderClient(w.connection).GetProviderSchema(ctx, &tfplugin6.GetProviderSchema_Request{})
	if err != nil {
		return nil, nil, nil, nil, failure(err)
	}
	var problems []*tfplugin5.Diagnostic
	for _, one := range response.Diagnostics {
		problems = append(problems, &tfplugin5.Diagnostic{Severity: tfplugin5.Diagnostic_Severity(one.Severity), Summary: one.Summary, Detail: one.Detail})
	}
	return readSchemas(readSchema6, problems, response.Provider, response.ResourceSchemas, response.DataSourceSchemas)
}

func invoke[Response any](ctx context.Context, w wire6, method string, request any, options []grpc.CallOption) (*Response, error) {
	response := new(Response)
	if err := w.connection.Invoke(ctx, method, request, response, options...); err != nil {
		return nil, err
	}
	return response, nil
}

func (w wire6) PrepareProviderConfig(ctx context.Context, request *tfplugin5.PrepareProviderConfig_Request, options ...grpc.CallOption) (*tfplugin5.PrepareProviderConfig_Response, error) {
	return invoke[tfplugin5.PrepareProviderConfig_Response](ctx, w, tfplugin6.Provider_ValidateProviderConfig_FullMethodName, request, options)
}

func (w wire6) Configure(ctx context.Context, request *tfplugin5.Configure_Request, options ...grpc.CallOption) (*tfplugin5.Configure_Response, error) {
	return invoke[tfplugin5.Configure_Response](ctx, w, tfplugin6.Provider_ConfigureProvider_FullMethodName, request, options)
}

func (w wire6) ValidateResourceTypeConfig(ctx context.Context, request *tfplugin5.ValidateResourceTypeConfig_Request, options ...grpc.CallOption) (*tfplugin5.ValidateResourceTypeConfig_Response, error) {
	return invoke[tfplugin5.ValidateResourceTypeConfig_Response](ctx, w, tfplugin6.Provider_ValidateResourceConfig_FullMethodName, request, options)
}

func (w wire6) UpgradeResourceState(ctx context.Context, request *tfplugin5.UpgradeResourceState_Request, options ...grpc.CallOption) (*tfplugin5.UpgradeResourceState_Response, error) {
	return invoke[tfplugin5.UpgradeResourceState_Response](ctx, w, tfplugin6.Provider_UpgradeResourceState_FullMethodName, request, options)
}

func (w wire6) ReadResource(ctx context.Context, request *tfplugin5.ReadResource_Request, options ...grpc.CallOption) (*tfplugin5.ReadResource_Response, error) {
	return invoke[tfplugin5.ReadResource_Response](ctx, w, tfplugin6.Provider_ReadResource_FullMethodName, request, options)
}

func (w wire6) PlanResourceChange(ctx context.Context, request *tfplugin5.PlanResourceChange_Request, options ...grpc.CallOption) (*tfplugin5.PlanResourceChange_Response, error) {
	return invoke[tfplugin5.PlanResourceChange_Response](ctx, w, tfplugin6.Provider_PlanResourceChange_FullMethodName, request, options)
}

func (w wire6) ApplyResourceChange(ctx context.Context, request *tfplugin5.ApplyResourceChange_Request, options ...grpc.CallOption) (*tfplugin5.ApplyResourceChange_Response, error) {
	return invoke[tfplugin5.ApplyResourceChange_Response](ctx, w, tfplugin6.Provider_ApplyResourceChange_FullMethodName, request, options)
}

func (w wire6) ValidateDataSourceConfig(ctx context.Context, request *tfplugin5.ValidateDataSourceConfig_Request, options ...grpc.CallOption) (*tfplugin5.ValidateDataSourceConfig_Response, error) {
	return invoke[tfplugin5.ValidateDataSourceConfig_Response](ctx, w, tfplugin6.Provider_ValidateDataResourceConfig_FullMethodName, request, options)
}

func (w wire6) ReadDataSource(ctx context.Context, request *tfplugin5.ReadDataSource_Request, options ...grpc.CallOption) (*tfplugin5.ReadDataSource_Response, error) {
	return invoke[tfplugin5.ReadDataSource_Response](ctx, w, tfplugin6.Provider_ReadDataSource_FullMethodName, request, options)
}

func (w wire6) ImportResourceState(ctx context.Context, request *tfplugin5.ImportResourceState_Request, options ...grpc.CallOption) (*tfplugin5.ImportResourceState_Response, error) {
	return invoke[tfplugin5.ImportResourceState_Response](ctx, w, tfplugin6.Provider_ImportResourceState_FullMethodName, request, options)
}
