// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// BenchmarkFleet plans and applies a fleet of 500 machines, 5 of which do not answer for a
// while. Each machine is a directory of this computer, with an agent of this program: it
// measures all but ssh. A resource is a small file.
//
//	go test -run '^$' -bench Fleet -benchtime 1x -benchmem ./internal/plan
func BenchmarkFleet(b *testing.B) {
	const machines, off, files = 500, 5, 10
	dir, roots := b.TempDir(), b.TempDir()
	text := fmt.Sprintf(`host "node" {
  count   = %d
  address = "node${count.index}"
  labels  = { rack = count.index %% 50 }
}
`, machines)
	for i := range files {
		text += fmt.Sprintf(`resource "file" "f%d" {
  count   = %d
  host    = host.node[count.index]
  path    = "/f%d"
  content = "${host.node[count.index].address} ${VERSION}\n"
}
`, i, machines, i)
	}
	for i := off; i < machines; i++ {
		if err := os.Mkdir(filepath.Join(roots, fmt.Sprintf("node%d", i)), 0o700); err != nil {
			b.Fatal(err)
		}
	}
	connect := func(host transport.Host) (transport.Machine, error) {
		root := filepath.Join(roots, host.Address)
		if _, err := os.Stat(root); err != nil {
			time.Sleep(3 * time.Second)
			return nil, &transport.Unreachable{Err: errors.New("no route to host")}
		}
		return &agent.Server{Root: root}, nil
	}
	store := state.NewStore(dir, filepath.Join(dir, "key.txt"))
	plan := func(b *testing.B, version int, choice *Choice, planner func(*config.Config, *state.Store, Connect) (*Plan, hcl.Diagnostics)) *Plan {
		source := fmt.Sprintf("locals { version = %d }\n", version) + strings.ReplaceAll(text, "VERSION", "local.version")
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(source), 0o600); err != nil {
			b.Fatal(err)
		}
		engine := NewEngine(b.Context(), nil)
		b.Cleanup(engine.Close)
		engine.SetAside(nil)
		engine.Choose(choice, false)
		configuration, diags := config.Load(dir, nil, engine)
		if !diags.HasErrors() {
			var plan *Plan
			if plan, diags = planner(configuration, store, connect); !diags.HasErrors() {
				return plan
			}
		}
		b.Fatal(diags)
		return nil
	}
	apply := func(b *testing.B, plan *Plan, want int) {
		count := 0
		if err := plan.Apply(func(*Change) { count++ }); err != nil {
			b.Fatal(err)
		}
		if count != want {
			b.Fatalf("got %d changes, want %d", count, want)
		}
	}
	all := (machines - off) * files
	version := 0
	b.Run("plan", func(b *testing.B) {
		for b.Loop() {
			if aside := plan(b, version, nil, New).Aside(); len(aside) != off*files {
				b.Fatalf("got %d set aside", len(aside))
			}
		}
	})
	b.Run("apply", func(b *testing.B) {
		for b.Loop() {
			version++
			b.StopTimer()
			made := plan(b, version, nil, New)
			b.StartTimer()
			apply(b, made, all)
		}
	})
	b.Run("plan-without-changes", func(b *testing.B) {
		for b.Loop() {
			if !plan(b, version, nil, New).Empty() {
				b.Fatal("got changes")
			}
		}
	})
	b.Run("plan-of-a-rack", func(b *testing.B) {
		for b.Loop() {
			plan(b, version, labelled("rack", "7"), New)
		}
	})
	b.Run("destroy", func(b *testing.B) {
		for b.Loop() {
			apply(b, plan(b, version, nil, Destroy), all)
		}
	})
}
