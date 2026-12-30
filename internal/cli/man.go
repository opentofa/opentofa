// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"slices"
	"strings"

	"github.com/opentofa/opentofa/internal/version"
)

// variables are the environment variables that tofa reads.
func variables() []option {
	return []option{
		{"TOFA_VAR_NAME", "", "The value of the variable NAME of the configuration, unless -var gives one. Prefer it for a secret: the other users of the computer can see the options of a command."},
		{"TOFA_KEY_FILE", "", "The file of the key of the states, instead of tofa/key.txt in the configuration directory of the user."},
		{"TOFA_WORKSPACE", "", "The workspace that the commands work on, instead of the one that tofa workspace select chose."},
		{"TOFA_ACTOR", "", "The name of whoever runs the command, for tofa history: a person, or the job of a CI. It is one line, of at most 200 characters."},
		{"TOFA_CREDENTIALS_FILE", "", "The file of the tokens of the registries, instead of tofa/credentials.json in the configuration directory of the user."},
		{"TOFA_CACHE_DIR", "", "The directory of the installed providers and modules, instead of tofa in the cache directory of the user."},
		{"TOFA_LOG", "", "The level of the logs: trace, debug, info, warn, error or off, the default."},
		{"TOFA_LOG_CORE", "", "The level of the logs of tofa itself, instead of the one of TOFA_LOG."},
		{"TOFA_LOG_PROVIDER", "", "The level of the logs of the providers, instead of the one of TOFA_LOG. They can hold secrets."},
		{"TOFA_LOG_FILE", "", "The file that gets the logs, at its end, instead of the error output."},
		{"TOFA_LOG_FORMAT", "", "json writes each log as a JSON object on one line."},
		{"AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_SESSION_TOKEN, AWS_PROFILE", "", "The credentials of a state in a bucket, as for the AWS tools."},
		{"NO_COLOR", "", "Any value that is not empty disables the colors."},
	}
}

// keptFiles are the files that tofa writes.
func keptFiles() []option {
	return []option{
		{"*.hcl", "", "The configuration: all the files of its directory with this extension, except the hidden ones."},
		{".tofa/", "", "The state, next to the configuration, encrypted unless the configuration tells otherwise. Do not commit it."},
		{".tofa.lock.hcl", "", "The versions of the providers and of the remote modules. Commit it."},
		{"~/.config/tofa/key.txt", "", "The key of the states, which the first apply creates. Without it, they cannot be read: keep a copy."},
		{"~/.config/tofa/credentials.json", "", "The tokens that login keeps, in clear and for their user only."},
		{"~/.cache/tofa/", "", "The installed providers and modules."},
	}
}

// ManPages returns the manual pages, in the roff language, by name of file: one for
// tofa, and one for each command. They have the texts of the help.
func ManPages() map[string]string {
	pages := map[string]string{"tofa.1": overviewPage()}
	var add func(parent *command, list []*command)
	add = func(parent *command, list []*command) {
		for _, one := range list {
			pages[one.page()+".1"] = one.manPage(parent)
			add(one, one.subcommands)
		}
	}
	add(nil, commands())
	return pages
}

// page is the name of the manual page of a command.
func (c *command) page() string { return "tofa-" + strings.ReplaceAll(c.name, " ", "-") }

// roff builds a manual page.
type roff struct{ strings.Builder }

func newPage(name, summary string) *roff {
	page := &roff{}
	page.line(`.\" Written by make man from internal/cli: do not edit.`)
	page.line(`.TH ` + quoted(strings.ToUpper(name)) + ` 1 "" ` + quoted("tofa "+version.Version) + ` "Manual of tofa"`)
	page.section("NAME")
	page.line(escaped(name) + ` \- ` + escaped(summary))
	return page
}

func (r *roff) line(text string) { r.WriteString(text + "\n") }

func (r *roff) section(title string) { r.line(".SH " + quoted(title)) }

func (r *roff) paragraphs(list []string) {
	for i, paragraph := range list {
		if i > 0 {
			r.line(".PP")
		}
		r.line(escaped(paragraph))
	}
}

// list writes names, in bold, and what they mean.
func (r *roff) list(list []option) {
	for _, one := range list {
		r.line(".TP")
		r.line(`\fB` + escaped(one.name) + `\fR`)
		r.line(escaped(one.text))
	}
}

func (r *roff) options(list []option) {
	for _, one := range list {
		before, value, after := one.parts()
		name := `\fB` + escaped(before) + `\fR`
		if value != "" {
			name += `\fI` + escaped(value) + `\fR` + escaped(after)
		}
		r.line(".TP")
		r.line(name)
		r.line(escaped(sentence(one.text)))
	}
}

func (r *roff) seeAlso(pages []string) {
	r.section("SEE ALSO")
	for i, page := range pages {
		end := ","
		if i == len(pages)-1 {
			end = ""
		}
		r.line(`.BR ` + escaped(page) + ` (1)` + end)
	}
}

func (r *roff) commands(list []*command) {
	for _, one := range list {
		r.line(".TP")
		r.line(`.BR ` + escaped(one.page()) + ` (1)`)
		r.line(escaped(sentence(one.summary)))
	}
}

// escaped returns a text as roff shows it.
func escaped(text string) string {
	text = strings.NewReplacer(`\`, `\e`, `-`, `\-`, `~`, `\(ti`, `^`, `\(ha`, "`", `\(ga`, `'`, `\(aq`, `"`, `\(dq`).Replace(text)
	if strings.HasPrefix(text, ".") {
		// It would be a request.
		return `\&` + text
	}
	return text
}

func quoted(text string) string { return `"` + escaped(text) + `"` }

func overviewPage() string {
	page := newPage("tofa", "declarative configuration management in HCL")
	page.section("SYNOPSIS")
	page.line(`.B tofa`)
	page.line(`[\fIglobal options\fR] \fICOMMAND\fR [\fIoptions\fR] [\fIarguments\fR]`)
	page.section("DESCRIPTION")
	page.paragraphs([]string{
		"tofa manages machines, and the objects of the providers of Terraform and OpenTofu, from a configuration written in HCL. It shows a plan of the changes, makes them once they are confirmed, and keeps in a state what it manages.",
		"Each command has its own page, and its own help with -help. The options have one dash or two, and can be before the arguments or after them.",
	})
	for _, group := range []struct {
		title string
		main  bool
	}{{"MAIN COMMANDS", true}, {"OTHER COMMANDS", false}} {
		page.section(group.title)
		page.commands(slices.DeleteFunc(commands(), func(one *command) bool { return one.main != group.main }))
	}
	page.section("GLOBAL OPTIONS")
	page.line("They come before the name of the command.")
	page.options(globalOptions())
	page.section("ENVIRONMENT")
	page.list(variables())
	page.section("FILES")
	page.list(keptFiles())
	page.exitStatus()
	page.seeAlso([]string{"tofa-init", "tofa-plan", "tofa-apply"})
	return page.String()
}

func (r *roff) exitStatus() {
	r.section("EXIT STATUS")
	r.list([]option{
		{"0", "", "The command succeeded."},
		{"1", "", "The command failed, or the command line is wrong."},
		{"2", "", "With plan -detailed-exitcode, there are changes to make. With fmt, a file cannot be formatted."},
		{"3", "", "With fmt -check, a file is not in the canonical format."},
		{"127", "", "state or metadata has no subcommand, or not this one."},
	})
}

// manPage returns the manual page of a command. The parent is the one it is a
// subcommand of, nil for none.
func (c *command) manPage(parent *command) string {
	page := newPage(c.page(), c.summary)
	page.section("SYNOPSIS")
	page.line(`.B ` + escaped("tofa [global options] "+c.name))
	page.line(escaped(strings.TrimSpace(strings.TrimPrefix(c.synopsis(), "tofa [global options] "+c.name))))
	page.section("DESCRIPTION")
	page.paragraphs(append(append([]string{sentence(c.summary)}, c.description...), c.details...))
	if len(c.subcommands) > 0 {
		page.section("SUBCOMMANDS")
		page.commands(c.subcommands)
	}
	page.section("OPTIONS")
	page.options(c.allOptions())
	if len(c.examples) > 0 {
		page.section("EXAMPLES")
		for _, one := range c.examples {
			page.line(".TP")
			page.line(`\fB` + escaped(one.line) + `\fR`)
			page.line(escaped(one.text))
		}
	}
	page.exitStatus()
	also := []string{"tofa"}
	if parent != nil {
		also = append(also, parent.page())
	}
	for _, name := range c.related {
		also = append(also, (&command{name: name}).page())
	}
	page.seeAlso(also)
	return page.String()
}
