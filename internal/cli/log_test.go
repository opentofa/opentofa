// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/provider/providertest"
	"github.com/opentofa/opentofa/internal/state/statetest"
	"github.com/opentofa/opentofa/internal/transport/transporttest"
)

func TestLogOfACommand(t *testing.T) {
	dir := configure(t, "variable \"password\" {}\n")
	arguments := []string{"validate", "-var", "password=a secret", dir}
	stdout, stderr := run(t, ExitOK, "", arguments...)
	if stderr != "" {
		t.Errorf("got %q, want no log", stderr)
	}
	t.Setenv("TOFA_LOG", "info")
	same, stderr := run(t, ExitOK, "", arguments...)
	if same != stdout {
		t.Errorf("got %q, want %q", same, stdout)
	}
	wantContains(t, stderr, `level=INFO msg="command started" from=core command=validate version=`)
	wantContains(t, stderr, `msg="command ended" from=core command=validate code=0 seconds=`)
	if strings.Contains(stderr, "secret") {
		t.Errorf("got a value in %q", stderr)
	}
	t.Setenv("TOFA_LOG", "all")
	stdout, stderr = run(t, ExitUsage, "", arguments...)
	if want := "tofa: TOFA_LOG is \"all\": the levels are trace, debug, info, warn, error and off\n"; stdout != "" || stderr != want {
		t.Errorf("got %q and %q, want %q", stdout, stderr, want)
	}
}

// TestLogOfAnApply looks for all that tofa hides elsewhere in its most detailed logs.
func TestLogOfAnApply(t *testing.T) {
	transporttest.Install(t)
	agents = transporttest.Agents(t)
	t.Cleanup(func() { agents = nil })
	server := statetest.New(t)
	path := filepath.Join(t.TempDir(), "file")
	dir := configure(t, bucketInClear(server)+fmt.Sprintf(`providers {
  test = { source = "./terraform-provider-test" }
}
variable "password" {
  type      = string
  sensitive = true
}
host "web" { address = "web" }
provider "test" { dir = %q }
resource "test_thing" "a" { name = "a" }
resource "file" "secret" {
  host    = host.web
  path    = %q
  content = var.password
}
`, t.TempDir(), path))
	providertest.Link(t, dir)
	t.Setenv("TOFA_LOG", "trace")
	var logs strings.Builder
	command := func(arguments ...string) {
		t.Helper()
		_, stderr := run(t, ExitOK, "", append([]string{"-chdir=" + dir}, append(arguments, "-var", "password=hunter2")...)...)
		logs.WriteString(stderr)
	}
	command("apply", "-auto-approve")
	command("destroy", "-auto-approve")
	got := logs.String()
	program := filepath.Base(providertest.Program(t))
	for _, want := range []string{
		`msg="state locked" from=core lock="s3://`,
		`msg="request to the bucket" from=core request=put place="s3://`,
		`msg="state written" from=core place="s3://`,
		`msg="node of the graph" from=core rank=`,
		`node=file.secret after="host.web var.password"`,
		`msg="connecting to a machine" from=core machine=web command="ssh `,
		`msg="machine reached" from=core machine=web seconds=`,
		`msg="agent answered" from=core machine=web operation=write type=file`,
		`msg="provider started" from=core provider=` + program + ` machine=local protocol=5`,
		`msg="provider called" from=core provider=` + program + ` call=ApplyResourceChange type=test_thing code=OK diagnostics=0 seconds=`,
		`msg="change applied" from=core address=file.secret action=create host=web failed=false`,
		`msg="change applied" from=core address=test_thing.a action=delete`,
		`msg="state unlocked"`,
	} {
		wantContains(t, got, want)
	}
	for name, secret := range map[string]string{
		"the value":               "hunter2",
		"its sum":                 fmt.Sprintf("%x", sha256.Sum256([]byte("hunter2"))),
		"the one of the provider": "secret of a",
		"the credentials":         os.Getenv("AWS_SECRET_ACCESS_KEY"),
	} {
		if strings.Contains(got, secret) {
			t.Errorf("the logs have %s, %q", name, secret)
		}
	}
}

func TestLogOfAnImport(t *testing.T) {
	dir := configure(t, `providers {
  test = { source = "./terraform-provider-test" }
}
provider "test" { dir = "`+t.TempDir()+`" }
resource "test_thing" "a" { name = "a" }
`)
	providertest.Link(t, dir)
	t.Setenv("TOFA_LOG", "trace")
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "import", "test_thing.a", "id-of-the-object")
	logs := ""
	for line := range strings.Lines(stderr) {
		if strings.HasPrefix(line, "time=") {
			logs += line
		}
	}
	wantContains(t, logs, "call=ImportResourceState type=test_thing")
	if strings.Contains(logs, "id-of-the-object") {
		t.Errorf("got the ID in %q", logs)
	}
}

// TestLogsOfTheProviders gets the logs of a provider that runs on this computer, to
// check what is declared, then on a machine.
func TestLogsOfTheProviders(t *testing.T) {
	ssh := transporttest.Install(t)
	agents = transporttest.Agents(t)
	t.Cleanup(func() { agents = nil })
	dir := configure(t, fmt.Sprintf(`providers {
  test = { source = "./terraform-provider-test" }
}
host "web" { address = "web" }
provider "test" {
  run_on = host.web
  dir    = %q
}
resource "test_thing" "a" { name = "a" }
`, t.TempDir()))
	program := "#!/bin/sh\necho \"level $TF_LOG\" >&2\nexec '" + providertest.Program(t) + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "terraform-provider-test"), []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	_, quiet := run(t, ExitOK, "", "-chdir="+dir, "plan")

	file := filepath.Join(t.TempDir(), "log")
	t.Setenv("TOFA_LOG_FILE", file)
	t.Setenv("TOFA_LOG_PROVIDER", "debug")
	if _, stderr := run(t, ExitOK, "", "-chdir="+dir, "plan"); stderr != quiet {
		t.Errorf("got %q, want %q", stderr, quiet)
	}
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := string(text)
	for _, want := range []string{
		"level=DEBUG msg=\"level DEBUG\" from=provider provider=terraform-provider-test\n",
		"level=DEBUG msg=\"level DEBUG\" from=provider provider=terraform-provider-test machine=web\n",
		// The library of the providers wrote it.
		"level=DEBUG msg=\"plugin address\" from=provider provider=terraform-provider-test machine=web fields.",
	} {
		wantContains(t, got, want)
	}
	if strings.Contains(got, "from=core") {
		t.Errorf("got the logs of tofa in %q", got)
	}
	ssh.WantNothingLeft(t, 2)
}
