// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// typed is a command line to complete, and what a shell must propose for its last word:
// words, "files" or "directories".
type typed struct {
	words []string
	want  string
}

func (c typed) last() string { return c.words[len(c.words)-1] }

const platforms = "linux_amd64 linux_arm64 darwin_amd64 darwin_arm64"

// typedLines returns command lines that need each part of the scripts, then one for the
// options and one for the subcommands of each command.
func typedLines(hostile []string) []typed {
	list := []typed{
		{[]string{"pl"}, "plan"},
		{[]string{"nothing", ""}, ""},
		{[]string{"plan", "-out", ""}, "files"},
		{[]string{"plan", "--out", "a"}, "files"},
		{[]string{"plan", "-out=a"}, "files"},
		{[]string{"plan", "-json", ""}, ""},
		{[]string{"plan", ""}, ""},
		{[]string{"plan", "dir", ""}, ""},
		{[]string{"plan", "dir", "-ou"}, "-out"},
		{[]string{"plan", "dir", "-out", ""}, "files"},
		{[]string{"plan", "--", "--"}, ""},
		{[]string{"plan", "-unit", ""}, ""},
		{[]string{"plan", "-unit", "plan", "-ou"}, "-out"},
		{[]string{"plan", "-unit=a", "-ou"}, "-out"},
		{[]string{"plan", "-var", "a=b", "-ou"}, "-out"},
		{[]string{"plan", "--var", "a=b:c=d", "--ou"}, "--out"},
		{[]string{"plan", "-des"}, "-destroy"},
		{[]string{"plan", "-destroy", ""}, ""},
		{[]string{"test", "-machine", ""}, ""},
		{[]string{"test", "-machine", "web=root@10.0.0.5:22", "-ssh"}, "-ssh-config"},
		{[]string{"test", "-machine=web=root@10.0.0.5:22", ""}, ""},
		{[]string{"apply", ""}, "files"},
		{[]string{"discover", ""}, ""},
		{[]string{"discover", "web", "-out", ""}, "directories"},
		{[]string{"init", "-platform", ""}, platforms},
		{[]string{"init", "-platform=li"}, "linux_amd64 linux_arm64"},
		{[]string{"init", "-platform", "darwin_a"}, "darwin_amd64 darwin_arm64"},
		{[]string{"fmt", "a", "b", ""}, "files"},
		{[]string{"run", "-auto-a"}, "-auto-approve"},
		{[]string{"run", "action.command.a", "-auto-a"}, "-auto-approve"},
		{[]string{"run", "action.command.a", ""}, ""},
		{[]string{"import", "a", "b", ""}, ""},
		{[]string{"state", "li"}, "list"},
		{[]string{"show", "-json", "-unit", "a", "li"}, "files"},
		{[]string{"state", "push", ""}, "files"},
		{[]string{"state", "push", "a", ""}, ""},
		{[]string{"completion", ""}, "bash zsh fish"},
		{[]string{"-ch"}, "-chdir"},
		{[]string{"-chdir", ""}, "directories"},
		{[]string{"-chdir=a"}, "directories"},
		{[]string{"-chdir", "a", "pl"}, "plan"},
		{[]string{"-chdir=a", "pl"}, "plan"},
		// The paths would be those of another directory.
		{[]string{"-chdir", "a", "plan", ""}, ""},
		{[]string{"-chdir=a", "plan", "-out", ""}, ""},
	}
	for _, word := range hostile {
		list = append(list, typed{[]string{"plan", "-out", word, "-js"}, "-json"},
			typed{[]string{"plan", word}, ""}, typed{[]string{word, ""}, ""}, typed{[]string{"fmt", word, ""}, "files"})
	}
	for _, one := range allCommands() {
		var options []string
		for _, option := range one.allOptions() {
			options = append(options, "-"+option.name)
		}
		all := strings.Join(options, " ")
		list = append(list, typed{append(strings.Fields(one.name), "-"), all},
			typed{append(strings.Fields(one.name), "--"), "-" + strings.ReplaceAll(all, " ", " -")})
		for _, sub := range one.subcommands {
			list = append(list, typed{append(strings.Fields(one.name), sub.word()), sub.word()})
		}
	}
	return list
}

// The tests put these functions in place of those that only work during a completion.
// A line == ends what is proposed for a command line.
const (
	stubsOfBash = `
compopt() { [[ $* == "-o default" ]] && echo files; [[ $* == "-o plusdirs" ]] && echo directories; }
complete_line() { COMP_CWORD=$((${#COMP_WORDS[@]} - 1)); _tofa tofa "$1"; printf '%s\n' "${COMPREPLY[@]}" ==; }
`
	stubsOfZsh = `
compdef() { }
compset() { PREFIX=${PREFIX#*=}; }
_files() { [[ $1 == -/ ]] && echo directories || echo files; }
_describe() { local one; for one in "${(@P)4}"; do [[ $one == "$PREFIX"* ]] && echo "${one%%:*}"; done; }
compadd() { shift; local one; for one; do [[ $one == "$PREFIX"* ]] && echo "$one"; done; }
complete_line() { CURRENT=$#words; PREFIX=$words[-1]; _tofa; echo '=='; }
`
	stubsOfFish = `
function __fish_complete_path; echo files; end
function __fish_complete_directories; echo directories; end
function commandline
    if test "$argv[1]" = -ct
        printf '%s\n' "$line[-1]"
    else
        printf '%s\n' $line[1..-2]
    end
end
`
)

// pieces cuts a word as bash does.
var pieces = regexp.MustCompile(`[=:]+|[^=:]+`)

// completing returns the script that completes a command line.
func completing(shell string, line typed) string {
	quote := quotedShell
	if shell == "fish" {
		quote = quotedFish
	}
	words, last := []string{"'tofa'"}, line.last()
	for _, word := range line.words {
		cut := []string{word}
		if found := pieces.FindAllString(word, -1); shell == "bash" && len(found) > 1 {
			cut, last = found, found[len(found)-1]
		} else {
			last = word
		}
		for _, one := range cut {
			words = append(words, quote(one))
		}
	}
	all := strings.Join(words, " ")
	switch shell {
	case "bash":
		return fmt.Sprintf("COMP_WORDS=(%s); complete_line %s\n", all, quote(last))
	case "zsh":
		return fmt.Sprintf("words=(%s); complete_line\n", all)
	}
	return fmt.Sprintf("set -g line %s; __tofa_complete; echo ==\n", all)
}

// TestCompletion runs the scripts in the shells that are installed.
func TestCompletion(t *testing.T) {
	for shell, test := range map[string]struct {
		stubs string
		args  []string
	}{
		"bash": {stubsOfBash, []string{"--norc", "--noprofile"}},
		"zsh":  {stubsOfZsh, []string{"-f"}},
		"fish": {stubsOfFish, []string{"--no-config"}},
	} {
		t.Run(shell, func(t *testing.T) {
			program, err := exec.LookPath(shell)
			if err != nil {
				t.Skipf("%s is not installed", shell)
			}
			dir := t.TempDir()
			ran := filepath.Join(dir, "ran")
			// A word of the command line must never be run.
			all := typedLines([]string{"$(echo >" + ran + ")", "a[`echo >" + ran + "`]", "a; echo >" + ran, "'\"\\ *"})
			script, _ := run(t, ExitOK, "", "completion", shell)
			script = test.stubs + script
			for _, line := range all {
				script += completing(shell, line)
			}
			path := filepath.Join(dir, "script")
			overwrite(t, path, script)
			command := exec.Command(program, append(test.args, path)...)
			// No command is needed, not even tofa.
			command.Dir, command.Env = dir, []string{"HOME=" + dir, "PATH=" + dir, "LC_ALL=C"}
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("got %v and:\n%s", err, output)
			}
			got := strings.Split(string(output), "==\n")
			if len(got) != len(all)+1 {
				t.Fatalf("got %d answers, want %d:\n%s", len(got)-1, len(all), output)
			}
			for i, line := range all {
				proposed := []string{}
				for word := range strings.Lines(got[i]) {
					word, _, _ = strings.Cut(strings.TrimSuffix(word, "\n"), "\t")
					// Fish gives the option too, and only keeps what fits.
					if name, value, ok := strings.Cut(word, "="); ok && strings.HasPrefix(name, "-") {
						word = value
					}
					prefix := line.last()
					if strings.HasPrefix(prefix, "-") {
						_, value, ok := strings.Cut(prefix, "=")
						if ok {
							prefix = value
						}
					}
					if word != "" && (word == anyFile || word == anyDirectory || strings.HasPrefix(word, prefix)) {
						proposed = append(proposed, word)
					}
				}
				want := strings.Fields(line.want)
				slices.Sort(want)
				slices.Sort(proposed)
				if !slices.Equal(proposed, want) {
					t.Errorf("tofa %q: got %q, want %q", line.words, proposed, want)
				}
			}
			if _, err := os.Stat(ran); err == nil {
				t.Error("a word of the command line was run")
			}
		})
	}
}

// TestCompletionNeedsNothing writes the scripts where nothing can be read or written.
func TestCompletionNeedsNothing(t *testing.T) {
	key := ownKey(t)
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", "")
	overwrite(t, "main.hcl", "this is no configuration")
	for _, shell := range shells {
		stdout, stderr := run(t, ExitOK, "", "completion", shell)
		if stderr != "" || strings.Contains(stdout, "@TABLE@") || strings.Contains(stdout, "@COMMON@") {
			t.Errorf("%s: got %q, or a script that is not whole", shell, stderr)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("got %v (%v), want no new file", entries, err)
	}
	wantAbsent(t, key)
	for _, args := range [][]string{nil, {"sh"}, {"bash", "zsh"}} {
		_, stderr := run(t, ExitUsage, "", append([]string{"completion"}, args...)...)
		wantContains(t, stderr, "bash, zsh, fish")
	}
}

func TestPositions(t *testing.T) {
	for usage, want := range map[string]string{
		"":                                       "[]",
		"[options] [DIR | FILE]":                 "[DIR|FILE]",
		"[options] ADDRESS...":                   "[ADDRESS...]",
		"[options] SOURCE DESTINATION [PATH...]": "[SOURCE DESTINATION PATH...]",
	} {
		if got := fmt.Sprint(positions(usage)); got != want {
			t.Errorf("%q: got %s, want %s", usage, got, want)
		}
	}
	for value, want := range map[string]string{"DIR|FILE": anyFile, "FILE|DIR": anyFile, "TARGET": anyDirectory, "NAME=VALUE": anyValue} {
		if got := kindOf(value); got != want {
			t.Errorf("%s: got %s, want %s", value, got, want)
		}
	}
}

func TestQuotedForTheShells(t *testing.T) {
	if got, want := quotedShell(`a'$(b)`), `'a'\''$(b)'`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := quotedFish(`a'\(b)`), `'a\'\\(b)'`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
