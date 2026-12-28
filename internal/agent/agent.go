// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Package agent runs operations on resources on the machine it is on, for
// a client at the other end of a stream.
package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/version"
)

// Operation is what a request asks for.
type Operation string

// The operations.
const (
	Read   Operation = "read"
	Write  Operation = "write"
	Delete Operation = "delete"
	// Run does an action, whose arguments are the attributes of the object.
	Run Operation = "run"
)

// Request asks for an operation on a resource.
type Request struct {
	Operation Operation `json:"operation"`
	Type      string    `json:"type"`
	// Key identifies the object to read or to delete.
	Key string `json:"key,omitempty"`
	// Object is the object to write.
	Object *resource.Object `json:"object,omitempty"`
	// Privileged asks for the operation to be done as root.
	Privileged bool `json:"privileged,omitempty"`
}

// Response is the result of a request.
type Response struct {
	// Object is the object that was read, nil when it is absent.
	Object *resource.Object `json:"object,omitempty"`
	Error  string           `json:"error,omitempty"`
}

// hello is the first message of an agent.
type hello struct {
	Version string `json:"version"`
}

// Execute runs a request under a root directory, with the rights of the
// current process.
func Execute(root string, request Request) (*resource.Object, error) {
	if request.Operation == Run {
		return nil, run(root, request)
	}
	kind, ok := resource.Lookup(request.Type)
	if !ok {
		return nil, fmt.Errorf("unknown resource type %q", request.Type)
	}
	switch request.Operation {
	case Read:
		return kind.Read(root, request.Key)
	case Write:
		if request.Object == nil {
			return nil, errors.New("nothing to write")
		}
		return nil, kind.Write(root, request.Object)
	case Delete:
		return nil, kind.Delete(root, request.Key)
	}
	return nil, fmt.Errorf("unknown operation %q", request.Operation)
}

func run(root string, request Request) error {
	action, ok := resource.LookupAction(request.Type)
	switch {
	case !ok:
		return fmt.Errorf("unknown action type %q", request.Type)
	case request.Object == nil:
		return errors.New("the action has no arguments")
	case root != "/":
		return errors.New("an action only runs on a running system")
	}
	return action.Run(request.Object.Attributes)
}

// Server answers requests.
type Server struct {
	// Root is the directory the resources are under.
	Root string
	// Elevate starts an agent that has the rights of root. It is called once,
	// by the first privileged request. When it is nil, the current process
	// already has these rights.
	Elevate func() (*Client, error)

	elevated *Client
}

// Serve answers the requests of a stream until it ends.
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	requests, responses := json.NewDecoder(in), json.NewEncoder(out)
	if err := responses.Encode(hello{Version: version.Version}); err != nil {
		return err
	}
	for {
		var request Request
		if err := requests.Decode(&request); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		object, err := s.Do(request)
		response := Response{Object: object}
		if err != nil {
			response.Error = err.Error()
		}
		if err := responses.Encode(response); err != nil {
			return err
		}
	}
}

// Do runs a request, in the elevated agent when it needs to.
func (s *Server) Do(request Request) (*resource.Object, error) {
	if !request.Privileged || s.Elevate == nil {
		return Execute(s.Root, request)
	}
	if s.elevated == nil {
		elevated, err := s.Elevate()
		if err != nil {
			return nil, err
		}
		s.elevated = elevated
	}
	return s.elevated.Do(request)
}

// Close stops the elevated agent, if any.
func (s *Server) Close() error {
	if s.elevated == nil {
		return nil
	}
	return s.elevated.Close()
}
