// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/resource/resourcetest"
	"github.com/opentofa/opentofa/internal/transport"
)

// readOnly is a machine that refuses any change. Its files are under a root
// directory, but not its services.
type readOnly struct {
	*testing.T
	transport.Machine
	services transport.Machine
	asked    map[string]bool
}

func (r readOnly) Do(request agent.Request) (*resource.Object, error) {
	if request.Operation != agent.Read && request.Operation != agent.Survey {
		r.Errorf("got the operation %s", request.Operation)
		return nil, errors.New("refused")
	}
	r.asked[request.Key] = true
	if request.Type == "service" {
		return r.services.Do(request)
	}
	return r.Machine.Do(request)
}

// found is a machine with a package that was configured by hand.
type found struct {
	*lab
	root string
	// asked holds the keys of the requests.
	asked map[string]bool
}

const foundHost = "host \"web\" { address = \"a\" }\n"

func newFound(t *testing.T, family string) *found {
	t.Helper()
	f := &found{lab: newLab(t), root: resourcetest.New(t, family), asked: map[string]bool{}}
	f.remotes["a"] = f.root
	f.wrap = func(machine transport.Machine) transport.Machine {
		return readOnly{T: t, Machine: machine, services: &agent.Server{Root: "/"}, asked: f.asked}
	}
	return f
}

// add puts a file on the machine.
func (f *found) add(path, content string) {
	f.Helper()
	path = filepath.Join(f.root, path)
	f.check(os.MkdirAll(filepath.Dir(path), 0o755))
	f.check(os.WriteFile(path, []byte(content), 0o600))
	f.check(os.Chmod(path, 0o644))
}

func (f *found) try(resources ...string) (*Discovery, hcl.Diagnostics) {
	f.Helper()
	return Discover(f.load(resources...), f.store, f.connect, Sought{Host: "web", Packages: []string{"tool"}})
}

func (f *found) discover(resources ...string) *Discovery {
	f.Helper()
	discovery, diags := f.try(resources...)
	if diags.HasErrors() {
		f.Fatal(diags)
	}
	return discovery
}

// wantAdopted checks that a plan only adopts, and returns the addresses.
func (f *found) wantAdopted(texts ...string) []string {
	f.Helper()
	plan, diags := f.plan(texts...)
	if diags.HasErrors() {
		f.Fatalf("%v in:\n%s", diags, strings.Join(texts, ""))
	}
	var addresses []string
	for _, change := range plan.Changes {
		if change.Action != Adopt {
			var text strings.Builder
			change.show(&text)
			f.Errorf("got %s", text.String())
		}
		addresses = append(addresses, change.Address)
	}
	slices.Sort(addresses)
	return addresses
}

// give gives the hidden contents, as the user does.
func (f *found) give() {
	f.Setenv("TOFA_VAR_tool_closed_b_conf_content", "b")
	f.Setenv("TOFA_VAR_tool_conf_d_password_conf_content", "hunter2\n\n")
	f.Setenv("TOFA_VAR_tool_tool_conf_content", "changed")
}

func TestDiscoverThenPlan(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	want := []string{
		"directory.systemd_system_tool_service_d", "directory.tool_closed", "directory.tool_new",
		"file.shared_tool", "file.systemd_system_tool_service_d_limits_conf", "file.tool_closed_b_conf", "file.tool_conf_d_password_conf",
		"file.tool_conf_d_site_conf", "file.tool_new_a_conf", "file.tool_tool_conf",
		"package.tool", "service.tool", "symlink.tool_outside",
	}
	for _, family := range resourcetest.Families {
		t.Run(family, func(t *testing.T) {
			f := newFound(t, family)
			discovery := f.discover(foundHost)
			text := discovery.HCL()
			for _, secret := range []string{"hunter2", "\"changed\\n\"\n  mode"} {
				if strings.Contains(text+strings.Join(discovery.Warnings(), "\n"), secret) {
					t.Errorf("got %q in:\n%s", secret, text)
				}
			}
			for _, path := range []string{"/etc/tool/tool.conf", "/etc/tool/closed/b.conf", "/etc/tool/conf.d/password.conf"} {
				if f.asked[path] {
					t.Errorf("the content of %s left the machine", path)
				}
			}
			if again := f.discover(foundHost).HCL(); again != text {
				t.Errorf("got:\n%s\nthen:\n%s", text, again)
			}
			if _, err := os.Stat(filepath.Join(f.configuration, ".tofa")); err == nil {
				t.Error("something was written next to the configuration")
			}

			f.give()
			if got := f.wantAdopted(foundHost, text); !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
			// Once it is declared, nothing is left to find.
			if left := f.discover(foundHost, text); !left.Empty() || !slices.Contains(left.Warnings(), "Already managed: tool: package.tool") {
				t.Errorf("got:\n%s\n%q", left.HCL(), left.Warnings())
			}
		})
	}
}

func TestDiscoverWarnings(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	got := newFound(t, "apt").discover(foundHost).Warnings()
	for _, want := range []string{
		"Hidden, give its value: /etc/tool/tool.conf: others cannot read it on the machine",
		"Hidden, give its value: /etc/tool/conf.d/password.conf: its name is the one of a secret",
		"Not declared: /etc/tool/none: it cannot be read (-privileged reads as root)",
		"Not declared: /etc/tool/blob: it is not a text",
		"Not declared: /etc/tool/gone.conf: it was removed from the machine",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("got:\n%s\nwant %q", strings.Join(got, "\n"), want)
		}
	}
}

// strange holds what could be read as something else than a text.
var strange = map[string]string{
	"template":        "a ${b} %{ if c } $${d} $$${e} %%{f} $$ %% ${\n",
	"template block":  "server {\n  x ${host};\n  %{ for a in b }\n}\n",
	"escaped block":   "a\nb $${c} $$${d} $$$${e} %%{f} %%%{g}\nd\n",
	"end of block":    "a\nEOT\n  EOT_\nb\n",
	"block of spaces": "  a   =  b\n\n\tc\n   \n",
	"quotes":          `"a" 'b' \n \\ \u0041 /* c */ # d`,
	"windows":         "a\r\nb\r\n",
	"terminal":        "a\x1b[31mb\x07\nc\nd\n",
	"direction":       "a\u202eb\u2066\nc\nd\n",
	"no line end":     "a\nb\nc",
	"line ends":       "a\n\n\n",
	"letters":         "é 漢字 \U0001F600 \U000E0041\nb\nc\n",
	"empty":           "",
	"mark":            "\ufeffa\nb\nc\n",
}

func TestDiscoverStrangeContents(t *testing.T) {
	f := newFound(t, "apt")
	for name, content := range strange {
		f.add("/etc/tool/conf.d/"+name, content)
	}
	f.add("/etc/tool/conf.d/other form", "e\u0301\n")
	f.give()
	discovery := f.discover(foundHost)
	text := discovery.HCL()
	if strings.ContainsAny(text, "\x1b\x07\r\u202e\u2066\ufeff\U000E0041") {
		t.Errorf("got something hard to see in:\n%q", text)
	}
	if !slices.Contains(discovery.Warnings(), "Not declared: /etc/tool/conf.d/other form: its text cannot be written in HCL") {
		t.Errorf("got %q", discovery.Warnings())
	}
	if got := f.wantAdopted(foundHost, text); len(got) != 13+len(strange) {
		t.Errorf("got %d resources: %q", len(got), got)
	}
}

var strangeNames = []string{"a.b", "a_b", "a b", "a\"b", "a${b}", "a%{b", "a\nb", "a\x1bb", "a\\b", "..a", "...", "1", "é", "-", "host", strings.Repeat("a", 250)}

func TestDiscoverStrangeNames(t *testing.T) {
	f := newFound(t, "apt")
	for _, name := range strangeNames {
		f.add("/etc/tool/conf.d/"+name, "a\n")
	}
	f.check(os.Symlink("../${x}\"\x1b%{y}", filepath.Join(f.root, "/etc/tool/conf.d/link")))
	f.check(os.Symlink("two\nlines", filepath.Join(f.root, "/etc/tool/conf.d/lines")))
	f.add("/etc/tool/conf.d/secret \x1b\n${x}", "a\n")
	f.add("/etc/tool/conf.d/blob \x1b\nresource \"a\" \"b\" {}", "\x00")
	f.give()
	discovery := f.discover(foundHost)
	text := discovery.HCL()
	if strings.Contains(text+strings.Join(discovery.Warnings(), ""), "\x1b") || strings.Contains(text, "\nresource \"a\"") {
		t.Errorf("got %s", text)
	}
	// None has a name that would change without the others.
	if strings.Contains(text, "\"tool_conf_d_a_b\"") {
		t.Error("one of several resources took their name")
	}
	f.Setenv("TOFA_VAR_tool_conf_d_secret_x_content", "a")
	if got := f.wantAdopted(foundHost, text); len(got) != 13+len(strangeNames)+2 {
		t.Errorf("got %d resources: %q", len(got), got)
	}
}

func TestDiscoverUsedNames(t *testing.T) {
	f := newFound(t, "apt")
	f.remote("b")
	used := foundHost + "host \"db\" { address = \"b\" }\n" +
		"resource \"package\" \"tool\" {\n  host = host.db\n  name = \"tool\"\n}\n" +
		"resource \"file\" \"shared_tool\" {\n  host = host.db\n  path = \"/etc/motd\"\n  content = \"\"\n}\n" +
		"variable \"tool_tool_conf_content\" { default = \"\" }\n"
	configuration := f.load(used)
	discovery, diags := Discover(configuration, f.store, f.connect, Sought{Host: "web", Packages: []string{"tool"}})
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	text := discovery.HCL()
	for _, want := range []string{`"package" "tool_web"`, `"file" "shared_tool_web"`, `variable "tool_tool_conf_web_content"`, "[package.tool_web]"} {
		if !strings.Contains(text, want) {
			t.Errorf("got no %s in:\n%s", want, text)
		}
	}
	if configuration := f.load(used, text); len(configuration.Resources) != 15 {
		t.Errorf("got %d resources", len(configuration.Resources))
	}
}

func TestDiscoverWhatIsManaged(t *testing.T) {
	f := newFound(t, "apt")
	managed := foundHost + "resource \"package\" \"mine\" {\n  host = host.web\n  name = \"tool\"\n}\n" +
		"resource \"service\" \"mine\" {\n  host = host.web\n  name = \"tool.service\"\n  running = true\n}\n" +
		"resource \"download\" \"mine\" {\n  host = host.web\n  path = \"/etc/tool/conf.d/site.conf\"\n  url = \"https://example.com\"\n  sha256 = \"" + strings.Repeat("0", 64) + "\"\n}\n"
	discovery := f.discover(managed)
	text, warnings := discovery.HCL(), strings.Join(discovery.Warnings(), "\n")
	for _, one := range []string{"\"package\"", "\"service\"", "site.conf"} {
		if strings.Contains(text, one) {
			t.Errorf("got %s in:\n%s", one, text)
		}
	}
	for _, want := range []string{"tool: package.mine", "tool: service.mine", "/etc/tool/conf.d/site.conf: download.mine"} {
		if !strings.Contains(warnings, "Already managed: "+want) {
			t.Errorf("got no %q in:\n%s", want, warnings)
		}
	}
	if !strings.Contains(text, "[package.mine]") {
		t.Errorf("the files do not come after their package in:\n%s", text)
	}

	// The state alone also tells what is managed.
	f.wrap = nil
	f.remotes["a"] = f.root
	f.remotes["b"] = f.root
	onB := "host \"db\" { address = \"b\" }\nresource \"file\" \"other\" {\n  host = host.db\n  path = \"/etc/shared/tool\"\n  content = \"changed\\n\"\n}\n"
	onWeb := "resource \"package\" \"old\" {\n  host = host.web\n  name = \"tool\"\n}\n"
	f.apply(f.want([]string{"file.other: adopt", "file.site: adopt", "package.old: adopt"}, foundHost, onB, onWeb, "resource \"file\" \"site\" {\n  host = host.web\n  path = \"/etc/tool/conf.d/site.conf\"\n  content = \"a\\nb\"\n}\n"))
	text = f.discover(foundHost).HCL()
	if strings.Contains(text, "site.conf") || strings.Contains(text, "\"package\"") || strings.Contains(text, "package.old") {
		t.Errorf("got what the state has in:\n%s", text)
	}
	if !strings.Contains(text, "\"/etc/shared/tool\"") {
		t.Errorf("another machine manages this file in:\n%s", text)
	}
}

func TestDiscoverErrors(t *testing.T) {
	f := newFound(t, "apt")
	configuration := f.load(foundHost, "variable \"address\" {}\nhost \"later\" { address = var.address }\nhost \"gone\" { address = \"b\" }\n")
	for _, tt := range []struct{ host, name, want string }{
		{"nope", "tool", "Its hosts are: gone, later, me, web"},
		{"later", "tool", "Give it, with -var"},
		{"gone", "tool", "no route to host"},
		{"web", "nope", "not installed on host.web"},
		{"web", "--all", "not the name of a package"},
	} {
		discovery, diags := Discover(configuration, f.store, f.connect, Sought{Host: tt.host, Packages: []string{tt.name}})
		if discovery != nil {
			t.Errorf("%v: got a discovery", tt)
		}
		wantDetail(t, diags, tt.want)
	}
	f.Setenv("PATH", f.TempDir())
	_, diags := f.try(foundHost)
	if !diags.HasErrors() {
		t.Error("a machine without a package manager was discovered")
	}
}

func TestDiscoverWithoutServices(t *testing.T) {
	f := newFound(t, "apt")
	// An agent refuses to read them out of the running system.
	f.wrap = nil
	discovery := f.discover(foundHost)
	if text := discovery.HCL(); strings.Contains(text, "\"service\"") || !strings.Contains(text, "#   the services: a service is only managed on a running system\n") {
		t.Errorf("got:\n%s", text)
	}
}

func TestDiscoverPrivileged(t *testing.T) {
	f := newFound(t, "apt")
	privileged := 0
	f.wrap = func(machine transport.Machine) transport.Machine {
		return counting{machine, &privileged}
	}
	f.discover(foundHost)
	if privileged != 0 {
		t.Errorf("got %d privileged requests, want none", privileged)
	}
	discovery, diags := Discover(f.load(foundHost), f.store, f.connect, Sought{Host: "web", Packages: []string{"tool"}, Privileged: true})
	if diags.HasErrors() || privileged == 0 {
		t.Fatalf("got %d privileged requests: %v", privileged, diags)
	}
	text := discovery.HCL()
	if blocks, lines := strings.Count(text, "\nresource "), strings.Count(text, "  privileged = true\n"); blocks == 0 || blocks != lines {
		t.Errorf("got %d blocks and %d lines in:\n%s", blocks, lines, text)
	}
}

type counting struct {
	transport.Machine
	privileged *int
}

func (c counting) Do(request agent.Request) (*resource.Object, error) {
	if request.Privileged {
		*c.privileged++
	}
	return c.Machine.Do(request)
}

// FuzzLiteral checks that HCL reads the texts as they are.
func FuzzLiteral(f *testing.F) {
	for _, content := range strange {
		f.Add(content)
	}
	f.Fuzz(func(t *testing.T, content string) {
		if !sameInHCL(content) {
			t.Skip()
		}
		for _, block := range []bool{true, false} {
			text := string(hclwrite.Format([]byte("a = " + literal(content, block) + "\n")))
			file, diags := hclsyntax.ParseConfig([]byte(text), "a.hcl", hcl.InitialPos)
			if diags.HasErrors() {
				t.Fatalf("%q: %v", text, diags)
			}
			attributes, _ := file.Body.JustAttributes()
			value, diags := attributes["a"].Expr.Value(nil)
			if diags.HasErrors() || len(attributes) != 1 || value.AsString() != content {
				t.Errorf("%q: got %v (%v), want %q", text, value, diags, content)
			}
		}
	})
}
