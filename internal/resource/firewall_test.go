// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package resource_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// fakeNft shows a table with tabs, the number of elements of its sets and these
// elements, one a line in $FAKE/callers. With $FAKE/busy, a caller comes each time
// that the table is shown.
const fakeNft = `case "$*" in
"--stateless list table "*)
  [ -f "$FAKE/body" ] || { echo "Error: No such file or directory" >&2; exit 1; }
  callers=$(paste -sd, "$FAKE/callers"); count=
  [ -z "$callers" ] || count=" # count $(wc -l <"$FAKE/callers")"
  echo "table $4 $5 {"
  sed 's/^  */\t/' "$FAKE/body" | while IFS= read -r line; do
    case $line in
    *"size 65535") echo "$line$count" ;;
    *"timeout 60s") echo "$line"; [ -z "$callers" ] || printf '\telements = { %s,\n\t\t     198.51.100.1 limit rate over 5/second burst 5 packets expires 9s }\n' "$callers" ;;
    *) echo "$line" ;;
    esac
  done
  echo "}"
  [ ! -f "$FAKE/busy" ] || echo "192.0.2.$(wc -l <"$FAKE/callers")" >>"$FAKE/callers" ;;
"--check --file "*) ;;
"--file "*) sed '1,3d;$d' "$2" >"$FAKE/body"; : >"$FAKE/callers" ;;
"delete table "*) rm "$FAKE/body" ;;
*) exit 9 ;;
esac
`

const (
	limited = `set callers {
  type ipv4_addr
  size 65535
  flags dynamic,timeout
  timeout 60s
}
chain input {
  type filter hook input priority filter - 1; policy accept;
  tcp dport 22 update @callers { ip saddr limit rate over 5/second } drop
%s}`
	extraRule = "  tcp dport 25 drop\n"
	traffic   = `ignore_matches = { rules = ["\\s+# count [0-9]+", "\\s+elements = \\{[^}]*\\}"] }`
)

// firewall is a machine with a table whose set is filled by its rules.
type firewall struct {
	*testing.T
	dir, copies, configuration string
	store                      *state.Store
}

func newFirewall(t *testing.T) *firewall {
	t.Helper()
	dir, copies := resource.FakeNftables(t, map[string]string{"nft": fakeNft, "systemctl": ""})
	home := t.TempDir()
	return &firewall{t, dir, copies, home, state.NewStore(home, filepath.Join(home, "key.txt"))}
}

func (f *firewall) check(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

// put writes a file of the fake nft.
func (f *firewall) put(name, text string) {
	f.Helper()
	f.check(os.WriteFile(filepath.Join(f.dir, name), []byte(text), 0o600))
}

// plan plans a table with more rules, and what its lifecycle ignores. Without any
// table, it plans its removal.
func (f *firewall) plan(table, more, lifecycle string) (*plan.Plan, string) {
	f.Helper()
	text := "host \"me\" { connection = \"local\" }\n"
	if table != "" {
		text += "resource \"nftables\" \"limit\" {\n  host = host.me\n  table = \"inet " + table + "\"\n  rules = <<-EOT\n" +
			strings.Replace(limited, "%s", more, 1) + "\n  EOT\n  lifecycle { " + lifecycle + " }\n}\n" +
			"action \"command\" \"note\" {\n  host = host.me\n  command = \"echo ran >>" + filepath.Join(f.dir, "log") + "\"\n  triggered_by = [nftables.limit]\n}\n"
	}
	f.check(os.WriteFile(filepath.Join(f.configuration, "main.hcl"), []byte(text), 0o600))
	configuration, diags := config.Load(f.configuration, nil, nil)
	if diags.HasErrors() {
		f.Fatal(diags)
	}
	made, diags := plan.New(configuration, f.store, transport.Connector{}.Connect)
	if diags.HasErrors() {
		f.Fatal(diags)
	}
	f.Cleanup(func() { f.check(made.Close()) })
	var shown strings.Builder
	f.check(made.Show(&shown))
	return made, shown.String()
}

func (f *firewall) apply(made *plan.Plan) error {
	f.Helper()
	unlock, err := f.store.Lock()
	f.check(err)
	defer func() { f.check(unlock()) }()
	return made.Apply(func(*plan.Change) {})
}

func (f *firewall) wantNothing(more, lifecycle string) {
	f.Helper()
	if made, shown := f.plan("limit", more, lifecycle); !made.Empty() {
		f.Fatalf("got:\n%s\nwant no change", shown)
	}
}

func (f *firewall) wantShown(shown string, want ...string) {
	f.Helper()
	for _, one := range want {
		if !strings.Contains(shown, one) {
			f.Errorf("got:\n%s\nwant %q in it", shown, one)
		}
	}
}

func (f *firewall) wantBody(want string) {
	f.Helper()
	if body, err := os.ReadFile(filepath.Join(f.dir, "body")); err != nil || !strings.Contains(string(body), want) {
		f.Errorf("got %q (%v), want %q in the table", body, err, want)
	}
}

func TestTrafficIsNoChange(t *testing.T) {
	f := newFirewall(t)
	// Packets arrive from the start, also between the load and the check.
	f.put("busy", "")
	made, _ := f.plan("limit", "", traffic)
	f.check(f.apply(made))
	f.wantNothing("", traffic)
	made, _ = f.plan("limit", "", traffic)
	f.check(f.apply(made))
	if log, err := os.ReadFile(filepath.Join(f.dir, "log")); err != nil || string(log) != "ran\n" {
		t.Errorf("got %q (%v), want the action to run once", log, err)
	}

	// A declared rule is applied, and only it is shown.
	made, shown := f.plan("limit", extraRule, traffic)
	f.wantShown(shown, "nftables.limit on me: update", "+  tcp dport 25 drop")
	if strings.Contains(shown, "drift") || strings.Contains(shown, "count") {
		t.Errorf("got the traffic in:\n%s", shown)
	}
	f.check(f.apply(made))
	f.wantBody("tcp dport 25 drop")
	f.wantNothing(extraRule, traffic)

	// A rule added by hand is shown, then removed.
	body, err := os.ReadFile(filepath.Join(f.dir, "body"))
	f.check(err)
	f.put("body", string(body)+"chain by_hand {\n}\n")
	made, shown = f.plan("limit", extraRule, traffic)
	f.wantShown(shown, "drift: changed outside of tofa", "-chain by_hand {")
	// More packets come before the apply.
	f.put("callers", "192.0.2.77\n")
	f.check(f.apply(made))
	f.wantNothing(extraRule, traffic)
	if body, err := os.ReadFile(filepath.Join(f.dir, "body")); err != nil || strings.Contains(string(body), "by_hand") {
		t.Errorf("got %q (%v), want the declared rules", body, err)
	}
}

func TestTrafficDoesNotStopARemoval(t *testing.T) {
	f := newFirewall(t)
	f.put("busy", "")
	made, _ := f.plan("limit", "", traffic)
	f.check(f.apply(made))
	// Someone changes the table: its text is then the one that nft shows.
	body, err := os.ReadFile(filepath.Join(f.dir, "body"))
	f.check(err)
	f.put("body", string(body)+"chain by_hand {\n}\n")
	made, shown := f.plan("", "", "")
	f.wantShown(shown, "nftables.limit on me: delete")
	f.check(f.apply(made))
	if _, err := os.Stat(filepath.Join(f.dir, "body")); !os.IsNotExist(err) {
		t.Errorf("got %v, want no table", err)
	}
}

func TestTrafficThatIsNotIgnored(t *testing.T) {
	f := newFirewall(t)
	f.put("busy", "")
	made, _ := f.plan("limit", "", "")
	if err := f.apply(made); err == nil || !strings.Contains(err.Error(), "rules was written and the machine already has something else") || !strings.Contains(err.Error(), "ignore_matches") {
		t.Errorf("got %v, want a hint", err)
	}
	f.check(os.Remove(filepath.Join(f.dir, "busy")))
	made, _ = f.plan("limit", "", "")
	f.check(f.apply(made))
	f.wantNothing("", "")
	f.put("callers", "192.0.2.1\n")
	_, shown := f.plan("limit", "", "")
	f.wantShown(shown, "nftables.limit on me: update", "size 65535 # count 1", "elements = {")
	// The expressions can come later.
	f.wantNothing("", traffic)
}

// The former versions kept a copy of the table without the elements of its sets.
func TestCopyWithoutElements(t *testing.T) {
	f := newFirewall(t)
	made, _ := f.plan("limit", "", "")
	f.check(f.apply(made))
	path := filepath.Join(f.copies, "inet-limit.nft")
	copied, err := os.ReadFile(path)
	f.check(err)
	f.check(os.WriteFile(path, []byte(strings.Replace(string(copied), "size 65535", "size 65535 # count 3", 1)), 0o600))
	f.put("callers", "192.0.2.1\n192.0.2.2\n")
	f.wantNothing("", traffic)
	_, shown := f.plan("limit", "", "")
	f.wantShown(shown, "nftables.limit on me: update", "elements = {")
}
