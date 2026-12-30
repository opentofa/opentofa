// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package providertest is a provider for the tests: the test program starts
// itself as a provider. It keeps each object in a file, which a test can change
// or delete.
package providertest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-plugin"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc"

	"github.com/opentofa/opentofa/internal/provider"
	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
	"github.com/opentofa/opentofa/internal/provider/tfplugin6"
)

// versionKey is the variable that chooses the version of the protocol.
const versionKey = "PROVIDERTEST_PROTOCOL"

// nameKey is the variable that gives another name to the provider.
const nameKey = "PROVIDERTEST_NAME"

// Main runs the tests, or the provider when the test program was started as
// one. A package that uses the provider calls it in its TestMain.
func Main(m *testing.M) {
	Serve()
	os.Exit(m.Run())
}

// Serve is for a package that has its own TestMain: it never returns when the
// test program was started as a provider.
func Serve() {
	if os.Getenv(provider.Handshake.MagicCookieKey) != provider.Handshake.MagicCookieValue {
		return
	}
	version := 5
	if os.Getenv(versionKey) == "6" {
		version = 6
	}
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig:  provider.Handshake,
		VersionedPlugins: map[int]plugin.PluginSet{version: {"provider": service{version: version}}},
		GRPCServer:       plugin.DefaultGRPCServer,
	})
	os.Exit(0)
}

// Program returns the path of the provider.
func Program(t *testing.T) string {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return program
}

// Link puts the provider in a directory, under the name terraform-provider-test.
func Link(t *testing.T, dir string) {
	t.Helper()
	if err := os.Symlink(Program(t), filepath.Join(dir, "terraform-provider-test")); err != nil {
		t.Fatal(err)
	}
}

// Link6 puts the provider in a directory, under the same name. It then speaks the version 6 of the protocol, and its rules are an attribute
// instead of blocks. A test that calls it is not parallel: another one could
// start a program while this one is written, which Linux then refuses to run.
func Link6(t *testing.T, dir string) string {
	t.Helper()
	return script(t, dir, "test", versionKey+"=6")
}

// LinkAs puts the provider in a directory with another name, which its types then
// start with. A test that calls it is not parallel either.
func LinkAs(t *testing.T, dir, name string) {
	t.Helper()
	script(t, dir, name, nameKey+"="+name)
}

// script writes a program that starts the provider with a variable.
func script(t *testing.T, dir, name, variable string) string {
	t.Helper()
	path := filepath.Join(dir, "terraform-provider-"+name)
	text := "#!/bin/sh\n" + variable + " exec '" + Program(t) + "'\n"
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// Path returns the file of the object with a name, in the directory given to
// the provider.
func Path(dir, name string) string { return filepath.Join(dir, name+".json") }

type service struct {
	plugin.NetRPCUnsupportedPlugin
	version int
}

func (one service) GRPCServer(_ *plugin.GRPCBroker, s *grpc.Server) error {
	if one.version == 6 {
		tfplugin6.RegisterProviderServer(s, &server6{server: &server{}})
		return nil
	}
	tfplugin5.RegisterProviderServer(s, &server{})
	return nil
}

func (service) GRPCClient(context.Context, *plugin.GRPCBroker, *grpc.ClientConn) (any, error) {
	return nil, errors.New("this is a provider")
}

// The type of resource is test_thing, and a data source of the same name finds the
// object that has a name. Its name cannot change, its size can. Its
// id, its secret and the labels of its rules are computed.
var (
	configType = cty.Object(map[string]cty.Type{"dir": cty.String, "api": cty.String})
	ruleType   = cty.Object(map[string]cty.Type{"port": cty.Number, "label": cty.String})
	thingType  = cty.Object(map[string]cty.Type{
		"name": cty.String, "size": cty.Number, "id": cty.String, "secret": cty.String, "rule": cty.List(ruleType),
	})
	dataType = cty.Object(map[string]cty.Type{"name": cty.String, "size": cty.Number, "id": cty.String, "secret": cty.String})
)

const version = 1

// typeName starts with the name of the provider.
var typeName = cmp.Or(os.Getenv(nameKey), "test") + "_thing"

func attribute(name string, ty cty.Type, set func(*tfplugin5.Schema_Attribute)) *tfplugin5.Schema_Attribute {
	text, err := ctyjson.MarshalType(ty)
	if err != nil {
		panic(err) // The types are above.
	}
	one := &tfplugin5.Schema_Attribute{Name: name, Type: text}
	set(one)
	return one
}

func required(a *tfplugin5.Schema_Attribute) { a.Required = true }
func optional(a *tfplugin5.Schema_Attribute) { a.Optional = true }
func computed(a *tfplugin5.Schema_Attribute) { a.Computed = true }

type server struct {
	tfplugin5.UnimplementedProviderServer
	dir string
	// api is an address that must answer before an object is read or changed,
	// empty for none.
	api string
}

func (*server) GetSchema(context.Context, *tfplugin5.GetProviderSchema_Request) (*tfplugin5.GetProviderSchema_Response, error) {
	return &tfplugin5.GetProviderSchema_Response{
		Provider: &tfplugin5.Schema{Block: &tfplugin5.Schema_Block{Attributes: []*tfplugin5.Schema_Attribute{attribute("dir", cty.String, required), attribute("api", cty.String, optional)}}},
		ResourceSchemas: map[string]*tfplugin5.Schema{typeName: {
			Version: version,
			Block: &tfplugin5.Schema_Block{
				Attributes: []*tfplugin5.Schema_Attribute{
					attribute("name", cty.String, required),
					attribute("size", cty.Number, optional),
					attribute("id", cty.String, computed),
					attribute("secret", cty.String, func(a *tfplugin5.Schema_Attribute) { a.Computed, a.Sensitive = true, true }),
				},
				BlockTypes: []*tfplugin5.Schema_NestedBlock{{
					TypeName: "rule",
					Nesting:  tfplugin5.Schema_NestedBlock_LIST,
					Block: &tfplugin5.Schema_Block{Attributes: []*tfplugin5.Schema_Attribute{
						attribute("port", cty.Number, required),
						attribute("label", cty.String, func(a *tfplugin5.Schema_Attribute) { a.Optional, a.Computed = true, true }),
					}},
				}},
			},
		}},
		DataSourceSchemas: map[string]*tfplugin5.Schema{typeName: {
			Block: &tfplugin5.Schema_Block{
				Attributes: []*tfplugin5.Schema_Attribute{
					attribute("name", cty.String, required),
					attribute("size", cty.Number, computed),
					attribute("id", cty.String, computed),
					attribute("secret", cty.String, func(a *tfplugin5.Schema_Attribute) { a.Computed, a.Sensitive = true, true }),
				},
			},
		}},
	}, nil
}

func (*server) ValidateDataSourceConfig(_ context.Context, r *tfplugin5.ValidateDataSourceConfig_Request) (*tfplugin5.ValidateDataSourceConfig_Response, error) {
	declared, err := msgpack.Unmarshal(r.Config.Msgpack, dataType)
	if err != nil {
		return nil, err
	}
	response := &tfplugin5.ValidateDataSourceConfig_Response{}
	if name := declared.GetAttr("name"); name.IsKnown() && name.AsString() == "" {
		response.Diagnostics = problem("Invalid name", "A name is not empty.", "name")
	}
	return response, nil
}

func (s *server) ReadDataSource(_ context.Context, r *tfplugin5.ReadDataSource_Request) (*tfplugin5.ReadDataSource_Response, error) {
	declared, err := msgpack.Unmarshal(r.Config.Msgpack, dataType)
	if err != nil {
		return nil, err
	}
	if err := s.ask(); err != nil {
		return &tfplugin5.ReadDataSource_Response{Diagnostics: problem("No answer", err.Error(), "name")}, nil
	}
	data, err := os.ReadFile(Path(s.dir, declared.GetAttr("name").AsString()))
	if errors.Is(err, fs.ErrNotExist) {
		return &tfplugin5.ReadDataSource_Response{Diagnostics: problem("No such object", "No object has this name.", "name")}, nil
	} else if err != nil {
		return nil, err
	}
	found, err := ctyjson.Unmarshal(data, thingType)
	if err != nil {
		return nil, err
	}
	values := found.AsValueMap()
	delete(values, "rule")
	state, err := msgpack.Marshal(cty.ObjectVal(values), dataType)
	return &tfplugin5.ReadDataSource_Response{State: &tfplugin5.DynamicValue{Msgpack: state}}, err
}

func (*server) PrepareProviderConfig(_ context.Context, r *tfplugin5.PrepareProviderConfig_Request) (*tfplugin5.PrepareProviderConfig_Response, error) {
	return &tfplugin5.PrepareProviderConfig_Response{PreparedConfig: r.Config}, nil
}

func (s *server) Configure(_ context.Context, r *tfplugin5.Configure_Request) (*tfplugin5.Configure_Response, error) {
	config, err := msgpack.Unmarshal(r.Config.Msgpack, configType)
	if err != nil {
		return nil, err
	}
	s.dir = config.GetAttr("dir").AsString()
	if api := config.GetAttr("api"); !api.IsNull() {
		s.api = api.AsString()
	}
	if _, err := os.Stat(s.dir); err != nil {
		return &tfplugin5.Configure_Response{Diagnostics: problem("No directory", "The directory does not exist.", "dir")}, nil
	}
	return &tfplugin5.Configure_Response{}, nil
}

// ask makes a request to the address given to the provider, if there is one.
func (s *server) ask() error {
	if s.api == "" {
		return nil
	}
	response, err := http.Get("http://" + s.api)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

func (*server) ValidateResourceTypeConfig(_ context.Context, r *tfplugin5.ValidateResourceTypeConfig_Request) (*tfplugin5.ValidateResourceTypeConfig_Response, error) {
	declared, err := read(r.Config)
	if err != nil {
		return nil, err
	}
	response := &tfplugin5.ValidateResourceTypeConfig_Response{}
	if size := declared.GetAttr("size"); size.IsKnown() && !size.IsNull() && size.LessThan(cty.Zero).True() {
		response.Diagnostics = problem("Invalid size", "A size is 0 or more.", "size")
	}
	return response, nil
}

// UpgradeResourceState renames the attribute that the version 0 had.
func (*server) UpgradeResourceState(_ context.Context, r *tfplugin5.UpgradeResourceState_Request) (*tfplugin5.UpgradeResourceState_Response, error) {
	saved := map[string]any{}
	if err := json.Unmarshal(r.RawState.Json, &saved); err != nil {
		return nil, err
	}
	if r.Version == 0 {
		saved["name"] = saved["title"]
		delete(saved, "title")
	}
	text, err := json.Marshal(saved)
	if err != nil {
		return nil, err
	}
	return &tfplugin5.UpgradeResourceState_Response{UpgradedState: &tfplugin5.DynamicValue{Json: text}}, nil
}

func (s *server) ReadResource(_ context.Context, r *tfplugin5.ReadResource_Request) (*tfplugin5.ReadResource_Response, error) {
	current, err := read(r.CurrentState)
	if err != nil {
		return nil, err
	}
	if err := s.ask(); err != nil {
		return &tfplugin5.ReadResource_Response{NewState: r.CurrentState, Diagnostics: problem("No answer", err.Error(), "name")}, nil
	}
	data, err := os.ReadFile(Path(s.dir, current.GetAttr("name").AsString()))
	found := cty.NullVal(thingType)
	if err == nil {
		found, err = ctyjson.Unmarshal(data, thingType)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	state, err := write(found)
	return &tfplugin5.ReadResource_Response{NewState: state, Private: r.Private}, err
}

// The IDs of the imports are the names of the objects, except these ones.
const (
	// None names nothing at all, while a name that no object has is only missed by the read.
	None = "none"
	// Twice names two objects of the type.
	Twice = "twice"
	// WithRule comes before a name, whose object is given after one of another type.
	WithRule = "with a rule "
)

func (s *server) ImportResourceState(_ context.Context, r *tfplugin5.ImportResourceState_Request) (*tfplugin5.ImportResourceState_Response, error) {
	response := &tfplugin5.ImportResourceState_Response{}
	name, withRule := strings.CutPrefix(r.Id, WithRule)
	if withRule {
		response.ImportedResources = append(response.ImportedResources, &tfplugin5.ImportResourceState_ImportedResource{TypeName: "test_rule"})
	}
	count := 1
	switch name {
	case "refused":
		response.Diagnostics = problem("Refused", "This name is refused.", "name")
		return response, nil
	case "slow":
		if err := wait(s.dir); err != nil {
			return nil, err
		}
	case None:
		count = 0
	case Twice:
		count = 2
	}
	// Only the read knows the rest.
	state, err := write(cty.ObjectVal(map[string]cty.Value{
		"name": cty.StringVal(name), "size": cty.NullVal(cty.Number), "id": cty.NullVal(cty.String), "secret": cty.NullVal(cty.String), "rule": cty.ListValEmpty(ruleType),
	}))
	for range count {
		response.ImportedResources = append(response.ImportedResources, &tfplugin5.ImportResourceState_ImportedResource{
			TypeName: r.TypeName, State: state, Private: []byte("private of " + name),
		})
	}
	return response, err
}

// Legacy is the name of an object that is always planned with another size than the
// declared one, as only the providers of the old type system can.
const Legacy = "legacy"

func (*server) PlanResourceChange(_ context.Context, r *tfplugin5.PlanResourceChange_Request) (*tfplugin5.PlanResourceChange_Response, error) {
	proposed, err := read(r.ProposedNewState)
	if err != nil || proposed.IsNull() {
		return &tfplugin5.PlanResourceChange_Response{PlannedState: r.ProposedNewState}, err
	}
	prior, err := read(r.PriorState)
	if err != nil {
		return nil, err
	}
	response := &tfplugin5.PlanResourceChange_Response{PlannedPrivate: r.PriorPrivate}
	values := proposed.AsValueMap()
	if !prior.IsNull() && !prior.GetAttr("name").RawEquals(values["name"]) {
		response.RequiresReplace = append(response.RequiresReplace, path("name"))
	}
	for _, name := range []string{"id", "secret"} {
		if values[name].IsNull() {
			values[name] = cty.UnknownVal(cty.String)
		}
	}
	if size := values["size"]; values["name"].RawEquals(cty.StringVal(Legacy)) && size.IsKnown() && !size.IsNull() {
		response.LegacyTypeSystem = true
		values["size"] = size.Add(cty.NumberIntVal(1000))
	}
	if !values["rule"].IsKnown() {
		response.PlannedState, err = write(cty.ObjectVal(values))
		return response, err
	}
	values["rule"] = rules(values["rule"], func(rule map[string]cty.Value) {
		if rule["label"].IsNull() {
			rule["label"] = cty.UnknownVal(cty.String)
		}
	})
	response.PlannedState, err = write(cty.ObjectVal(values))
	return response, err
}

func (s *server) ApplyResourceChange(_ context.Context, r *tfplugin5.ApplyResourceChange_Request) (*tfplugin5.ApplyResourceChange_Response, error) {
	planned, err := read(r.PlannedState)
	if err != nil {
		return nil, err
	}
	if err := s.ask(); err != nil {
		return &tfplugin5.ApplyResourceChange_Response{NewState: r.PriorState, Diagnostics: problem("No answer", err.Error(), "name")}, nil
	}
	if planned.IsNull() {
		prior, err := read(r.PriorState)
		if err != nil {
			return nil, err
		}
		if err := os.Remove(Path(s.dir, prior.GetAttr("name").AsString())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return &tfplugin5.ApplyResourceChange_Response{NewState: r.PlannedState}, nil
	}
	declared, err := read(r.Config)
	if err != nil {
		return nil, err
	}
	if size := declared.GetAttr("size"); !size.IsNull() && !size.RawEquals(planned.GetAttr("size")) && planned.GetAttr("name").AsString() != Legacy {
		return &tfplugin5.ApplyResourceChange_Response{NewState: r.PriorState, Diagnostics: problem("Another size", "The planned size is not the declared one.", "size")}, nil
	}
	values := planned.AsValueMap()
	name := values["name"].AsString()
	response := &tfplugin5.ApplyResourceChange_Response{Private: []byte("private of " + name)}
	if name == "refused" {
		response.NewState = r.PriorState
		response.Diagnostics = problem("Refused", "This name is refused.", "name")
		return response, nil
	}
	switch name {
	case "slow":
		if err := wait(s.dir); err != nil {
			return nil, err
		}
	case "crash":
		panic("a test asked for it")
	}
	if !values["id"].IsKnown() {
		values["id"] = cty.StringVal("id of " + name)
	}
	if !values["secret"].IsKnown() {
		values["secret"] = cty.StringVal("secret of " + name)
	}
	values["rule"] = rules(values["rule"], func(rule map[string]cty.Value) {
		if !rule["label"].IsKnown() {
			rule["label"] = cty.StringVal("port " + rule["port"].AsBigFloat().String())
		}
	})
	made := cty.ObjectVal(values)
	data, err := ctyjson.Marshal(made, thingType)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(Path(s.dir, name), data, 0o600); err != nil {
		return nil, err
	}
	if name == "half" {
		response.Diagnostics = problem("Interrupted", "The object was made, but not finished.", "name")
	}
	response.NewState, err = write(made)
	return response, err
}

// wait tells that the creation, or the import, of the object slow has started, and waits for a
// test to let it go on.
func wait(dir string) error {
	if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
		return err
	}
	for range 1000 {
		if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("no test let the object be made")
}

func rules(list cty.Value, change func(map[string]cty.Value)) cty.Value {
	if list.IsNull() || list.LengthInt() == 0 {
		return cty.ListValEmpty(ruleType)
	}
	var changed []cty.Value
	for _, rule := range list.AsValueSlice() {
		values := rule.AsValueMap()
		change(values)
		changed = append(changed, cty.ObjectVal(values))
	}
	return cty.ListVal(changed)
}

func read(from *tfplugin5.DynamicValue) (cty.Value, error) {
	return msgpack.Unmarshal(from.Msgpack, thingType)
}

func write(value cty.Value) (*tfplugin5.DynamicValue, error) {
	data, err := msgpack.Marshal(value, thingType)
	return &tfplugin5.DynamicValue{Msgpack: data}, err
}

func path(name string) *tfplugin5.AttributePath {
	return &tfplugin5.AttributePath{Steps: []*tfplugin5.AttributePath_Step{{Selector: &tfplugin5.AttributePath_Step_AttributeName{AttributeName: name}}}}
}

func problem(summary, detail, name string) []*tfplugin5.Diagnostic {
	return []*tfplugin5.Diagnostic{{Severity: tfplugin5.Diagnostic_ERROR, Summary: summary, Detail: detail, Attribute: path(name)}}
}
