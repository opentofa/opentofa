// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

// The options that several commands have.
var (
	varOption         = option{"var", "NAME=VALUE", "give a value to a variable; can be repeated"}
	unitOption        = option{"unit", "NAME", "of the units of a stack, work on this one only"}
	sshOption         = option{"ssh-config", "FILE", "the configuration file that ssh uses"}
	parallelismOption = option{"parallelism", "N", "do at most N operations at the same time"}
	approveOption     = option{"auto-approve", "", "make the changes without asking"}
	waveOption        = option{"wave", "N", "change N machines, then the next ones if all went well"}
)

// aboutStack tells what the commands do on a stack.
const aboutStack = "The units of a stack are taken one after the other."

// commands returns the commands of tofa, in the order of the help.
func commands() []*command {
	return []*command{
		{
			name: "init", main: true, arguments: "[options]",
			summary: "install the published providers and the remote modules of a configuration",
			description: []string{
				aboutStack,
				"It is the only command that downloads them. The versions are written in .tofa.lock.hcl, which is to be committed.",
			},
			options: []option{
				{"upgrade", "", "choose the newest versions that fit, instead of the locked ones"},
				{"allow-unsigned", "NAME", "accept this provider, or the modules of this repository, without a signature; can be repeated"},
				{"platform", "OS_ARCH", "install the providers that run on a machine for its platform too, such as linux_arm64; can be repeated"},
				unitOption,
				{"migrate-state", "", "move the state first to where the configuration keeps it, after a state block was added, changed or removed"},
				{"plan", "FILE", "install the providers of this saved plan, instead"},
			},
			refused: []string{"var"},
			run:     withoutInput(initialize),
		},
		{
			name: "validate", main: true, arguments: "[options] [PATH]",
			summary: "check a configuration, without reaching any machine",
			description: []string{
				"PATH is the directory of the configuration, or of a stack, the working one by default.",
				"It checks the syntax, the blocks, the references and the values, and shows the file and the line of each error. The variables do not need a value.",
			},
			options: []option{varOption, {"json", "", "write the errors as JSON"}},
			refused: []string{"unit"},
			run:     withoutInput(validate),
		},
		{
			name: "plan", main: true, arguments: "[options]",
			summary: "show the changes to make, without making them",
			description: []string{
				aboutStack,
				"It compares the configuration, the state and the machines, and changes nothing.",
			},
			options: []option{
				varOption, unitOption, sshOption, parallelismOption,
				{"out", "FILE", "save the plan in a file, encrypted as the state is, to apply it later"},
				{"json", "", "write the plan as JSON, without the sensitive values"},
			},
			run: withoutInput(showPlan),
		},
		{
			name: "apply", main: true, arguments: "[options] [PLAN]",
			summary: "show the changes, ask for a confirmation and make them",
			description: []string{
				aboutStack + " Given a PLAN that tofa plan saved, make its changes without asking.",
				"The changes of a machine are made one by one, and those of several machines at the same time. A failure stops the rest of its machine and what depends on it. What was done is kept in the state.",
			},
			options: []option{varOption, unitOption, sshOption, parallelismOption, waveOption, approveOption},
			run:     apply,
		},
		{
			name: "destroy", main: true, arguments: "[options]",
			summary: "remove all that is managed, once confirmed",
			description: []string{
				"The units of a stack are taken backwards, one after the other.",
				"The configuration is only used to reach the machines and to configure the providers.",
			},
			options: []option{varOption, unitOption, sshOption, parallelismOption, waveOption, approveOption},
			run:     destroy,
		},
		{
			name: "discover", arguments: "[options] HOST",
			summary: "write what declares the packages of a machine as they are on it",
			description: []string{
				"HOST is the name of a host of the configuration, such as web1. Neither the machine nor the state is changed.",
			},
			options: []option{
				{"package", "NAME", "look for what this package has; needed, and can be repeated"},
				{"privileged", "", "read as root"},
				{"out", "DIR", "write a module in this new directory, and only show how to call it"},
				varOption, unitOption, sshOption,
			},
			run: withoutInput(discover),
		},
		{
			name: "docs", arguments: "[options]",
			summary: "show the documentation of a module, in Markdown",
			description: []string{
				"The module is the one of the working directory. The documentation comes from its files: no provider is started and no machine is reached.",
			},
			options: []option{
				{"write", "", "put it in README.md, between its two markers"},
				{"check", "", "fail when README.md is missing or out of date"},
				{"json", "", "write what the files declare, as JSON"},
			},
			refused: []string{"unit", "var"},
			run:     withoutInput(showDocs),
		},
		{
			name: "fmt", arguments: "[options] [PATH...]",
			summary: "write the configuration files in the canonical format",
			description: []string{
				"Each PATH is a file or a directory, the current one by default. The files that change are listed. Given - alone, it formats the standard input to the standard output.",
			},
			options: []option{
				{"check", "", "change nothing, list the files that are not in the canonical format, and fail when there is one"},
				{"diff", "", "change nothing and show what would change"},
				{"recursive", "", "go through the subdirectories too"},
			},
			run: format,
		},
		{
			name: "force-unlock", arguments: "[options] ID",
			summary: "remove the lock of a command that no longer runs",
			description: []string{
				"ID is the one of the lock, which the command that finds it shows. Only a state in a bucket needs it: the lock of a local one ends with its command. Check first that the command no longer runs.",
			},
			options: []option{unitOption},
			run:     withoutInput(forceUnlock),
		},

		{
			name: "graph", arguments: "[options]",
			summary: "show what waits for what, in the DOT language of Graphviz",
			description: []string{
				aboutStack,
				"An arrow goes from what waits to what it waits for.",
			},
			options: []option{{"type", "TYPE", "draw this operation: plan, or plan-destroy for the order in which destroy removes what is managed"}, varOption, unitOption},
			run:     withoutInput(showGraph),
		},
		{
			name: "import", arguments: "[options] ADDRESS ID",
			summary: "start managing an object of a provider that already exists",
			description: []string{
				"ADDRESS is the one of a declared resource, and ID what its provider names the object by. The object is not changed.",
			},
			options: []option{varOption, unitOption, sshOption},
			run:     withoutInput(importObject),
		},

		{
			name: "output", arguments: "[options] [NAME]",
			summary: "show the outputs of the last apply, or one of them",
			description: []string{
				"NAME is an output, whose value is then written as in the configuration, even if it is sensitive.",
			},
			options: []option{
				{"raw", "", "write only the value of NAME, without quotes nor a line end: a text, a number or a boolean"},
				{"json", "", "write them as JSON, with the sensitive values"},
				unitOption,
			},
			refused: []string{"var"},
			run:     withoutInput(showOutput),
		},
		{
			name: "push", arguments: "[options]",
			summary: "send to its bucket the state that a former command could not send",
			description: []string{
				"A command that loses the network keeps its state in .tofa/unsent. Nothing else can be done with the state until it is sent.",
			},
			options: []option{unitOption},
			refused: []string{"var"},
			run:     withoutInput(push),
		},
		{
			name: "run", arguments: "[options] ACTION",
			summary: "do one action, once confirmed",
			description: []string{
				"ACTION is the address of a declared action, such as action.command.backup.",
			},
			options: []option{varOption, unitOption, sshOption, parallelismOption, waveOption, approveOption},
			run:     runAction,
		},
		{
			name: "show", arguments: "[options] [PLAN]",
			summary: "show a saved plan, or the state as JSON, without reaching any machine",
			description: []string{
				"PLAN is the file that plan -out wrote. Without it, -json shows the state. The key of the state is needed to read them.",
			},
			options: []option{{"json", "", "write it as JSON, without the sensitive values"}, unitOption},
			run:     withoutInput(show),
		},
		{
			name:    "state",
			summary: "look at what is managed, and change it with care",
			description: []string{
				"The state of a configuration tells what is managed. show writes all of it, and these subcommands look at a part of it or edit it: nothing on the machines changes.",
			},
			subcommands: stateCommands(),
		},
		{
			name: "test", arguments: "[options]",
			summary: "run the tests of a configuration or of a module, without any machine",
			description: []string{
				"The tests of a configuration are in its directory named tests.",
			},
			refused: []string{"unit", "var"},
			run:     withoutInput(test),
		},
	}
}
