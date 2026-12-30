// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	mitHeader = "// SPDX-License-Identifier: MIT\n\n"
	mplHeader = "// Copyright Someone 2020\n// SPDX-License-Identifier: MPL-2.0\n\n"
	// sun is a licence that only the comment of a source has.
	sun = `// The code below comes from elsewhere, with this notice:
//
// ====================================================
// Copyright (C) 2004 by Sun Microsystems, Inc. All rights reserved.
//
// Permission to use, copy, modify, and distribute this
// software is freely granted, provided that this notice
// is preserved.
// ====================================================
//
// It adds numbers.
`
)

// project is a module with two commands, app that embeds agent, and the module
// example.com/Dep that app uses.
type project struct {
	app, dep map[string]string
	noVCS    bool
	// change is made to the sources after the build.
	change func(t *testing.T)
}

func newProject(t *testing.T) *project {
	t.Helper()
	mit, mpl := read(t, "../../LICENSE"), read(t, "../../internal/provider/tfplugin5/LICENSE")
	return &project{
		app: map[string]string{
			"go.mod":            "module example.com/app\n\ngo 1.27\n\nrequire example.com/Dep v1.0.0\n",
			"LICENSE":           mit,
			"cmd/app/main.go":   mitHeader + "package main\n\nimport (\n\t_ \"embed\"\n\n\t\"example.com/Dep\"\n\t\"example.com/Dep/sub\"\n\t\"example.com/app/copied\"\n)\n\n//go:embed agent.gz\nvar agent []byte\n\nfunc main() { println(dep.Add(sub.One, copied.One), len(agent)) }\n",
			"cmd/agent/main.go": mitHeader + "package main\n\nfunc main() { println() }\n",
			"copied/copied.go":  mplHeader + "package copied\n\nvar One = 1\n",
			"copied/LICENSE":    mpl,
		},
		dep: map[string]string{
			"go.mod":              "module example.com/Dep\n\ngo 1.27\n",
			"LICENSE":             strings.Replace(mit, "2026 Chris", "2019 Dep Authors", 1),
			"NOTICE":              "Dep has a notice.\n",
			"dep.go":              "package dep\n\n" + sun + "func Add(a, b int) int { return a + b }\n",
			"sub/sub.go":          "package sub\n\nvar One = 1\n",
			"sub/LICENSE":         mpl,
			"testdata/LICENSE":    "Not a licence.\n",
			".github/LICENSE.txt": "Not a licence.\n",
			"license.go":          "package dep\n",
		},
	}
}

// build builds app, and leaves the test in the directory of its module.
func (p *project) build(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	proxy := filepath.Join(dir, "proxy", "example.com", "!dep", "@v")
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, name := range slices.Sorted(maps.Keys(p.dep)) {
		file, err := writer.Create("example.com/Dep@v1.0.0/" + name)
		check(t, err)
		_, err = file.Write([]byte(p.dep[name]))
		check(t, err)
	}
	check(t, writer.Close())
	write(t, filepath.Join(proxy, "v1.0.0.zip"), archive.String())
	write(t, filepath.Join(proxy, "v1.0.0.mod"), p.dep["go.mod"])
	write(t, filepath.Join(proxy, "v1.0.0.info"), `{"Version":"v1.0.0"}`)
	write(t, filepath.Join(proxy, "list"), "v1.0.0\n")

	app := filepath.Join(dir, "app")
	for name, content := range p.app {
		write(t, filepath.Join(app, name), content)
	}
	t.Chdir(app)
	for key, value := range map[string]string{
		"CGO_ENABLED": "0", "GOFLAGS": "-modcacherw", "GOWORK": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local",
		"GOPROXY": "file://" + filepath.Join(dir, "proxy"), "GOMODCACHE": filepath.Join(dir, "cache"),
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
	} {
		t.Setenv(key, value)
	}
	if _, ok := p.app["cmd/app/agent.gz"]; !ok {
		command(t, "go", "build", "-buildvcs=false", "-o", "../agent", "./cmd/agent")
		var compressed bytes.Buffer
		zipped := gzip.NewWriter(&compressed)
		_, err := zipped.Write([]byte(read(t, "../agent")))
		check(t, err)
		check(t, zipped.Close())
		write(t, "cmd/app/agent.gz", compressed.String())
	}
	command(t, "go", "mod", "tidy")
	vcs := "-buildvcs=false"
	if !p.noVCS {
		vcs = "-buildvcs=true"
		command(t, "git", "init", "--quiet")
		command(t, "git", "add", ".")
		command(t, "git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--quiet", "--message=test")
	}
	program := filepath.Join(dir, "program")
	command(t, "go", "build", vcs, "-trimpath", "-ldflags=-s -w", "-o", program, "./cmd/app")
	if p.change != nil {
		p.change(t)
	}
	return program
}

func TestLicensesOfAProgram(t *testing.T) {
	p := newProject(t)
	program := p.build(t)
	file := filepath.Join(t.TempDir(), "new", "THIRD_PARTY_LICENSES")
	check(t, run(program, file))
	got := read(t, file)

	head, _, _ := strings.Cut(got, rule)
	platform := strings.TrimSpace(command(t, "go", "env", "GOOS")) + "/" + strings.TrimSpace(command(t, "go", "env", "GOARCH"))
	revision := strings.TrimSpace(command(t, "git", "rev-parse", "HEAD"))
	for _, want := range []string{
		"\nPrograms:\n  app " + platform + "\n  agent " + platform + "\n",
		"\nexample.com/Dep v1.0.0\n  License: MIT AND MPL-2.0 AND SunPro\n",
		"\n  Source:  https://proxy.golang.org/example.com/!dep/@v/v1.0.0.zip\n  In:      app " + platform + "\n",
		"\nexample.com/app/copied\n  License: MPL-2.0\n",
		"\n  Source:  https://example.com/app/tree/" + revision + "/copied\n",
		"\n  In:      app " + platform + ", agent " + platform + "\n",
	} {
		if !strings.Contains(head, want) {
			t.Errorf("got\n%s\nwant it to contain %q", head, want)
		}
	}
	if !regexp.MustCompile(`(?m)^Go standard library 1\.\S+\n  License: .*BSD-3-Clause`).MatchString(head) {
		t.Errorf("got\n%s\nwant the standard library", head)
	}
	for _, want := range []string{"2019 Dep Authors", "Dep has a notice.", "Copyright 2009 The Go Authors.\n", "Copyright (C) 2004 by Sun Microsystems", tidy(p.app["copied/LICENSE"])} {
		if strings.Count(got, want) != 1 {
			t.Errorf("got %d times %.60q, want it once", strings.Count(got, want), want)
		}
	}
	for _, unwanted := range []string{"Not a licence", "It adds numbers", "example.com/app/cmd"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("got %q in the licences", unwanted)
		}
	}
	check(t, run(program, file))
	if read(t, file) != got {
		t.Error("the same program gave another file")
	}
}

func TestRefusedLicenses(t *testing.T) {
	const sell = "You may use this code, but not sell it.\n"
	cases := map[string]struct {
		edit func(p *project)
		want string
	}{
		"no licence": {
			func(p *project) { delete(p.dep, "LICENSE"); delete(p.dep, "sub/LICENSE") },
			"example.com/Dep v1.0.0: no licence found in ",
		},
		"licence of a subdirectory only": {
			func(p *project) { delete(p.dep, "LICENSE") },
			"example.com/Dep v1.0.0: no licence found in ",
		},
		"patents without a licence": {
			func(p *project) {
				delete(p.dep, "LICENSE")
				root, _ := goCommand(nil, "env", "GOROOT")
				patents, _ := os.ReadFile(filepath.Join(strings.TrimSpace(string(root)), "src/vendor/golang.org/x/sys/PATENTS"))
				p.dep["PATENTS"] = string(patents)
			},
			"example.com/Dep v1.0.0: no licence found in ",
		},
		"unknown licence": {
			func(p *project) { p.dep["LICENSE"] = sell },
			"example.com/Dep v1.0.0: the text of LICENSE is not an accepted licence; read it and, if its terms suit this project, add its fingerprint " + fingerprint(sell),
		},
		"known licence with a condition more": {
			func(p *project) { p.dep["LICENSE"] += sell },
			"the text of LICENSE is not an accepted licence",
		},
		"unknown licence of a subdirectory": {
			func(p *project) { p.dep["sub/COPYING"] = sell },
			"the text of sub/COPYING is not an accepted licence",
		},
		"unknown licence in a source": {
			func(p *project) {
				p.dep["dep.go"] = strings.Replace(p.dep["dep.go"], "is preserved", "is preserved and nothing is sold", 1)
			},
			"the text of example.com/Dep/dep.go is not an accepted licence",
		},
		"identifier of another licence": {
			func(p *project) {
				p.dep["sub/sub.go"] = "// SPDX-License-Identifier: GPL-3.0-only\n\n" + p.dep["sub/sub.go"]
			},
			"a file of example.com/Dep/sub is under GPL-3.0-only, a licence whose text was not found",
		},
		"copied code without its licence": {
			func(p *project) { delete(p.app, "copied/LICENSE") },
			"example.com/app/copied: no licence found in ",
		},
		"copied code without a commit": {
			func(p *project) { p.noVCS = true },
			"example.com/app/copied is copied code, and the program does not tell its commit",
		},
		"embedded file that is not a program": {
			func(p *project) { p.app["cmd/app/agent.gz"] = "agent" },
			"agent.gz, embedded in app ",
		},
		"sources changed since the build": {
			func(p *project) {
				p.change = func(t *testing.T) {
					write(t, "cmd/app/main.go", mitHeader+"package main\n\nfunc main() {}\n")
				}
			},
			"the program was not built from these sources",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := newProject(t)
			c.edit(p)
			program := p.build(t)
			file := filepath.Join(t.TempDir(), "THIRD_PARTY_LICENSES")
			write(t, file, "of a former run")
			err := run(program, file)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Errorf("got %v, want no file", err)
			}
		})
	}
}

func TestFingerprint(t *testing.T) {
	const text = "Copyright (c) 2019 Someone\n\nYou may copy this,\nand change it.\n"
	cases := map[string]struct {
		text string
		same bool
	}{
		"other holder":                {"Copyright 2020, 2026 Another, Inc. All rights reserved.\n\nYou may copy this,\nand change it.\n", true},
		"other lines":                 {"Copyright (c) 2019 Someone\r\n\r\n  You may copy\r\n  this, and change it.", true},
		"other terms":                 {strings.Replace(text, "and", "but not", 1), false},
		"terms beside the holder":     {strings.Replace(text, "Someone", "Someone, not to be used in a product", 1), false},
		"terms that speak of holders": {text + "The copyright 2019 notice must stay.\n", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := fingerprint(c.text) == fingerprint(text); got != c.same {
				t.Errorf("got the same fingerprint: %v, want %v", got, c.same)
			}
		})
	}
}

func TestNoticeOfAComment(t *testing.T) {
	const notice = "Copyright 2001 Someone\n\nPermission is granted to copy this.\n\nThere is no warranty."
	cases := map[string]struct{ source, want string }{
		"lines":                 {"package a\n\n// Before.\n//\n// Copyright 2001 Someone\n//\n// Permission is granted to copy this.\n//\n// There is no warranty.\n//\n// After.\nfunc a() {}\n", notice},
		"block":                 {"/*\n * Before.\n *\n * Copyright 2001 Someone\n *\n * Permission is granted to copy this.\n *\n * There is no warranty.\n */\npackage a\n", notice},
		"licence elsewhere":     {"// Copyright 2009 The Go Authors. All rights reserved.\n// Use of this source code is governed by a BSD-style\n// license that can be found in the LICENSE file.\n", ""},
		"text of the program":   {"const a = `\nCopyright 2001 Someone\nPermission is granted to copy this.\n`\n", ""},
		"notices of two blocks": {"// Copyright 2001 Someone\n\n// Permission is needed here.\n", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, comment := range comments(c.source) {
				if notice := noticeOf(comment); notice != "" {
					got = append(got, notice)
				}
			}
			if strings.Join(got, "|") != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, file string) string {
	t.Helper()
	content, err := os.ReadFile(file)
	check(t, err)
	return string(content)
}

func write(t *testing.T, file, content string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(file), 0o755))
	check(t, os.WriteFile(file, []byte(content), 0o644))
}

func command(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}
