// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

// Command tofa-agent reads and changes the resources of the machine
// it runs on. The tofa command copies it there and drives it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/opentofa/opentofa/internal/agent"
)

func main() {
	root := flag.String("root", "/", "directory the resources are under")
	guard := flag.String("guard", "", "directory of the change to undo without a confirmation")
	restarted := flag.Bool("restarted", false, "the machine restarted before the confirmation")
	provider := flag.Bool("provider", false, "run the provider that the input holds")
	privileged := flag.Bool("privileged", false, "run the provider as root")
	flag.Parse()

	if *provider {
		if err := provide(*privileged); err != nil {
			fmt.Fprintf(os.Stderr, "tofa-agent: %s\n", err)
			os.Exit(1)
		}
		return
	}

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

// provide runs the provider that the input holds, in a directory next to this
// program that is deleted at the end.
func provide(privileged bool) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if privileged && os.Geteuid() != 0 {
		sudo, err := exec.LookPath("sudo")
		if err != nil {
			return err
		}
		return syscall.Exec(sudo, []string{"sudo", "-n", "--", program, "--provider"}, os.Environ())
	}
	// The user could not delete what root leaves in a directory of root.
	directory, err := os.MkdirTemp(filepath.Dir(program), "provider-")
	if err != nil {
		return err
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-signals
		// The provider ends with this process.
		_ = os.RemoveAll(directory)
		os.Exit(1)
	}()
	// A write that nobody reads only fails: there is still something to delete.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return errors.Join(agent.Provide(directory, os.Stdin, os.Stdout, os.Stderr), os.RemoveAll(directory))
}
