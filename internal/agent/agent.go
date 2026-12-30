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
	"maps"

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
	// Prune removes what came with deleted objects and that nothing needs.
	Prune Operation = "prune"
	// Survey describes what an object has on the machine, without changing it.
	Survey Operation = "survey"
	// Run does an action, whose arguments are the attributes of the object.
	Run Operation = "run"
	// Protect starts a guard, which undoes the next changes unless they are
	// confirmed in time.
	Protect Operation = "protect"
	// Confirm keeps the changes that a guard protects.
	Confirm Operation = "confirm"
	// Undo makes a guard undo them now.
	Undo Operation = "undo"
	// Restart has the machine restart, to run the system that was made on it.
	Restart Operation = "restart"
)

// Request asks for an operation on a resource.
type Request struct {
	Operation Operation `json:"operation"`
	Type      string    `json:"type"`
	// Key identifies the object to read or to delete, or the guard.
	Key string `json:"key,omitempty"`
	// Object is the object to write, or the declared one for a type that reads its object
	// as it is declared.
	Object *resource.Object `json:"object,omitempty"`
	// Known holds what the state has of the object to read, for a type that recognises
	// it by that, and of the one that the object to read or to write needs.
	Known map[string]string `json:"known,omitempty"`
	// Options are those of the object to delete, or of the one that brought what to
	// prune.
	Options map[string]string `json:"options,omitempty"`
	// Brought holds the names of what came with the object to read, or of what
	// to prune.
	Brought []string `json:"brought,omitempty"`
	// Erased holds the expressions whose matches make no difference, for a type that
	// compares texts of the machine to read its object.
	Erased []string `json:"erased,omitempty"`
	// Undo holds the requests that a guard runs after Seconds without a
	// confirmation.
	Undo    []Request `json:"undo,omitempty"`
	Seconds int       `json:"seconds,omitempty"`
	// Privileged asks for the operation to be done as root.
	Privileged bool `json:"privileged,omitempty"`
}

// Response is the result of a request.
type Response struct {
	// Object is the object that was read, nil when it is absent. After a write
	// or a prune, it only tells what came with the object, what recognises it, or what is left. The
	// content of the one of a survey is read by ReadSurvey.
	Object *resource.Object `json:"object,omitempty"`
	Error  string           `json:"error,omitempty"`
	// Unanswered is the reason why the machine cannot tell whether the object
	// is there.
	Unanswered string `json:"unanswered,omitempty"`
}

// hello is the first message of an agent.
type hello struct {
	Version string `json:"version"`
}

// checkLasting refuses what a live system would lose. The tests change it.
var checkLasting = resource.CheckLasting

// Execute runs a request under a root directory, with the rights of the
// current process.
func Execute(root string, request Request) (*resource.Object, error) {
	switch request.Operation {
	case Run:
		return nil, run(root, request)
	case Protect:
		return startGuard(root, request)
	case Confirm:
		return nil, confirm(request.Key)
	case Undo:
		return nil, undo(request.Key)
	}
	kind, ok := resource.Lookup(request.Type)
	if !ok {
		return nil, fmt.Errorf("unknown resource type %q", request.Type)
	}
	bringer, brings := kind.(resource.Bringer)
	recogniser, recognises := kind.(resource.Recogniser)
	switch request.Operation {
	case Read, Write, Delete, Prune:
		if err := checkLasting(root, kind); err != nil {
			return nil, err
		}
	case Restart:
		successor, ok := kind.(resource.Successor)
		if !ok {
			return nil, fmt.Errorf("a %s is not the system of a machine", request.Type)
		}
		return nil, successor.Restart(root, request.Known)
	}
	switch request.Operation {
	case Read:
		if brings {
			return bringer.ReadWith(root, request.Key, request.Brought)
		}
		if recognises {
			return recogniser.ReadKnown(root, request.Key, request.Object, request.Known)
		}
		if comparer, compares := kind.(resource.Comparer); compares {
			eraser, err := resource.NewEraser(request.Erased)
			if err != nil {
				return nil, err
			}
			return comparer.ReadErasing(root, request.Key, eraser.Erase)
		}
		return kind.Read(root, request.Key)
	case Write:
		if request.Object == nil {
			return nil, errors.New("nothing to write")
		}
		if brings {
			return writeAndCompare(root, bringer, request.Object)
		}
		if recognises {
			known, err := recogniser.WriteKnown(root, request.Object, request.Known)
			if err != nil {
				return nil, err
			}
			return &resource.Object{Attributes: known}, nil
		}
		return nil, kind.Write(root, request.Object)
	case Delete:
		if custom, ok := kind.(resource.Custom); ok {
			return nil, custom.DeleteWith(root, request.Key, request.Options)
		}
		return nil, kind.Delete(root, request.Key)
	case Survey:
		return survey(root, kind, request)
	case Prune:
		if !brings {
			return nil, fmt.Errorf("nothing comes with a %s", request.Type)
		}
		left, err := bringer.Prune(root, request.Brought, request.Options)
		return &resource.Object{Brought: left}, err
	}
	return nil, fmt.Errorf("unknown operation %q", request.Operation)
}

// writeAndCompare writes an object and returns what came with it.
func writeAndCompare(root string, kind resource.Bringer, object *resource.Object) (*resource.Object, error) {
	before, err := kind.Installed(root)
	if err != nil {
		return nil, err
	}
	if err := kind.Write(root, object); err != nil {
		return nil, err
	}
	brought, err := kind.Installed(root)
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(brought, func(name, _ string) bool {
		_, there := before[name]
		return there || name == object.Attributes[kind.Key()]
	})
	return &resource.Object{Brought: brought}, nil
}

// surveyor is a type that can tell what an object has on a machine.
type surveyor interface {
	Survey(root, key string) (*resource.Survey, error)
}

func survey(root string, kind resource.Type, request Request) (*resource.Object, error) {
	from, ok := kind.(surveyor)
	if !ok {
		return nil, fmt.Errorf("a %s has nothing else on a machine", request.Type)
	}
	found, err := from.Survey(root, request.Key)
	if err != nil || found == nil {
		return nil, err
	}
	content, err := json.Marshal(found)
	return &resource.Object{Content: content}, err
}

// ReadSurvey returns the survey that an object holds, nil without an object.
func ReadSurvey(object *resource.Object) (*resource.Survey, error) {
	if object == nil {
		return nil, nil
	}
	found := &resource.Survey{}
	if err := json.Unmarshal(object.Content, found); err != nil {
		return nil, fmt.Errorf("the agent gave an unexpected survey: %w", err)
	}
	return found, nil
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
	if err := checkLasting(root, action); err != nil {
		return err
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
			var unanswered *resource.Unanswered
			if errors.As(err, &unanswered) {
				response.Unanswered = unanswered.Reason
			}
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
