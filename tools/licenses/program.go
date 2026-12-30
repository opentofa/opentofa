// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
)

// goPackage is what go list tells of a package.
type goPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *struct {
		Path, Version, Dir string
		Main               bool
	}
	GoFiles, SFiles, HFiles, EmbedFiles, SysoFiles []string
}

// inventory is the code of others found in the programs.
type inventory struct {
	programs   []string
	components map[string]*component
}

// add reads a program, then those that it embeds, compressed with gzip.
func (l *inventory) add(program []byte) error {
	info, err := buildinfo.Read(bytes.NewReader(program))
	if err != nil {
		return err
	}
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	name := fmt.Sprintf("%s %s/%s", path.Base(info.Path), settings["GOOS"], settings["GOARCH"])
	l.programs = append(l.programs, name)

	packages, err := listPackages(info, settings)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err := sameModules(info, packages); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	var errs []error
	for _, pkg := range packages {
		if len(pkg.SysoFiles) > 0 {
			errs = append(errs, fmt.Errorf("%s has compiled code, whose licence is unknown", pkg.ImportPath))
		}
		if err := l.addPackage(pkg, name, info, settings["vcs.revision"]); err != nil {
			errs = append(errs, err)
		}
		for _, file := range pkg.EmbedFiles {
			if !strings.HasSuffix(file, ".gz") {
				continue
			}
			embedded, err := decompress(filepath.Join(pkg.Dir, file))
			if err == nil {
				err = l.add(embedded)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s, embedded in %s: %w", file, name, err))
			}
		}
	}
	return errors.Join(errs...)
}

// listPackages lists the packages of a program for the platform and with the
// settings it was built with.
func listPackages(info *debug.BuildInfo, settings map[string]string) ([]goPackage, error) {
	version, err := goCommand(nil, "env", "GOVERSION")
	if err != nil {
		return nil, err
	}
	// What follows the number are the experiments, which depend on the platform.
	got, _, _ := strings.Cut(strings.TrimSpace(string(version)), "-X:")
	if want, _, _ := strings.Cut(info.GoVersion, "-X:"); got != want {
		return nil, fmt.Errorf("built with %s, but go is %s", info.GoVersion, got)
	}
	var env []string
	for key, value := range settings {
		if key == "CGO_ENABLED" || strings.HasPrefix(key, "GO") {
			env = append(env, key+"="+value)
		}
	}
	fields := "ImportPath,Dir,Standard,Module,GoFiles,SFiles,HFiles,EmbedFiles,SysoFiles"
	out, err := goCommand(env, "list", "-deps", "-tags="+settings["-tags"], "-json="+fields, info.Path)
	if err != nil {
		return nil, err
	}
	var packages []goPackage
	for decoder := json.NewDecoder(bytes.NewReader(out)); ; {
		var pkg goPackage
		if err := decoder.Decode(&pkg); errors.Is(err, io.EOF) {
			return packages, nil
		} else if err != nil {
			return nil, err
		}
		packages = append(packages, pkg)
	}
}

// sameModules checks that the packages come from the modules recorded in the
// program: the sources may have changed since it was built.
func sameModules(info *debug.BuildInfo, packages []goPackage) error {
	var built, listed []string
	for _, module := range info.Deps {
		if module.Replace != nil {
			return fmt.Errorf("%s is replaced, which is not supported", module.Path)
		}
		built = append(built, module.Path+"@"+module.Version)
	}
	for _, pkg := range packages {
		if pkg.Module != nil && !pkg.Module.Main {
			listed = append(listed, pkg.Module.Path+"@"+pkg.Module.Version)
		}
	}
	slices.Sort(built)
	slices.Sort(listed)
	listed = slices.Compact(listed)
	if !slices.Equal(built, listed) {
		return fmt.Errorf("the program was not built from these sources: it has the modules %v, they have %v", built, listed)
	}
	return nil
}

func decompress(file string) ([]byte, error) {
	compressed, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = compressed.Close() }()
	reader, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}

// goCommand runs go without letting it download anything.
func goCommand(env []string, args ...string) ([]byte, error) {
	command := exec.Command("go", args...)
	command.Env = append(append(os.Environ(), "GOPROXY=off"), env...)
	var stderr strings.Builder
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", args[0], err, stderr.String())
	}
	return out, nil
}
