// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package graph

import (
	"errors"
	"slices"
	"testing"
)

func TestOrder(t *testing.T) {
	g := New()
	g.Add("service", "config", "package")
	g.Add("config", "package")
	g.Add("alone")
	g.Add("service", "alone")
	got, err := g.Order()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"alone", "package", "config", "service"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestOrderReportsCycle(t *testing.T) {
	tests := []struct {
		name  string
		edges [][2]string
		want  string
	}{
		{"itself", [][2]string{{"a", "a"}}, "dependency cycle: a -> a"},
		{"behind another node", [][2]string{{"a", "b"}, {"b", "c"}, {"c", "b"}}, "dependency cycle: b -> c -> b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := New()
			for _, edge := range tt.edges {
				g.Add(edge[0], edge[1])
			}
			_, err := g.Order()
			var cycle *CycleError
			if !errors.As(err, &cycle) {
				t.Fatalf("got %v, want a cycle", err)
			}
			if err.Error() != tt.want {
				t.Errorf("got %q, want %q", err, tt.want)
			}
		})
	}
}
