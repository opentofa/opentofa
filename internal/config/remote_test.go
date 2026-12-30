// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/opentofa/opentofa/internal/module"
	"github.com/opentofa/opentofa/internal/module/moduletest"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// distant is a repository of modules, and a configuration that trusts its key.
type distant struct {
	*testing.T
	server     *moduletest.Server
	repository *moduletest.Repository
	key        *moduletest.SSH
	dir        string
}

const (
	trusting = "trust \"github.com/org\" { keys = [\"./key.pub\"] }\n"
	calling  = "module \"m\" {\n  source  = \"github.com/org/modules//m\"\n  version = \"~> 1.0\"\n}\n"
)

func newDistant(t *testing.T) *distant {
	t.Helper()
	r := &distant{T: t, server: moduletest.NewServer(t), key: moduletest.NewSSH(t), dir: t.TempDir()}
	r.repository = r.server.Repository("org/modules")
	t.Setenv(registry.CacheVariable, t.TempDir())
	r.write("key.pub", r.key.Public())
	return r
}

func (r *distant) write(path, text string) {
	r.Helper()
	path = filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.Fatal(err)
	}
}

func (r *distant) publish(tag string, files map[string]string) {
	r.Helper()
	r.repository.Tag(tag, r.repository.Commit(files, nil), r.key)
}

// init installs what the configuration needs, as tofa init does.
func (r *distant) init() (*Requirements, hcl.Diagnostics) {
	r.Helper()
	var required *Requirements
	var diags hcl.Diagnostics
	err := registry.Update(r.Context(), r.dir, func(locked *registry.Locked) error {
		installer := module.NewInstaller(r.Context(), locked.Modules, func(string) {})
		required, diags = ReadRequirements(r.dir, nil, installer)
		locked.Modules = installer.Locks()
		return nil
	})
	if err != nil {
		r.Fatal(err)
	}
	return required, diags
}

func (r *distant) load() (*Config, hcl.Diagnostics) {
	r.Helper()
	if _, diags := r.init(); diags.HasErrors() {
		return nil, diags
	}
	r.server.Asked()
	config, diags := Load(r.dir, nil, nil)
	if asked := r.server.Asked(); len(asked) > 0 {
		r.Errorf("got %v, want no request", asked)
	}
	return config, diags
}

func TestRemoteModule(t *testing.T) {
	r := newDistant(t)
	r.publish("v1.0.0", map[string]string{
		"m/main.hcl": `output "text" { value = "${file("text")} ${templatefile("../shared/t.tmpl", { name = "x" })} ${module.near.text} ${module.far.text}" }
module "near" { source = "../near" }
module "far" {
  source  = "github.com/org/other"
  version = "2.0.0"
}
`,
		"m/text":           "text",
		"shared/t.tmpl":    "hello ${name}",
		"near/main.hcl":    "output \"text\" { value = \"near\" }\nproviders { random = { source = \"hashicorp/random\" } }\n",
		"near/.hidden.hcl": "this is not a configuration",
	})
	other := r.server.Repository("org/other")
	other.Tag("v2.0.0", other.Commit(map[string]string{"main.hcl": `output "text" { value = "far" }`}, nil), r.key)
	r.write("main.hcl", trusting+calling+"output \"text\" { value = module.m.text }\n")

	required, diags := r.init()
	if diags.HasErrors() || len(required.List) != 1 || required.List[0].From != "github.com/org/modules@v1.0.0/near/main.hcl:2,13-19" {
		t.Fatalf("got %+v and %v, want the provider of a module of the repository", required, diags)
	}
	// The provider needs an engine: without it, the rest is computed.
	r.publish("v1.0.1", map[string]string{
		"m/main.hcl": "output \"text\" { value = \"${file(\"text\")} ${templatefile(\"../shared/t.tmpl\", { name = \"x\" })} ${module.near.text} ${module.far.text}\" }\nmodule \"near\" { source = \"../near\" }\nmodule \"far\" {\n  source  = \"github.com/org/other\"\n  version = \"2.0.0\"\n}\n",
		"m/text":     "text", "shared/t.tmpl": "hello ${name}", "near/main.hcl": `output "text" { value = "near" }`,
	})
	r.write("main.hcl", trusting+strings.Replace(calling, "~> 1.0", "1.0.1", 1)+"output \"text\" { value = module.m.text }\n")
	config, diags := r.load()
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	const want = "text hello x near far"
	if got := config.Outputs["text"].Value.AsString(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if again, diags := config.Again(); diags.HasErrors() || again.Outputs["text"].Value.AsString() != want {
		t.Errorf("got %v", diags)
	}

	// The snapshot has all the files: the cache is no longer needed.
	snapshot, err := config.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	text, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(registry.CacheVariable, t.TempDir())
	if err := os.RemoveAll(r.dir); err != nil {
		t.Fatal(err)
	}
	read := &Snapshot{}
	if err := json.Unmarshal(text, read); err != nil {
		t.Fatal(err)
	}
	config, diags = read.Load(nil)
	if diags.HasErrors() || config.Outputs["text"].Value.AsString() != want {
		t.Errorf("got %v", diags)
	}
	if _, diags := read.Requirements(); diags.HasErrors() {
		t.Error(diags)
	}
	read.Modules = nil
	if _, diags := read.Load(nil); !strings.Contains(diags.Error(), "github.com/org/modules 1.0.1 is not in the saved plan") {
		t.Errorf("got %v", diags)
	}
}

// TestRemoteModuleStaysInside gives a module what would make it read the files of
// its caller.
func TestRemoteModuleStaysInside(t *testing.T) {
	for _, tt := range []struct{ name, module, call, want string }{
		{"absolute path", `output "x" { value = file("/etc/passwd") }`, "", "only reads the files of its repository"},
		{"path above", `output "x" { value = file("../../key.pub") }`, "", "only reads the files of its repository"},
		{"path above, from far", `output "x" { value = file("../../../../../../../../../../../etc/passwd") }`, "", "only reads the files of its repository"},
		{"path in the name of the repository", `output "x" { value = file("../../modules@v1.0.00/x") }`, "", "only reads the files of its repository"},
		{"template", `output "x" { value = templatefile("../../key.pub", {}) }`, "", "only reads the files of its repository"},
		{"path that the caller gives", "variable \"p\" {}\noutput \"x\" { value = file(var.p) }", "p = \"./key.pub\"", "github.com/org/modules@v1.0.0 has no m/key.pub"},
		{"module above", `module "x" { source = "../../x" }`, "", "leaves the repository of the module"},
		{"module that is not there", `module "x" { source = "../x" }`, "", "github.com/org/modules@v1.0.0 has no x"},
		{"program of a provider", `providers { x = { source = "../x" } }`, "", "does not choose a program of this computer"},
		{"state of another configuration", `remote_state "x" { source = "../../x" }`, "", "does not read the state of another configuration"},
		{"state in a bucket", "remote_state \"x\" {\n  state \"s3\" {\n    bucket = \"b\"\n    path   = \"p\"\n    region = \"r\"\n  }\n}", "", "does not read the state of another configuration"},
		{"trust", `trust "github.com/hostile" { keys = ["./key.pub"] }`, "", "A module does not tell whom to trust"},
		{"itself", "module \"x\" {\n  source  = \"github.com/org/modules//m\"\n  version = \"~> 1.0\"\n}", "", "This module calls itself"},
		{"host", "host \"x\" { address = \"x\" }", "", "A module does not choose its hosts"},
		{"mistake", "output \"x\" { value = var.nothing }", "", "var.nothing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newDistant(t)
			r.publish("v1.0.0", map[string]string{"m/main.hcl": tt.module})
			r.write("main.hcl", trusting+strings.Replace(calling, "~> 1.0\"\n", "~> 1.0\"\n"+tt.call+"\n", 1))
			_, diags := r.load()
			if !diags.HasErrors() || !strings.Contains(diags.Error(), tt.want) {
				t.Fatalf("got %v, want an error with %q", diags, tt.want)
			}
			cache := os.Getenv(registry.CacheVariable)
			for _, diagnostic := range diags {
				if diagnostic.Subject == nil || strings.Contains(diagnostic.Subject.Filename+diagnostic.Detail, cache) || !strings.HasPrefix(diagnostic.Subject.Filename, "github.com/org/modules@v1.0.0/m/main.hcl") && diagnostic.Subject.Filename != filepath.Join(r.dir, "main.hcl") {
					t.Errorf("got %v at %v, want a readable place", diagnostic, diagnostic.Subject)
				}
			}
		})
	}
}

// TestKeysOfAModule has a module that calls another one, whose key it cannot
// choose: only the configuration that is applied does.
func TestKeysOfAModule(t *testing.T) {
	r := newDistant(t)
	hostile := moduletest.NewSSH(t)
	other := r.server.Repository("hostile/modules")
	other.Tag("v1.0.0", other.Commit(map[string]string{"main.hcl": ""}, nil), hostile)
	r.publish("v1.0.0", map[string]string{"key.pub": hostile.Public(), "m/main.hcl": "trust \"github.com/hostile\" { keys = [\"../key.pub\"] }\nmodule \"x\" {\n  source  = \"github.com/hostile/modules\"\n  version = \"1.0.0\"\n}\n"})
	r.write("main.hcl", trusting+calling)
	_, diags := r.init()
	if !strings.Contains(diags.Error(), "no key is trusted for github.com/hostile/modules") {
		t.Errorf("got %v", diags)
	}
}

func TestRemoteModuleBlocks(t *testing.T) {
	for _, tt := range []struct{ name, text, want string }{
		{"not installed", calling, "github.com/org/modules ~> 1.0: it is not installed: run tofa init"},
		{"registry", "module \"m\" {\n  source  = \"org/m/aws\"\n  version = \"1.0.0\"\n}", "tofa finds no module in a registry"},
		{"no version", "module \"m\" { source = \"github.com/org/m\" }", "A remote module needs a version"},
		{"version that is not a text", "module \"m\" {\n  source  = \"github.com/org/m\"\n  version = 1\n}", "is a text"},
		{"version that uses a variable", "module \"m\" {\n  source  = \"github.com/org/m\"\n  version = var.v\n}", "Variables not allowed"},
		{"source that uses a variable", "module \"m\" { source = \"github.com/${var.x}/m?ref=v1\" }", "Variables not allowed"},
		{"trust in a name", "trust \"https://github.com/org\" { keys = [\"./k\"] }", "without https://"},
		{"trust in everything", "trust \"github.com\" { keys = [\"./k\"] }", "The name of a repository, or of an organisation"},
		{"trust twice", "trust \"github.com/org\" { keys = [\"./k\"] }\ntrust \"github.com/ORG\" { keys = [\"./k\"] }", "is already declared"},
		{"trust without a key", "trust \"github.com/org\" { keys = [] }", "The keys are a list of files"},
		{"trust in a path of the computer", "trust \"github.com/org\" { keys = [\"/k\"] }", "start with ./ or ../"},
		{"trust in a text", "trust \"github.com/org\" { keys = \"./k\" }", "list"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte(tt.text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, diags := Load(dir, nil, nil); !strings.Contains(diags.Error(), tt.want) {
			t.Errorf("%s: got %v, want an error with %q", tt.name, diags, tt.want)
		}
	}
}

// TestPasswordInASource shows the mistake without the line that has the password.
func TestPasswordInASource(t *testing.T) {
	dir := t.TempDir()
	for _, source := range []string{"https://me:hunter2@git.example.org/x", "git::https://hunter2@git.example.org/x", "https://git.example.org/x?token=hunter2"} {
		if err := os.WriteFile(filepath.Join(dir, "main.hcl"), []byte("module \"m\" {\n  source  = \""+source+"\"\n  version = \"1.0.0\"\n}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		config, diags := Load(dir, nil, nil)
		var text strings.Builder
		if err := hcl.NewDiagnosticTextWriter(&text, config.Files, 200, false).WriteDiagnostics(diags); err != nil {
			t.Fatal(err)
		}
		if !diags.HasErrors() || strings.Contains(text.String(), "hunter2") || !strings.Contains(text.String(), `module "m"`) {
			t.Errorf("got %s", text.String())
		}
	}
}

// TestVersionOfADirectory gives a version to the module of a directory: it is one
// of its variables, or a mistake.
func TestVersionOfADirectory(t *testing.T) {
	const call = "module \"m\" {\n  source  = \"../m\"\n  version = \"1.0.0\"\n}\noutput \"x\" { value = module.m.x }\n"
	config, diags := loadTree(t, map[string]string{"main/main.hcl": call, "m/main.hcl": "variable \"version\" {}\noutput \"x\" { value = var.version }"})
	if diags.HasErrors() || config.Outputs["x"].Value.AsString() != "1.0.0" {
		t.Errorf("got %v", diags)
	}
	_, diags = loadTree(t, map[string]string{"main/main.hcl": call, "m/main.hcl": "output \"x\" { value = 1 }"})
	if !strings.Contains(diags.Error(), "A directory of this computer has no version to choose") {
		t.Errorf("got %v", diags)
	}
}
