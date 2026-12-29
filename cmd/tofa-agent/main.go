// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Command tofa-agent reads and changes the resources of the machine
// it runs on. The tofa command copies it there and drives it.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"

	"github.com/opentofa/opentofa/internal/agent"
)

func main() {
	root := flag.String("root", "/", "directory the resources are under")
	guard := flag.String("guard", "", "directory of the change to undo without a confirmation")
	restarted := flag.Bool("restarted", false, "the machine restarted before the confirmation")
	flag.Parse()

	if *guard != "" {
		wait := agent.Guard
		if *restarted {
			wait = agent.Restarted
		}
		if err := wait(*guard); err != nil {
			fmt.Fprintf(os.Stderr, "tofa-agent: %s\n", err)
			os.Exit(1)
		}
		return
	}

	server := &agent.Server{Root: *root}
	if os.Geteuid() != 0 {
		server.Elevate = func() (*agent.Client, error) { return elevate(*root) }
	}
	err := server.Serve(os.Stdin, os.Stdout)
	_ = server.Close()
	if err != nil {
		fmt.Fprintf(os.Stderr, "tofa-agent: %s\n", err)
		os.Exit(1)
	}
}

// elevate starts this program again as root. sudo must not ask for a
// password: nobody could answer.
func elevate(root string) (*agent.Client, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	process, err := agent.Start(exec.Command("sudo", "-n", "--", program, "--root", root))
	if err != nil {
		return nil, err
	}
	return process.Client()
}
