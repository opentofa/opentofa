// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package provider drives the providers of Terraform and OpenTofu: programs
// that manage the objects of an API, from this computer or from a machine.
package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"

	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/provider/tfplugin5"
)

// Handshake is how a provider knows that a program that understands it has
// started it.
var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  4,
	MagicCookieKey:   "TF_PLUGIN_MAGIC_COOKIE",
	MagicCookieValue: "d602bf8f470bc67ca7faa0386276bbdd4330efaf76d1a219cb4d6991ca9872b2",
}

// pluginName is the name of the service in the programs.
const pluginName = "provider"

// terraformVersion is the one given to the providers, which may refuse those
// that are too old. It is a version whose protocol is the one used here.
const terraformVersion = "1.13.0"

// Provider is a provider that runs.
type Provider struct {
	// Config is the schema of the configuration of the provider.
	Config *Schema
	// Resources holds the schema of each type of resource.
	Resources map[string]*Schema
	// Data holds the schema of each type of data source.
	Data map[string]*Schema

	// name is the one of its program, for the logs.
	name   string
	client *plugin.Client
	rpc    wire
	// remote is the program on a machine, nil on this computer.
	remote Remote
	// logs gets the messages of the program, nil when nothing does.
	logs io.Closer
}

// Start runs a program and reads what it manages. The provider runs until it
// is closed, or killed when the context ends.
func Start(ctx context.Context, program string) (*Provider, error) {
	messages := &tail{}
	name := filepath.Base(program)
	config := settings(name)
	config.Cmd, config.Stderr = exec.CommandContext(ctx, program), messages
	// The variables of this computer come after, and win.
	config.Cmd.Env = logging.ProviderEnvironment()
	logs := logging.ProviderWriter("provider", name)
	if logs != nil {
		config.Stderr = io.MultiWriter(messages, logs)
	}
	logging.Debug("starting a provider", "provider", name, "program", program)
	p, err := open(ctx, name, config, nil, logs)
	if text := messages.String(); err != nil && text != "" {
		return nil, fmt.Errorf("%w\nIt wrote:\n%s", err, text)
	}
	return p, err
}

// settings are how every program is spoken to. The details tell in the logs which one
// it is.
func settings(name string, details ...any) *plugin.ClientConfig {
	config := &plugin.ClientConfig{
		HandshakeConfig:  Handshake,
		VersionedPlugins: services,
		AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC},
		AutoMTLS:         true,
		Logger:           hclog.NewNullLogger(),
	}
	if logging.Enabled(slog.LevelDebug) {
		config.GRPCDialOptions = []grpc.DialOption{grpc.WithChainUnaryInterceptor(logCalls(append([]any{"provider", name}, details...)))}
	}
	return config
}

// open starts a program and reads its schemas. The remote program is the one that
// runs on a machine, nil on this computer.
func open(ctx context.Context, name string, config *plugin.ClientConfig, remote Remote, logs io.Closer) (_ *Provider, err error) {
	start := time.Now()
	client := plugin.NewClient(config)
	p := &Provider{name: name, client: client, remote: remote, logs: logs}
	defer func() {
		if err != nil {
			p.Close()
		}
	}()
	connection, err := client.Client()
	if err != nil {
		return nil, err
	}
	dispensed, err := connection.Dispense(pluginName)
	if err != nil {
		return nil, err
	}
	p.rpc = dispensed.(wire)
	var diags hcl.Diagnostics
	if p.Config, p.Resources, p.Data, diags, err = p.rpc.schemas(ctx); err != nil {
		return nil, err
	}
	if diags.HasErrors() {
		return nil, diags
	}
	logging.Info("provider started", "provider", name, "machine", p.machine(), "protocol", client.NegotiatedVersion(), "resources", len(p.Resources), "data", len(p.Data), logging.Since(start))
	return p, nil
}

// machine names the machine that the program runs on, for the logs.
func (p *Provider) machine() string {
	if p.remote == nil {
		return "local"
	}
	return p.remote.Machine()
}

// Close stops the program.
func (p *Provider) Close() {
	logging.Debug("stopping a provider", "provider", p.name, "machine", p.machine())
	if p.remote != nil {
		// The machine may never answer.
		defer time.AfterFunc(closeDelay, p.remote.Stop).Stop()
	}
	p.client.Kill()
	if p.logs != nil {
		_ = p.logs.Close()
	}
}

// Configure checks and gives its configuration to the provider, whose type is
// the one of the schema. It comes before any use of an object.
func (p *Provider) Configure(ctx context.Context, config cty.Value) hcl.Diagnostics {
	ty := p.Config.Type()
	value, err := encode(config, ty)
	if err != nil {
		return failed(err)
	}
	prepared, err := p.rpc.PrepareProviderConfig(ctx, &tfplugin5.PrepareProviderConfig_Request{Config: value})
	if err != nil {
		return failed(failure(err))
	}
	diags := diagnostics(prepared.Diagnostics)
	if diags.HasErrors() {
		return diags
	}
	response, err := p.rpc.Configure(ctx, &tfplugin5.Configure_Request{TerraformVersion: terraformVersion, Config: value})
	if err != nil {
		return append(diags, failed(failure(err))...)
	}
	return append(diags, diagnostics(response.Diagnostics)...)
}

// Validate checks the declaration of an object. Some values may be unknown.
func (p *Provider) Validate(ctx context.Context, typeName string, declared cty.Value) hcl.Diagnostics {
	value, err := encode(declared, p.Resources[typeName].Type())
	if err != nil {
		return failed(err)
	}
	response, err := p.rpc.ValidateResourceTypeConfig(ctx, &tfplugin5.ValidateResourceTypeConfig_Request{TypeName: typeName, Config: value})
	if err != nil {
		return failed(failure(err))
	}
	return diagnostics(response.Diagnostics)
}

// ReadData returns the value of a data source, given what is declared, which is
// known.
func (p *Provider) ReadData(ctx context.Context, typeName string, declared cty.Value) (cty.Value, hcl.Diagnostics) {
	ty := p.Data[typeName].Type()
	config, err := encode(declared, ty)
	if err != nil {
		return cty.NilVal, failed(err)
	}
	response, err := p.rpc.ReadDataSource(ctx, &tfplugin5.ReadDataSource_Request{TypeName: typeName, Config: config})
	if err != nil {
		return cty.NilVal, failed(failure(err))
	}
	diags := diagnostics(response.Diagnostics)
	if diags.HasErrors() {
		return cty.NilVal, diags
	}
	value, err := decode(response.State, ty)
	if err == nil && (value.IsNull() || !value.IsWhollyKnown()) {
		err = errors.New("the provider gave no whole value")
	}
	if err != nil {
		return cty.NilVal, append(diags, failed(err)...)
	}
	return value, diags
}

// ValidateData checks the declaration of a data source. Some values may be
// unknown.
func (p *Provider) ValidateData(ctx context.Context, typeName string, declared cty.Value) hcl.Diagnostics {
	config, err := encode(declared, p.Data[typeName].Type())
	if err != nil {
		return failed(err)
	}
	response, err := p.rpc.ValidateDataSourceConfig(ctx, &tfplugin5.ValidateDataSourceConfig_Request{TypeName: typeName, Config: config})
	if err != nil {
		return failed(failure(err))
	}
	return diagnostics(response.Diagnostics)
}

// Object is an object as a provider knows it.
type Object struct {
	// Value is null when the object does not exist.
	Value cty.Value
	// Private is what the provider keeps with the object, for itself.
	Private []byte
}

// Planned is what a change will do.
type Planned struct {
	Object
	// Replace holds the attributes whose change needs another object.
	Replace []cty.Path
	// Declared is the declaration that the plan was made with, for the change.
	Declared cty.Value

	// legacy tells that the provider can plan another value than the declared one.
	legacy bool
}

// Upgrade reads an object saved as JSON by any version of the provider.
func (p *Provider) Upgrade(ctx context.Context, typeName string, version int64, saved []byte) (cty.Value, hcl.Diagnostics) {
	response, err := p.rpc.UpgradeResourceState(ctx, &tfplugin5.UpgradeResourceState_Request{
		TypeName: typeName, Version: version, RawState: &tfplugin5.RawState{Json: saved},
	})
	if err != nil {
		return cty.NilVal, failed(failure(err))
	}
	return p.value(typeName, response.UpgradedState, diagnostics(response.Diagnostics))
}

// Read returns an object as it now is, null when it no longer exists.
func (p *Provider) Read(ctx context.Context, typeName string, object Object) (Object, hcl.Diagnostics) {
	value, err := encode(object.Value, p.Resources[typeName].Type())
	if err != nil {
		return Object{}, failed(err)
	}
	response, err := p.rpc.ReadResource(ctx, &tfplugin5.ReadResource_Request{TypeName: typeName, CurrentState: value, Private: object.Private})
	if err != nil {
		return Object{}, failed(failure(err))
	}
	found, diags := p.value(typeName, response.NewState, diagnostics(response.Diagnostics))
	return Object{Value: found, Private: response.Private}, diags
}

// Import returns the object of a type that an ID names, which Read completes. The
// provider may give other objects with it: others holds their types.
func (p *Provider) Import(ctx context.Context, typeName, id string) (object Object, others []string, diags hcl.Diagnostics) {
	response, err := p.rpc.ImportResourceState(ctx, &tfplugin5.ImportResourceState_Request{TypeName: typeName, Id: id})
	if err != nil {
		return Object{}, nil, failed(failure(err))
	}
	if diags = diagnostics(response.Diagnostics); diags.HasErrors() {
		return Object{}, nil, diags
	}
	var found []*tfplugin5.ImportResourceState_ImportedResource
	for _, one := range response.ImportedResources {
		if one.TypeName == typeName {
			found = append(found, one)
		} else {
			others = append(others, one.TypeName)
		}
	}
	// The ID may be a secret, such as a password: no message has it.
	if len(found) != 1 {
		return Object{}, nil, append(diags, failed(fmt.Errorf("it gave %d objects of the type %s for this ID, instead of one", len(found), typeName))...)
	}
	value, diags := p.value(typeName, found[0].State, diags)
	if !diags.HasErrors() && (value.IsNull() || !value.IsWhollyKnown()) {
		diags = append(diags, failed(errors.New("the provider gave no whole value"))...)
	}
	return Object{Value: value, Private: found[0].Private}, others, diags
}

// Plan returns what an object becomes once it is as declared. What the
// provider only knows after the change is unknown. The declaration is null to
// delete the object, whose value is null when it is created.
func (p *Provider) Plan(ctx context.Context, typeName string, prior Object, declared cty.Value) (*Planned, hcl.Diagnostics) {
	schema := p.Resources[typeName]
	ty := schema.Type()
	values, err := encodeAll(ty, prior.Value, proposed(&schema.Block, prior.Value, declared), declared)
	if err != nil {
		return nil, failed(err)
	}
	response, err := p.rpc.PlanResourceChange(ctx, &tfplugin5.PlanResourceChange_Request{
		TypeName: typeName, PriorState: values[0], ProposedNewState: values[1], Config: values[2], PriorPrivate: prior.Private,
	})
	if err != nil {
		return nil, failed(failure(err))
	}
	value, diags := p.value(typeName, response.PlannedState, diagnostics(response.Diagnostics))
	planned := &Planned{Object: Object{Value: value, Private: response.PlannedPrivate}, Declared: declared, legacy: response.LegacyTypeSystem}
	for _, path := range response.RequiresReplace {
		planned.Replace = append(planned.Replace, readPath(path))
	}
	return planned, diags
}

// PlanIgnoring plans like Plan, except that the ignored parts of an object that
// exists keep their value.
func (p *Provider) PlanIgnoring(ctx context.Context, typeName string, prior Object, declared cty.Value, ignored Ignored) (*Planned, hcl.Diagnostics) {
	planned, diags := p.Plan(ctx, typeName, prior, p.Resources[typeName].declared(prior.Value, declared, ignored))
	if !diags.HasErrors() && planned.legacy {
		planned.Value = ignored.Keep(prior.Value, planned.Value)
	}
	return planned, diags
}

// Apply makes a planned change and returns the object after it. When it fails,
// the object is what the provider made before the failure: it must be saved
// too.
func (p *Provider) Apply(ctx context.Context, typeName string, prior Object, planned Object, declared cty.Value) (Object, hcl.Diagnostics) {
	ty := p.Resources[typeName].Type()
	values, err := encodeAll(ty, prior.Value, planned.Value, declared)
	if err != nil {
		return prior, failed(err)
	}
	response, err := p.rpc.ApplyResourceChange(ctx, &tfplugin5.ApplyResourceChange_Request{
		TypeName: typeName, PriorState: values[0], PlannedState: values[1], Config: values[2], PlannedPrivate: planned.Private,
	})
	if err != nil {
		return prior, failed(failure(err))
	}
	diags := diagnostics(response.Diagnostics)
	if response.NewState == nil && diags.HasErrors() {
		return prior, diags
	}
	value, err := decode(response.NewState, ty)
	if err != nil {
		return prior, append(diags, failed(err)...)
	}
	if !value.IsWhollyKnown() {
		diags = append(diags, failed(errors.New("the provider left a value unknown after the change"))...)
		value = cty.UnknownAsNull(value)
	}
	return Object{Value: value, Private: response.Private}, diags
}

// value decodes the answer of a provider, unless it has errors.
func (p *Provider) value(typeName string, from *tfplugin5.DynamicValue, diags hcl.Diagnostics) (cty.Value, hcl.Diagnostics) {
	if diags.HasErrors() {
		return cty.NilVal, diags
	}
	value, err := decode(from, p.Resources[typeName].Type())
	if err != nil {
		return cty.NilVal, append(diags, failed(err)...)
	}
	return value, diags
}

func encodeAll(ty cty.Type, values ...cty.Value) ([]*tfplugin5.DynamicValue, error) {
	list := make([]*tfplugin5.DynamicValue, len(values))
	for i, value := range values {
		var err error
		if list[i], err = encode(value, ty); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// encode gives a value to a provider, which must know the sensitive ones too.
func encode(value cty.Value, ty cty.Type) (*tfplugin5.DynamicValue, error) {
	value, _ = value.UnmarkDeep()
	data, err := msgpack.Marshal(value, ty)
	if err != nil {
		return nil, err
	}
	return &tfplugin5.DynamicValue{Msgpack: data}, nil
}

func decode(from *tfplugin5.DynamicValue, ty cty.Type) (cty.Value, error) {
	switch {
	case len(from.GetMsgpack()) > 0:
		return msgpack.Unmarshal(from.Msgpack, ty)
	case len(from.GetJson()) > 0:
		return ctyjson.Unmarshal(from.Json, ty)
	}
	return cty.NullVal(ty), nil
}

func readPath(from *tfplugin5.AttributePath) cty.Path {
	var path cty.Path
	for _, step := range from.GetSteps() {
		switch selector := step.Selector.(type) {
		case *tfplugin5.AttributePath_Step_AttributeName:
			path = path.GetAttr(selector.AttributeName)
		case *tfplugin5.AttributePath_Step_ElementKeyString:
			path = path.IndexString(selector.ElementKeyString)
		case *tfplugin5.AttributePath_Step_ElementKeyInt:
			path = path.IndexInt(int(selector.ElementKeyInt))
		}
	}
	return path
}

// PathText writes a path as in HCL.
func PathText(path cty.Path) string {
	var text strings.Builder
	for _, step := range path {
		switch step := step.(type) {
		case cty.GetAttrStep:
			if text.Len() > 0 {
				text.WriteString(".")
			}
			text.WriteString(step.Name)
		case cty.IndexStep:
			if step.Key.Type() == cty.String {
				fmt.Fprintf(&text, "[%q]", step.Key.AsString())
			} else {
				fmt.Fprintf(&text, "[%s]", step.Key.AsBigFloat().Text('f', -1))
			}
		}
	}
	return text.String()
}

// diagnostics returns what a provider reports. It has no position: the caller
// knows what is declared where.
func diagnostics(from []*tfplugin5.Diagnostic) hcl.Diagnostics {
	var diags hcl.Diagnostics
	for _, one := range from {
		severity := hcl.DiagError
		if one.Severity == tfplugin5.Diagnostic_WARNING {
			severity = hcl.DiagWarning
		}
		detail := one.Detail
		if path := PathText(readPath(one.Attribute)); path != "" {
			detail = strings.TrimSpace(path + ": " + detail)
		}
		diags = append(diags, &hcl.Diagnostic{Severity: severity, Summary: one.Summary, Detail: detail})
	}
	return diags
}

func failed(err error) hcl.Diagnostics {
	return hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "The provider failed", Detail: err.Error()}}
}

// failure keeps what the provider says of an error of a call.
func failure(err error) error {
	if s, ok := status.FromError(err); ok {
		return fmt.Errorf("%s (%s)", s.Message(), s.Code())
	}
	return err
}

// tail keeps the end of what a program writes.
type tail struct {
	mutex sync.Mutex
	data  []byte
}

const maxTail = 4096

func (t *tail) Write(data []byte) (int, error) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.data = append(t.data, data...)
	if extra := len(t.data) - maxTail; extra > 0 {
		t.data = bytes.Clone(t.data[extra:])
	}
	return len(data), nil
}

func (t *tail) String() string {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return strings.TrimSpace(string(t.data))
}
