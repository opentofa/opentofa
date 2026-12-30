// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
)

// addChoice adds the options that choose the hosts. The choice stays nil without them.
func addChoice(flags *flagSet, choice **plan.Choice) {
	given := func() *plan.Choice { return given(choice) }
	flags.Func("host", func(text string) error {
		if text = strings.TrimPrefix(text, "host."); text == "" {
			return errors.New("a host is given by its name")
		}
		if one := given(); !slices.Contains(one.Hosts, text) {
			one.Hosts = append(one.Hosts, text)
		}
		return nil
	})
	flags.Func("label", func(text string) error {
		name, value, ok := strings.Cut(text, "=")
		if !ok || name == "" {
			return errors.New("a label is given as NAME=VALUE")
		}
		one := given()
		if one.Labels == nil {
			one.Labels = map[string][]string{}
		}
		if !slices.Contains(one.Labels[name], value) {
			one.Labels[name] = append(one.Labels[name], value)
		}
		return nil
	})
}

func given(choice **plan.Choice) *plan.Choice {
	if *choice == nil {
		*choice = &plan.Choice{}
	}
	return *choice
}

// chooseUnits finds which units of a stack have no chosen host. It refuses, before anything is
// done, a choice that fits no host of any unit. What is only known after an apply may still fit.
func chooseUnits(list []source, choice *plan.Choice) error {
	hosts, outputs := map[string]*config.Host{}, map[string]map[string]config.RemoteOutput{}
	fits, unsure := false, false
	for i, one := range list {
		list[i].several = true
		recorded, err := readState(one)
		if err != nil {
			return fmt.Errorf("%s: %w", one.unit.Address(), err)
		}
		if err := one.give(outputs); err != nil {
			return err
		}
		configuration, diags := check(one)
		if diags.HasErrors() {
			return &configurationError{Diagnostics: diags, files: configuration.Files}
		}
		outputs[one.unit.Name] = unknownOutputs(configuration)
		mayFit := false
		for name, host := range configuration.Hosts {
			hosts[one.unit.Name+"/"+name] = host
			picked, known := choice.Picks(host)
			_, complete := host.Labels()
			vague := !known || !complete || strings.Contains(name, "[?]")
			fits, unsure, mayFit = fits || picked, unsure || vague, mayFit || picked || vague
		}
		for _, resource := range recorded.Resources {
			if configuration.Hosts[resource.Host] == nil {
				host := &config.Host{Name: resource.Host, Value: cty.EmptyObjectVal}
				hosts[one.unit.Name+"/"+resource.Host] = host
				picked, _ := choice.Picks(host)
				fits, mayFit = fits || picked, mayFit || picked
			}
		}
		list[i].unchosen = !mayFit
	}
	if unsure {
		return nil
	}
	if none := choice.Unmatched(slices.Collect(maps.Values(hosts))); len(none) > 0 {
		return fmt.Errorf("no host of the stack fits %s", strings.Join(none, ", "))
	}
	if !fits {
		return fmt.Errorf("no host of the stack fits %s together", choice)
	}
	return nil
}

// leaveUnchosen tells that a unit without any chosen host, which cannot be planned yet, is left
// out.
func (s source) leaveUnchosen(stdout io.Writer) int {
	return printTo(stdout, "Left out: "+s.noHost()+".\n")
}

func (s source) noHost() string { return "no host of this unit fits " + s.options.Choice.String() }
