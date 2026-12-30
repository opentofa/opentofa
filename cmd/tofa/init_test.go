// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"encoding/pem"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/opentofa/opentofa/internal/module/moduletest"
	"github.com/opentofa/opentofa/internal/provider/registry"
	"github.com/opentofa/opentofa/internal/provider/registry/registrytest"
)

// TestInterruptionOfInit interrupts the command during a download: nothing is
// left of it.
func TestInterruptionOfInit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the certificate of the registry is given with SSL_CERT_FILE")
	}
	server := registrytest.NewServer(t)
	release := registrytest.Release{
		Name: "org/test", Version: "1.0.0", Platforms: []string{registry.ThisPlatform.String()}, Program: []byte("program"), Key: registrytest.NewKey(t, time.Hour, 0),
	}
	server.Publish(release)
	downloading := make(chan struct{})
	server.Handle(release.Path(registry.ThisPlatform.String()), func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("PK"))
		_ = http.NewResponseController(w).Flush()
		close(downloading)
		<-r.Context().Done()
	})
	dir, cache, certificate := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "certificate.pem")
	if err := os.WriteFile(certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate()}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(`providers { test = { source = "`+server.Host()+`/org/test" } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	command := exec.Command(build(t), "-chdir="+dir, "init")
	command.Env = append(os.Environ(), "SSL_CERT_FILE="+certificate, registry.CacheVariable+"="+cache, "TOFA_CREDENTIALS_FILE="+filepath.Join(cache, "credentials.json"))
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-downloading:
	case <-time.After(20 * time.Second):
		_ = command.Process.Kill()
		_ = command.Wait()
		t.Fatalf("nothing was downloaded: %s", output.String())
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err == nil || command.ProcessState.ExitCode() != 1 {
		t.Errorf("got %v, want the exit code 1", err)
	}
	for _, root := range []string{dir, cache} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && (strings.Contains(path, ".tmp") || !entry.IsDir() && entry.Name() != "main.hcl") {
				t.Errorf("%s is left", path)
			}
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
}

// TestInterruptionOfAModule interrupts the command while git gets a module: git
// stops too, and nothing is left.
func TestInterruptionOfAModule(t *testing.T) {
	server := moduletest.NewServer(t)
	repository := server.Repository("org/modules")
	repository.Ref("refs/tags/v1.0.0", repository.Commit(map[string]string{"main.hcl": ""}, nil))
	downloading, stopped := make(chan struct{}), make(chan struct{})
	server.Handle("/org/modules/git-upload-pack", func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Header.Get("Git-Protocol") == "version=2" {
			close(downloading)
			<-r.Context().Done()
			close(stopped)
		}
	})
	dir, cache := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(`module "m" { source = "github.com/org/modules?ref=v1.0.0" }`), 0o600); err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	command := exec.Command(build(t), "-chdir="+dir, "init")
	command.Env = append(os.Environ(), registry.CacheVariable+"="+cache, "TOFA_CREDENTIALS_FILE="+filepath.Join(cache, "credentials.json"))
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	wait := func(what <-chan struct{}, problem string) {
		t.Helper()
		select {
		case <-what:
		case <-time.After(20 * time.Second):
			_ = command.Process.Kill()
			t.Fatalf("%s: %s", problem, output.String())
		}
	}
	wait(downloading, "nothing was asked")
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err == nil || command.ProcessState.ExitCode() != 1 {
		t.Errorf("got %v, want the exit code 1", err)
	}
	wait(stopped, "git still runs")
	for _, root := range []string{dir, cache} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && (strings.Contains(path, ".tmp") || !entry.IsDir() && entry.Name() != "main.hcl") {
				t.Errorf("%s is left", path)
			}
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
}
