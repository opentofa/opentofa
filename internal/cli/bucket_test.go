// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/state/statetest"
)

func stateBlock(server *statetest.Server) string {
	bucket := server.Bucket("web")
	return fmt.Sprintf("state \"s3\" {\n  bucket = %q\n  path = %q\n  region = %q\n  endpoint = %q\n}\n", bucket.Bucket, bucket.Path, bucket.Region, bucket.Endpoint)
}

// rewrite replaces a configuration, or adds to it.
func rewrite(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStateInABucket(t *testing.T) {
	server := statetest.New(t)
	path := filepath.Join(t.TempDir(), "motd")
	text := stateBlock(server) + fmt.Sprintf("host \"me\" { connection = \"local\" }\n"+
		"resource \"file\" \"motd\" {\n  host = host.me\n  path = %q\n  content = \"hello\\n\"\n}\noutput \"path\" { value = file.motd.path }\n", path)
	first, second := configure(t, text), configure(t, text)
	run(t, ExitOK, "", "-chdir="+first, "apply", "-auto-approve")
	entries, err := os.ReadDir(filepath.Join(first, ".tofa"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if name := entry.Name(); name != "lock" && name != "bucket.json" {
			t.Errorf("%s is on this computer", name)
		}
	}

	stdout, _ := run(t, ExitOK, "", "-chdir="+second, "plan")
	wantContains(t, stdout, "No changes")
	stdout, _ = run(t, ExitOK, "", "-chdir="+second, "output", "-raw", "path")
	wantContains(t, stdout, path)
	stdout, _ = run(t, ExitOK, "", "-chdir="+second, "show", "-json")
	wantContains(t, stdout, "\"file.motd\"")
	run(t, ExitOK, "", "validate", second)
	run(t, ExitOK, "", "-chdir="+second, "destroy", "-auto-approve")
	stdout, _ = run(t, ExitOK, "", "-chdir="+first, "plan")
	wantContains(t, stdout, "Plan: 1 to create.")
}

func TestMigrate(t *testing.T) {
	server := statetest.New(t)
	dir, _ := managed(t)
	run(t, ExitOK, "", "-chdir="+dir, "apply", "-auto-approve")
	content, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	local := string(content)

	for _, text := range []string{stateBlock(server) + local, local} {
		rewrite(t, dir, text)
		for _, command := range [][]string{{"plan"}, {"apply", "-auto-approve"}, {"destroy", "-auto-approve"}, {"show", "-json"}, {"output"}, {"state", "rm", "file.motd"}} {
			_, stderr := run(t, ExitError, "", append([]string{"-chdir=" + dir}, command...)...)
			wantContains(t, stderr, "tofa init -migrate-state")
		}
		stdout, _ := run(t, ExitOK, "", "-chdir="+dir, "init", "-migrate-state")
		wantContains(t, stdout, "The state was ")
		stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "plan")
		wantContains(t, stdout, "No changes")
		stdout, _ = run(t, ExitOK, "", "-chdir="+dir, "init", "-migrate-state")
		wantContains(t, stdout, "it is not moved")
	}
}

func TestPushAndUnlock(t *testing.T) {
	server := statetest.New(t)
	dir, path := managed(t)
	content, err := os.ReadFile(filepath.Join(dir, "main.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	rewrite(t, dir, stateBlock(server)+string(content))
	// The network is lost at the end, once the file is there.
	server.Answers(func(*http.Request, string) statetest.Answer {
		if _, err := os.Stat(path); err == nil {
			return statetest.Down
		}
		return statetest.Normal
	})
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "apply", "-auto-approve")
	wantContains(t, stderr, "send it with tofa push")
	server.Answers(nil)
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "plan")
	wantContains(t, stderr, "tofa push")

	other := configure(t, stateBlock(server)+string(content))
	_, stderr = run(t, ExitError, "", "-chdir="+other, "apply", "-auto-approve")
	wantContains(t, stderr, "is locked by ")
	id := regexp.MustCompile(`tofa force-unlock (\w+)`).FindStringSubmatch(stderr)
	if id == nil {
		t.Fatalf("got %q, want how to unlock", stderr)
	}
	run(t, ExitError, "", "-chdir="+other, "force-unlock", "-force", "another")
	stdout, _ := run(t, ExitError, "no\n", "-chdir="+other, "force-unlock", id[1])
	wantContains(t, stdout, "The state is still locked.")
	run(t, ExitError, "", "-chdir="+other, "apply", "-auto-approve")
	run(t, ExitError, "", "-chdir="+other, "force-unlock", "-force", "another")
	run(t, ExitOK, "yes\n", "-chdir="+other, "force-unlock", id[1])
	_, stderr = run(t, ExitError, "", "-chdir="+other, "force-unlock", "-force", id[1])
	wantContains(t, stderr, "is not locked")

	run(t, ExitOK, "", "-chdir="+dir, "push")
	stdout, _ = run(t, ExitOK, "", "-chdir="+other, "plan")
	wantContains(t, stdout, "No changes")
	run(t, ExitError, "", "-chdir="+dir, "push")
	run(t, ExitError, "", "force-unlock", "-force")
	run(t, ExitError, "", "force-unlock", "-force", "a", dir, "b")
}

func TestLocalStateHasNothingToPushOrUnlock(t *testing.T) {
	dir, _ := managed(t)
	for _, args := range [][]string{{"-chdir=" + dir, "push"}, {"-chdir=" + dir, "force-unlock", "-force", "a"}} {
		_, stderr := run(t, ExitError, "", args...)
		wantContains(t, stderr, "on this computer")
	}
	if _, err := os.Stat(filepath.Join(dir, ".tofa")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("got %v, want nothing created", err)
	}
}

func TestBucketErrorsShowNoSecret(t *testing.T) {
	server := statetest.New(t)
	dir := configure(t, stateBlock(server))
	server.Always(statetest.Denied)
	_, stderr := run(t, ExitError, "", "-chdir="+dir, "plan")
	wantContains(t, stderr, "the server answers 403")
	if strings.Contains(stderr, "not-a-secret") || strings.Contains(stderr, "Credential") {
		t.Errorf("got %q, want no credentials", stderr)
	}
	rewrite(t, dir, "\nstate \"consul\" {}\n")
	_, stderr = run(t, ExitError, "", "-chdir="+dir, "show", "-json")
	wantContains(t, stderr, "main.hcl line 2")
}
