// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package providertest

import (
	"context"

	"google.golang.org/protobuf/proto"

	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
	"github.com/opentofa/opentofa/internal/provider/tfplugin6"
)

// server6 is the same provider in the version 6 of the protocol.
type server6 struct {
	tfplugin6.UnimplementedProviderServer
	server *server
}

// convert copies a message to the one of the other version, which has the same
// form.
func convert(from, to proto.Message) error {
	data, err := proto.Marshal(from)
	if err != nil {
		return err
	}
	return proto.Unmarshal(data, to)
}

// answer gives a request to the provider of the version 5.
func answer[Request5, Response5, Response6 proto.Message](ctx context.Context, call func(context.Context, Request5) (Response5, error), request proto.Message, request5 Request5, response6 Response6) (Response6, error) {
	if err := convert(request, request5); err != nil {
		return response6, err
	}
	response, err := call(ctx, request5)
	if err != nil {
		return response6, err
	}
	return response6, convert(response, response6)
}

// GetProviderSchema makes an attribute of each block.
func (s *server6) GetProviderSchema(ctx context.Context, _ *tfplugin6.GetProviderSchema_Request) (*tfplugin6.GetProviderSchema_Response, error) {
	from, err := s.server.GetSchema(ctx, nil)
	if err != nil {
		return nil, err
	}
	block := from.ResourceSchemas[typeName].Block
	nested := block.BlockTypes
	block.BlockTypes = nil
	schemas := &tfplugin6.GetProviderSchema_Response{}
	if err := convert(from, schemas); err != nil {
		return nil, err
	}
	for _, one := range nested {
		inside := &tfplugin6.Schema_Block{}
		if err := convert(one.Block, inside); err != nil {
			return nil, err
		}
		made := schemas.ResourceSchemas[typeName].Block
		made.Attributes = append(made.Attributes, &tfplugin6.Schema_Attribute{
			Name: one.TypeName, Optional: true, NestedType: &tfplugin6.Schema_Object{Attributes: inside.Attributes, Nesting: tfplugin6.Schema_Object_LIST},
		})
	}
	return schemas, nil
}

func (s *server6) ValidateProviderConfig(ctx context.Context, r *tfplugin6.ValidateProviderConfig_Request) (*tfplugin6.ValidateProviderConfig_Response, error) {
	return answer(ctx, s.server.PrepareProviderConfig, r, &tfplugin5.PrepareProviderConfig_Request{}, &tfplugin6.ValidateProviderConfig_Response{})
}

func (s *server6) ConfigureProvider(ctx context.Context, r *tfplugin6.ConfigureProvider_Request) (*tfplugin6.ConfigureProvider_Response, error) {
	return answer(ctx, s.server.Configure, r, &tfplugin5.Configure_Request{}, &tfplugin6.ConfigureProvider_Response{})
}

func (s *server6) ValidateResourceConfig(ctx context.Context, r *tfplugin6.ValidateResourceConfig_Request) (*tfplugin6.ValidateResourceConfig_Response, error) {
	return answer(ctx, s.server.ValidateResourceTypeConfig, r, &tfplugin5.ValidateResourceTypeConfig_Request{}, &tfplugin6.ValidateResourceConfig_Response{})
}

func (s *server6) UpgradeResourceState(ctx context.Context, r *tfplugin6.UpgradeResourceState_Request) (*tfplugin6.UpgradeResourceState_Response, error) {
	return answer(ctx, s.server.UpgradeResourceState, r, &tfplugin5.UpgradeResourceState_Request{}, &tfplugin6.UpgradeResourceState_Response{})
}

func (s *server6) ReadResource(ctx context.Context, r *tfplugin6.ReadResource_Request) (*tfplugin6.ReadResource_Response, error) {
	return answer(ctx, s.server.ReadResource, r, &tfplugin5.ReadResource_Request{}, &tfplugin6.ReadResource_Response{})
}

func (s *server6) PlanResourceChange(ctx context.Context, r *tfplugin6.PlanResourceChange_Request) (*tfplugin6.PlanResourceChange_Response, error) {
	return answer(ctx, s.server.PlanResourceChange, r, &tfplugin5.PlanResourceChange_Request{}, &tfplugin6.PlanResourceChange_Response{})
}

func (s *server6) ApplyResourceChange(ctx context.Context, r *tfplugin6.ApplyResourceChange_Request) (*tfplugin6.ApplyResourceChange_Response, error) {
	return answer(ctx, s.server.ApplyResourceChange, r, &tfplugin5.ApplyResourceChange_Request{}, &tfplugin6.ApplyResourceChange_Response{})
}

func (s *server6) ValidateDataResourceConfig(ctx context.Context, r *tfplugin6.ValidateDataResourceConfig_Request) (*tfplugin6.ValidateDataResourceConfig_Response, error) {
	return answer(ctx, s.server.ValidateDataSourceConfig, r, &tfplugin5.ValidateDataSourceConfig_Request{}, &tfplugin6.ValidateDataResourceConfig_Response{})
}

func (s *server6) ReadDataSource(ctx context.Context, r *tfplugin6.ReadDataSource_Request) (*tfplugin6.ReadDataSource_Response, error) {
	return answer(ctx, s.server.ReadDataSource, r, &tfplugin5.ReadDataSource_Request{}, &tfplugin6.ReadDataSource_Response{})
}

func (s *server6) ImportResourceState(ctx context.Context, r *tfplugin6.ImportResourceState_Request) (*tfplugin6.ImportResourceState_Response, error) {
	return answer(ctx, s.server.ImportResourceState, r, &tfplugin5.ImportResourceState_Request{}, &tfplugin6.ImportResourceState_Response{})
}
