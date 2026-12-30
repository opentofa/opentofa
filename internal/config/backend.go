// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

// Backend is a bucket that speaks S3 and keeps the state of a configuration.
type Backend struct {
	Bucket, Path, Region string
	// Endpoint is the URL of the server, empty for the one of AWS.
	Endpoint string
}

// The kinds of state block.
const (
	backendKind = "s3"
	localKind   = "local"
)

// StatePlace is where and how a configuration keeps its state.
type StatePlace struct {
	// Backend is the bucket, nil for this computer.
	Backend *Backend
	// Clear tells that the state is not encrypted.
	Clear bool
	// Declared tells that a state block says so.
	Declared bool
}

// ReadBackend returns where the configuration of a directory keeps its state. It is read before anything has a value, and without the
// rest of the configuration. The files give the source of the diagnostics. A
// directory without configuration keeps its state as by default.
func ReadBackend(dir string) (place StatePlace, files map[string]*hcl.File, diags hcl.Diagnostics) {
	parser := hclparse.NewParser()
	defer func() { diags = (&Config{Files: files}).withoutSecrets(diags) }()
	paths, listDiags := list(dir)
	if listDiags.HasErrors() {
		return place, parser.Files(), nil
	}
	var blocks hcl.Blocks
	for _, path := range paths {
		file, fileDiags := parser.ParseHCLFile(path)
		diags = append(diags, fileDiags...)
		if fileDiags.HasErrors() {
			continue
		}
		content, _, contentDiags := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{stateHeader}})
		diags = append(diags, contentDiags...)
		blocks = append(blocks, content.Blocks...)
	}
	if diags.HasErrors() {
		return place, parser.Files(), diags
	}
	place, diags = decodeBackends(blocks)
	return place, parser.Files(), diags
}

var stateHeader = hcl.BlockHeaderSchema{Type: "state", LabelNames: []string{"kind"}}

// decodeState checks the state block of a configuration, which ReadBackend has
// already read.
func (c *Config) decodeState(block *hcl.Block) hcl.Diagnostics {
	if c.state != nil {
		return hcl.Diagnostics{duplicate("The place of the state", block.DefRange, *c.state)}
	}
	c.state = block.DefRange.Ptr()
	_, diags := decodeBackend(block)
	return diags
}

// decodeBackends decodes the state blocks of a configuration, one at most.
func decodeBackends(blocks hcl.Blocks) (StatePlace, hcl.Diagnostics) {
	if len(blocks) == 0 {
		return StatePlace{}, nil
	}
	var diags hcl.Diagnostics
	for _, block := range blocks[1:] {
		diags = append(diags, duplicate("The place of the state", block.DefRange, blocks[0].DefRange))
	}
	place, placeDiags := decodeBackend(blocks[0])
	return place, append(diags, placeDiags...)
}

var (
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	bucketPath = regexp.MustCompile(`^[A-Za-z0-9._=-]+(/[A-Za-z0-9._=-]+)*$`)
)

func decodeBackend(block *hcl.Block) (StatePlace, hcl.Diagnostics) {
	place := StatePlace{Declared: true}
	schema := &hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "encrypted"}}}
	switch block.Labels[0] {
	case localKind:
	case backendKind:
		schema.Attributes = append(schema.Attributes, []hcl.AttributeSchema{
			{Name: "bucket", Required: true}, {Name: "path", Required: true}, {Name: "region", Required: true}, {Name: "endpoint"},
		}...)
	default:
		return place, hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Unknown kind of state",
			Detail:   `The kinds are "s3", a bucket, and "local", this computer, which is the default.`,
			Subject:  &block.LabelRanges[0],
		}}
	}
	content, diags := block.Body.Content(schema)
	if attribute, ok := content.Attributes["encrypted"]; ok {
		// A variable could change the form of the state from one run to another.
		value, valueDiags := attribute.Expr.Value(nil)
		diags = append(diags, valueDiags...)
		if !valueDiags.HasErrors() {
			if value.Type() != cty.Bool || value.IsNull() {
				diags = append(diags, invalid(attribute.Expr, "This is true, the default, or false to keep the state in clear.")...)
			} else {
				place.Clear = value.False()
			}
		}
	}
	if block.Labels[0] == localKind {
		return place, diags
	}
	backend := &Backend{}
	place.Backend = backend
	text := func(name string, set *string, problem func(string) string) {
		attribute, ok := content.Attributes[name]
		if !ok {
			return
		}
		value, valueDiags := attribute.Expr.Value(nil)
		if !valueDiags.HasErrors() {
			value, valueDiags = convertTo(value, cty.String, attribute.Expr)
		}
		diags = append(diags, valueDiags...)
		if valueDiags.HasErrors() {
			return
		}
		if !value.IsNull() {
			*set = value.AsString()
		}
		if detail := problem(*set); detail != "" {
			diags = append(diags, invalid(attribute.Expr, detail)...)
		}
	}
	text("bucket", &backend.Bucket, func(name string) string {
		if bucketName.MatchString(name) {
			return ""
		}
		return "The name of a bucket has 3 to 63 lowercase letters, digits, dots and dashes."
	})
	text("path", &backend.Path, func(path string) string {
		if bucketPath.MatchString(path) && filepath.IsLocal(path) && filepath.Clean(path) == path {
			return ""
		}
		return `The path starts the names of the objects of the state, such as "web/prod": letters, digits, dots, dashes, underscores and equal signs, between slashes.`
	})
	text("region", &backend.Region, func(region string) string {
		if region != "" {
			return ""
		}
		return `A region is needed to sign the requests, such as "eu-west-3".`
	})
	text("endpoint", &backend.Endpoint, checkEndpoint)
	backend.Endpoint = strings.TrimSuffix(backend.Endpoint, "/")
	return place, diags
}

// checkEndpoint returns what is wrong with the URL of a server.
func checkEndpoint(text string) string {
	endpoint, err := url.Parse(text)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || strings.Trim(endpoint.Path, "/") != "" || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return `The endpoint is the URL of the server, such as "https://s3.example.org", without a path, a query or credentials.`
	}
	address := net.ParseIP(endpoint.Hostname())
	here := endpoint.Hostname() == "localhost" || address != nil && address.IsLoopback()
	if endpoint.Scheme != "https" && (endpoint.Scheme != "http" || !here) {
		return "The endpoint starts with https://: http:// is only for a server on this computer."
	}
	return ""
}
