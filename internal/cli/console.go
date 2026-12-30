// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// console shows the values of expressions, one after the other. It changes nothing, not
// even the state, which it does not lock.
func console(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("console")
	sshConfig := addSSHConfig(flags)
	from, code, ok := parseSource(flags, args, stderr)
	if !ok {
		return code
	}
	from, err := one(from)
	if err == nil {
		err = from.fill()
	}
	if err != nil {
		return failure(stderr, err)
	}
	from.sshConfig = *sshConfig
	recorded, err := readState(from)
	if err != nil {
		return failure(stderr, err)
	}
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	engine.Recall(recorded)
	engine.ReadRemoteStates(remoteOutputs)
	connector := from.connector()
	engine.OpenTunnels(connector.Tunnel)
	engine.SendProviders(connector.Send, progressOf(stderr))
	configuration, diags := from.load(engine)
	if code := report(stderr, configuration, diags); code != ExitOK {
		return code
	}
	for _, name := range configuration.Unset {
		if code := printTo(stderr, paint(stderr, yellow, "Warning:")+" var."+name+" has no value: give one with -var\n"); code != ExitOK {
			return code
		}
	}
	return answer(configuration, stdin, stdout, stderr)
}

// answer evaluates the expressions of the input. Without a terminal, the first mistake
// is the last one.
func answer(configuration *config.Config, stdin io.Reader, stdout, stderr io.Writer) int {
	asks := isTerminal(stdin)
	shows := plan.ShowValue
	if viewOf(stdout).sensitive {
		shows = plan.ShowWhole
	}
	prompt := func(text string) {
		if asks {
			_ = printTo(stderr, text)
		}
	}
	lines := bufio.NewReader(stdin)
	text := ""
	for number := 1; ; {
		if text == "" {
			prompt("> ")
		} else {
			prompt(": ")
		}
		line, err := lines.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return failure(stderr, err)
		}
		last := err != nil
		text += line
		if strings.TrimSpace(text) == "exit" {
			return ExitOK
		}
		if !last && config.Unclosed(text) {
			continue
		}
		if strings.TrimSpace(text) != "" {
			value, diags := configuration.Evaluate(fmt.Sprintf("<expression %d>", number), strings.TrimRight(text, "\n"))
			if code := report(stderr, configuration, diags); code != ExitOK {
				if !asks {
					return code
				}
			} else if code := printTo(stdout, shows(value)+"\n"); code != ExitOK {
				return code
			}
			number++
		}
		if text = ""; last {
			prompt("\n")
			return ExitOK
		}
	}
}
