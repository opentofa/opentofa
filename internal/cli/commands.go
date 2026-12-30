// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import "slices"

// The options that several commands have.
var (
	varFileOption       = option{"var-file", "FILE", "give the variables the values of this file, NAME = VALUE lines or JSON; can be repeated"}
	varOption           = option{"var", "NAME=VALUE", "give a value to a variable; can be repeated"}
	unitOption          = option{"unit", "NAME", "of the units of a stack, work on this one only"}
	sshOption           = option{"ssh-config", "FILE", "the configuration file that ssh uses"}
	parallelismOption   = option{"parallelism", "N", "do at most N operations at the same time"}
	hostOption          = option{"host", "NAME", "work on this host only, or on all those of this block; can be repeated"}
	labelOption         = option{"label", "NAME=VALUE", "work on the hosts that have this label only; can be repeated"}
	targetFileOption    = option{"target-file", "FILE", "the same as -target for each line of this file, but for those that start with #"}
	excludeOption       = option{"exclude", "ADDRESS", "do not look at this resource, action or module, nor at what depends on it; can be repeated"}
	excludeFileOption   = option{"exclude-file", "FILE", "the same as -exclude for each line of this file, but for those that start with #"}
	targetOption        = option{"target", "ADDRESS", "only look at this resource, action or module, and at what it depends on; can be repeated"}
	replaceOption       = option{"replace", "ADDRESS", "make this resource, or this instance, again although nothing changed in it; can be repeated"}
	waveOption          = option{"wave", "N", "change N machines, then the next ones if no more of them failed than allowed"}
	failuresOption      = option{"max-failures", "LIMIT", "start the next wave when no more machines of one failed than this number, such as 2, or this share of them, such as 20%"}
	refreshOption       = option{"refresh", isFalse, "do not read what is managed, and take the state for it: it is faster, and what changed outside of tofa is not seen. Each change still checks what it finds on its machine"}
	forgetOption        = option{"suppress-forget-errors", "", "do not fail when the removal leaves objects that destroy = false spares"}
	testDirectoryOption = option{"test-directory", "DIR", "the directory of the tests, instead of tests"}
	refreshOnlyOption   = option{"refresh-only", "", "only record in the state what is there, whatever is declared"}
	platformsOption     = option{"platform", "OS_ARCH", "get the providers for this platform, such as linux_arm64, instead of this one; can be repeated"}
	unsignedOption      = option{"allow-unsigned", "NAME", "accept this provider without a signature; can be repeated"}
	approveOption       = option{"auto-approve", "", "make the changes without asking"}
	detailedOption      = option{"detailed-exitcode", "", "exit with 2 when there are changes to make, 0 when there are none and 1 for any error"}
)

// noValues are the options of the values, for the commands that use none.
var noValues = []option{
	{"var", "NAME=VALUE", "changes nothing: the command needs no value"},
	{"var-file", "FILE", "changes nothing: the command needs no value"},
}

// aboutMirrors tells why the mirrors of tofu are refused.
const aboutMirrors = "the mirrors of tofu have no signature to check, and a provider is only installed with one. To install without the network, run tofa providers mirror DIR, then TOFA_CACHE_DIR=DIR tofa init"

// aboutLint tells why there is no rule to choose.
const aboutLint = "there are no rules to choose: validate, plan and apply always show all their warnings"

// legacyOptions are the options that the help of tofu does not show: they are refused with a
// reason, and not shown either.
var legacyOptions = []option{
	{"state", "FILE", aboutPlace}, {"state-out", "FILE", aboutPlace}, {"backup", "FILE", aboutPlace}, {"backup-out", "FILE", aboutPlace},
}

// aboutPlace tells why the options of the files of the state are refused.
const aboutPlace = "the state is encrypted in .tofa, with its copies, or where the state block tells. tofa state pull and state push read and write it as a file"

// noTests is the option of the directory of the tests, for the commands that install.
var noTests = []option{{"test-directory", "DIR", "changes nothing: the tests need nothing more to be installed"}}

// noRemote is the option of the versions of the remote workspaces.
var noRemote = []option{{"ignore-remote-version", "", "changes nothing: no server has a version of tofa to compare with"}}

// noSecret is the option of the sensitive values, for the commands that show no value.
var noSecret = []option{{"show-sensitive", "", "changes nothing: the command shows no value"}}

// noLock are the options of the lock, for the commands that take none.
var noLock = []option{
	{"lock", isFalse, "changes nothing: the command does not lock the state"},
	{"lock-timeout", "DURATION", "changes nothing: the command does not lock the state"},
}

// aboutStack tells what the commands do on a stack.
const aboutStack = "The units of a stack are taken one after the other."

// aboutUnits is the same for the commands that take several units together.
const aboutUnits = "The units of a stack are taken at the same time when they do not depend on each other."

// aboutChoice tells what the options of the hosts leave.
const aboutChoice = "With -host and -label, the other hosts are neither contacted nor changed, nor is what the providers that run on none of the chosen hosts manage. A host needs one of the names, and one of the values given for each label. A change that needs something that is left out is refused, unless the state has it as it is declared."

// aboutTarget tells what the option of the addresses leaves.
const aboutTarget = "-target chooses what it names with what this depends on, and -exclude all but what it names and what depends on this: a command takes one or the other. The rest is neither read nor changed, and the end of the command says it: plan again without it. The actions that a chosen change triggers and the health checks of its machine come with it. It goes with -host and -label: both must fit. What fits nothing is an error, as is a change that needs something that is left out and is not as it is declared. For a stack, it needs -unit."

// aboutReplace tells how -replace differs from taint.
const aboutReplace = "With -replace, the object is deleted then made again, as after tofa taint, but nothing is kept in the state: a plan that is not applied leaves no trace. What cannot be deleted, or has prevent_destroy, is refused. For a stack, it needs -unit."

// aboutUnreachable tells what happens without some of the machines.
const aboutUnreachable = "A machine that cannot be reached is set aside with all that needs it, and the others go on. The exit code is then 1, whatever was done."

// aboutWaves tells what a wave does.
const aboutWaves = "With -wave, a machine failed when one of its changes or actions did, or was not made. The next waves are not started when a machine of a wave failed, or more of them than -max-failures allows. Any failure gives an exit code of 1."

// commands returns the commands of tofa, in the order of the help.
func commands() []*command {
	return []*command{
		{
			lines: true, name: "init", main: true, arguments: "[options]",
			summary: "install the published providers and the remote modules of a configuration",
			description: []string{
				aboutStack,
				"It is the only command that downloads them. The versions are written in .tofa.lock.hcl, which is to be committed.",
			},
			options: []option{
				{"upgrade", "", "choose the newest versions that fit, instead of the locked ones"},
				{"allow-unsigned", "NAME", "accept this provider, or the providers and the modules of this repository, without a signature; can be repeated"},
				{"platform", "OS_ARCH", "install the providers that run on a machine for its platform too, such as linux_arm64; can be repeated"},
				unitOption,
				{"migrate-state", "", "move the state first to where the configuration keeps it, after a state block was added, changed or removed"},
				{"plan", "FILE", "install the providers of this saved plan, or of those of all its units, instead"},
				lockTimeoutOption, inputOption,
				{"force-copy", "", "move the state as with -migrate-state, without asking"}, {"reconfigure", "", "use the state that is where the configuration tells, and leave the former one where it is"}, {"backend", isFalse, "do not look whether the state is where the configuration keeps it"},
				{"from-module", "SOURCE", "copy first the files of this module, a directory or a remote one, in a directory without configuration"}, {"get", isFalse, "do not install the remote modules: those that are there must do"}, {"lockfile", "MODE", "with readonly, refuse to change .tofa.lock.hcl"},
			},
			idle:    slices.Concat(noValues, noSecret, noTests, noRemote),
			refused: []option{{"lock", isFalse, "a state is only moved under its lock, or another command could lose what it did: use -lock-timeout to wait for it"}, {"backend-config", "PATH", "the state block has all that tells where the state is, as every command reads it there"}, {"plugin-dir", "DIR", aboutMirrors}},
			details: []string{
				"A provider is only installed when its publisher signed it, unless -allow-unsigned names it. Those of the releases of a GitHub repository are checked with the keys of its trust block. The locked versions are kept until -upgrade is given. What is locked and in the cache needs no network.",
				"With -migrate-state, the former state is only deleted once the new one has been read back, and no other state is ever replaced. The other commands refuse to run until the state is where the configuration keeps it. It also changes the form of the state, when encrypted = false is added or removed.",
			},
			examples: []example{
				{"tofa init -upgrade", "Choose the newest versions that fit the configuration."},
				{"tofa init -platform=linux_arm64", "Also install the providers that run on a machine of another platform."},
			},
			run: initialize,
		},
		{
			documents: true, name: "validate", main: true, arguments: "[options] [PATH]",
			summary: "check a configuration, without reaching any machine",
			description: []string{
				"PATH is the directory of the configuration, or of a stack, the working one by default.",
				"It checks the syntax, the blocks, the references and the values, and shows the file and the line of each error. The variables do not need a value.",
			},
			options: []option{varOption, varFileOption, {"json", "", "write the errors as JSON"}, {"no-tests", "", "do not check the files of the tests"}, testDirectoryOption},
			refused: []option{{"unit", "NAME", "it checks all the units of a stack"}, {"lint", "RULES", aboutLint}},
			details: []string{
				"The providers must be installed, but they are not configured. A configuration whose variables have no value is checked with values that are not known.",
			},
			examples: []example{
				{"tofa validate live/prod", "Check all the units of a stack."},
			},
			related: []string{"test", "fmt"},
			run:     withoutInput(validate),
		},
		{
			documents: true, name: "plan", main: true, arguments: "[options]",
			summary: "show the changes to make, without making them",
			description: []string{
				aboutUnits,
				"It compares the configuration, the state and the machines, and changes nothing.",
			},
			options: []option{
				varOption, varFileOption, unitOption, hostOption, labelOption, targetOption, targetFileOption, excludeOption, excludeFileOption, sshOption, parallelismOption,
				replaceOption, waveOption, failuresOption, refreshOnlyOption, refreshOption,
				{"destroy", "", "show what destroy removes, instead of the changes to make"},
				{"out", "FILE", "save the plan in a file, encrypted as the state is, to apply it later"},
				{"json", "", "write the plan as JSON, without the sensitive values"},
				detailedOption,
				inputOption,
				sensitiveOption,
			},
			idle:    noLock,
			refused: []option{{"lint", "RULES", aboutLint}, {"generate-config-out", "FILE", "the configuration has no import block: tofa discover writes the HCL of what is on a machine"}},
			details: []string{
				aboutChoice, aboutTarget, aboutReplace, aboutUnreachable,
				"A resource that changed outside of tofa is shown with its drift: what was last applied and what was found. A sensitive value is only shown with -show-sensitive, and never in the JSON nor in a saved plan.",
				"A saved plan holds the configuration and the values of the variables. It is refused by apply once the state or a machine has changed.",
				"The saved plan of a stack holds the plan of each unit. A unit that reads what the plan of another one changes is left out, and needs another plan after the apply.",
				"With -detailed-exitcode, an output that changes counts as a change, as does all that apply would only write in the state, and a unit of a stack that cannot be planned yet.",
			},
			examples: []example{
				{"tofa plan -var domain=example.org", "Give a value to the variable domain."},
				{"tofa plan -wave=10 -max-failures=1 -out=web.plan", "Save a plan that changes ten machines, then the next ones."},
				{"tofa plan -out=web.plan", "Save the plan, for tofa show and tofa apply."},
				{"tofa plan -destroy -out=removal.plan", "Save the removal of all that is managed, to review it before tofa apply."},
				{"tofa plan -detailed-exitcode", "Tell a CI by the exit code whether there is something to do."},
			},
			related: []string{"apply", "show"},
			run:     withoutInput(showPlan),
		},
		{
			lines: true, name: "apply", main: true, arguments: "[options] [PLAN]",
			summary: "show the changes, ask for a confirmation and make them",
			description: []string{
				aboutUnits + " Given a PLAN that tofa plan saved, make its changes without asking.",
				"The changes of a machine are made one by one, and those of several machines at the same time. A failure stops the rest of its machine and what depends on it. What was done is kept in the state.",
			},
			options: []option{varOption, varFileOption, refreshOnlyOption, refreshOption, {"destroy", "", "remove all that is managed, as tofa destroy"}, unitOption, hostOption, labelOption, targetOption, targetFileOption, excludeOption, excludeFileOption, replaceOption, sshOption, parallelismOption, waveOption, failuresOption, approveOption, lockOption, lockTimeoutOption, inputOption, sensitiveOption, forgetOption},
			refused: []option{{"lint", "RULES", aboutLint}},
			details: []string{
				aboutChoice, aboutTarget, aboutReplace, aboutUnreachable, aboutWaves,
				"After waves that stopped, the next apply starts with the machines that were not finished, and changes nothing else before they are well, with or without -wave.",
				"Only yes confirms. The state is locked from the plan to the last change, and saved after each one. A resource that changed since the plan was shown is not touched.",
			},
			examples: []example{
				{"tofa apply -wave=2", "Change two machines, then the next two once all went well."},
				{"tofa apply -wave=10 -max-failures=20%", "Go on as long as no more than two machines out of ten fail."},
				{"tofa apply -label role=web -label site=paris", "Change only the hosts that have both labels."},
				{"tofa apply -replace='file.motd[\"web1\"]'", "Make an instance again. The quotes keep the shell from changing the address."},
				{"tofa apply web.plan", "Make the changes of a saved plan, without asking."},
			},
			related: []string{"plan", "destroy"},
			run:     apply,
		},
		{
			lines: true, name: "destroy", main: true, arguments: "[options]",
			summary: "remove all that is managed, once confirmed",
			description: []string{
				"The units of a stack are taken backwards, and at the same time when they do not depend on each other.",
				"The configuration is only used to reach the machines and to configure the providers.",
			},
			options: []option{varOption, varFileOption, unitOption, hostOption, labelOption, targetOption, targetFileOption, excludeOption, excludeFileOption, sshOption, parallelismOption, waveOption, failuresOption, approveOption, lockOption, lockTimeoutOption, inputOption, refreshOption, sensitiveOption, forgetOption},
			idle:    []option{{"replace", "ADDRESS", "changes nothing: what is removed is not made again"}},
			refused: []option{{"destroy", "", "it is what the command does"}, {"refresh-only", "", "tofa apply -destroy or -refresh-only does one or the other"}},
			details: []string{
				aboutChoice,
				"With -target, only what is named is removed, not what it depends on. It is refused when something that is left out needs it.",
				"What was on a machine before tofa managed it may stay: a package that was already installed is not removed. The resources with destroy = false are only forgotten.",
			},
			examples: []example{
				{"tofa destroy -unit=web", "Remove one unit of a stack."},
			},
			related: []string{"state rm"},
			run:     destroy,
		},
		{
			name: "completion", arguments: "[options] SHELL",
			summary: "write the script that completes the commands in a shell",
			description: []string{
				"SHELL is bash, zsh or fish. The script goes to the standard output: no file is changed.",
				"It completes the commands, their options, the files and the directories. It never runs tofa, so write it again after an update, unless the shell reads it from this command each time it starts.",
			},
			details: []string{
				"The names of a configuration or of its state, such as those of the resources, are not completed.",
			},
			examples: []example{
				{"source <(tofa completion bash)", "Complete in this shell. In ~/.bashrc, it does so in all the next ones."},
				{"tofa completion zsh >~/.zfunc/_tofa", "Write it for zsh, in a directory of its fpath."},
				{"tofa completion fish >~/.config/fish/completions/tofa.fish", "Write it for fish, which finds it there."},
			},
			run: withoutInput(showCompletion),
		},
		{
			name: "console", arguments: "[options]",
			summary: "show the values of expressions",
			description: []string{
				aboutStack,
				"The expressions are read from the standard input, one on each line, or on several lines while a bracket is open. They can name all that the configuration declares, with the values of the state. exit, or the end of the input, ends it. Nothing is changed.",
			},
			options: []option{varOption, varFileOption, unitOption, sshOption, inputOption, sensitiveOption},
			idle:    noLock,
			refused: []option{{"json", "", "it answers with values, not with events: jsonencode writes one as JSON"}, {"json-into", "FILE", "it answers with values, not with events: jsonencode writes one as JSON"}},
			details: []string{
				"A sensitive value is told and not shown. A value that only the next apply gives is told too. The data sources are read, and the state is neither locked nor written. Without a terminal, the first mistake ends the command with the exit code 1.",
			},
			examples: []example{
				{"echo 'length(var.names)' | tofa console", "Evaluate one expression in a script."},
			},
			related: []string{"output", "metadata functions"},
			run:     console,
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
				varOption, varFileOption, unitOption, sshOption,
			},
			details: []string{
				"What the packages have that is not their default, such as their changed configuration files and their services, is written as resources. Read the result before you keep it: a secret may be left in it.",
			},
			examples: []example{
				{"tofa discover web1 -package=nginx -out=modules/nginx", "Write a module that declares nginx as it is on web1."},
			},
			related: []string{"import"},
			run:     withoutInput(discover),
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
			refused: []option{{"unit", "NAME", "run it in the directory of the source of the unit, with -chdir"}},
			details: []string{
				"README.md needs two lines, between which the documentation is written: <!-- BEGIN_TOFA_DOCS --> and <!-- END_TOFA_DOCS -->. With -write, a README.md that is missing is created with them.",
			},
			examples: []example{
				{"tofa -chdir=modules/nginx docs -check", "Fail in a CI when the documentation is out of date."},
			},
			run: withoutInput(showDocs),
		},
		{
			name: "fmt", arguments: "[options] [PATH...]",
			summary: "write the configuration files in the canonical format",
			description: []string{
				"Each PATH is a file or a directory, the current one by default. The files that change are listed. Given - alone, it formats the standard input to the standard output.",
			},
			options: []option{
				{"check", "", "change nothing, list the files that are not in the canonical format, and fail when there is one"},
				{"diff", "", "show the differences too"},
				{"list", isFalse, "do not list the files that are not in the canonical format"},
				{"write", isFalse, "change nothing"},
				{"recursive", "", "go through the subdirectories too"},
			},
			details: []string{
				"Only the spaces between the words of the language change. A file with an error is left as it is, and the others are still formatted: the exit code is then 2. It is 3 when -check finds a file that is not in the canonical format.",
			},
			examples: []example{
				{"tofa fmt -check -recursive", "Fail in a CI when a file is not in the canonical format."},
			},
			related: []string{"validate"},
			run:     format,
		},
		{
			lines: true, name: "force-unlock", arguments: "[options] ID",
			summary: "remove the lock of a state, once confirmed",
			description: []string{
				"ID is the one of the lock, which the command that finds it shows. Only a state in a bucket needs it: the lock of a local one ends with its command. Check first that the command no longer runs.",
			},
			options: []option{{"force", "", "remove it without asking"}, unitOption},
			idle:    noValues,
			details: []string{
				"A command that has lost its lock stops before its next change, and never replaces the state of another.",
			},
			related: []string{"push"},
			run:     forceUnlock,
		},

		{
			lines: true, name: "get", arguments: "[options]",
			summary: "install the remote modules of a configuration, without its providers",
			description: []string{
				aboutStack,
				"It is the part of init that needs no registry. The versions are written in .tofa.lock.hcl.",
			},
			options: []option{
				{"update", "", "choose the newest versions that fit, instead of the locked ones"},
				{"allow-unsigned", "NAME", "accept the modules of this repository without a signature; can be repeated"},
				unitOption,
			},
			idle: slices.Concat(noValues, noTests),
			details: []string{
				"The git of this computer reaches the repositories, with its own configuration and credentials. A module is checked as init does.",
			},
			examples: []example{
				{"tofa get -update", "Choose the newest versions of the modules, and leave those of the providers."},
			},
			related: []string{"init"},
			run:     withoutInput(getModules),
		},
		{
			name: "graph", arguments: "[options]",
			summary: "show what waits for what, in the DOT language of Graphviz",
			description: []string{
				aboutStack,
				"An arrow goes from what waits to what it waits for.",
			},
			options: []option{{"type", "TYPE", "draw this operation: plan, plan-refresh-only for what is managed, plan-destroy for the order in which destroy removes it, or apply for the changes of a saved plan. It is plan by default, or apply with -plan"}, {"plan", "FILE", "draw this saved plan, instead of the configuration"}, varOption, varFileOption, unitOption},
			idle:    []option{{"draw-cycles", "", "changes nothing: a cycle is an error, which names all that is in it"}, {"module-depth", "NUMBER", "changes nothing: the modules are always drawn"}},
			details: []string{
				"As validate, it reaches no machine and needs no value for the variables. With -type=plan-destroy, it reads the state.",
			},
			examples: []example{
				{"tofa graph | dot -Tsvg >graph.svg", "Draw the graph with Graphviz."},
			},
			run: withoutInput(showGraph),
		},
		{
			name: "history", arguments: "[options]",
			summary: "show who changed the state, when, and what was done",
			description: []string{
				"The last command comes first. Each one that changed something, or tried to, is there with its changes and their results.",
				"The history is kept with the state, in the same form. It has the addresses, and never a value, a content nor an error.",
			},
			options: []option{
				{"last", "N", "show the last N commands, instead of 20"},
				{"json", "", "write it as JSON"},
				unitOption,
			},
			details: []string{
				"The last 500 commands are kept. A command is written before its first change: one that was killed is there too, without an end, and what it had not told yet is not known.",
				"The user, the computer, its clock and the name that TOFA_ACTOR gives are what the command was told: they are declared, and nothing proves them.",
				"The commit is the one of git that the configuration was at. It does not tell whether files had changes that were not committed.",
			},
			examples: []example{
				{"tofa history -last=5", "Show the last five commands."},
				{"tofa history -json -unit=web", "Give the history of a unit of a stack to another program."},
			},
			related: []string{"show", "state", "state push"},
			run:     withoutInput(showHistory),
		},
		{
			lines: true, name: "import", arguments: "[options] ADDRESS ID",
			summary: "start managing an object of a provider that already exists",
			description: []string{
				"ADDRESS is the one of a declared resource, and ID what its provider names the object by. The object is not changed.",
			},
			options: []option{varOption, varFileOption, unitOption, sshOption, lockOption, lockTimeoutOption, inputOption},
			idle:    slices.Concat(noSecret, noRemote, []option{{"parallelism", "N", "changes nothing: a single object is read"}}),
			refused: []option{{"config", "DIR", "the configuration also tells where the state is: choose it with -chdir=DIR, before import"}},
			details: []string{
				"What is on a machine needs no import: apply adopts what is already there. The ID is in no message and in no log, as it may be a secret.",
			},
			examples: []example{
				{"tofa import random_uuid.id aabbccdd-eeff-0011-2233-445566778899", "Manage a value that exists."},
			},
			related: []string{"state rm", "discover"},
			run:     withoutInput(importObject),
		},
		{
			name:    "metadata",
			alone:   127,
			summary: "show what tofa knows, for other programs",
			description: []string{
				"Each subcommand writes JSON.",
			},
			subcommands: []*command{
				{
					name: "metadata functions", arguments: "[options]",
					summary: "show the functions that the expressions can call, as JSON",
					description: []string{
						"Each function has the types of its parameters and of its result. dynamic is any type.",
					},
					options: []option{{"json", "", "write JSON, as without it"}},
					run:     withoutInput(showFunctions),
				},
			},
		},
		{
			lines: true, name: "login", arguments: "[options] HOST",
			summary: "keep the token of a registry of providers",
			description: []string{
				"HOST is the one of the registry, such as registry.example.org. The token is typed, without being shown, or read from the standard input. It is only sent to this host, over HTTPS.",
			},
			idle:    slices.Concat(noValues, noSecret),
			options: []option{inputOption},
			details: []string{
				"The token is kept in clear, in a file that only its user can read. It is not tried, and no browser is opened: create it on the site of the registry. The tokens of OpenTofu are not read.",
			},
			examples: []example{
				{"tofa login registry.example.org <token.txt", "Take the token from a file, never from an argument, which other programs can see."},
			},
			related: []string{"logout", "init"},
			run:     login,
		},
		{
			lines: true, name: "logout", arguments: "[options] HOST",
			summary: "forget the token of a registry of providers",
			description: []string{
				"The token is removed from this computer only: it is still valid until the registry revokes it.",
			},
			examples: []example{
				{"tofa logout registry.example.org", "Forget the token of this registry."},
			},
			related: []string{"login"},
			run:     withoutInput(logout),
		},

		{
			documents: true, name: "output", arguments: "[options] [NAME]",
			summary: "show the outputs of the last apply, or one of them",
			description: []string{
				"NAME is an output, whose value is then written as in the configuration, even if it is sensitive.",
			},
			options: []option{
				{"raw", "", "write only the value of NAME, without quotes nor a line end: a text, a number or a boolean"},
				{"json", "", "write them as JSON, with the sensitive values"},
				unitOption,
				sensitiveOption,
			},
			idle: noValues,
			details: []string{
				"A sensitive output is hidden, unless its name or -json asks for it. With NAME, -json writes only its value.",
			},
			examples: []example{
				{"tofa output url", "Show one value."},
				{"tofa output -raw key >key.pem", "Write a value as it is, for another program."},
				{"tofa -chdir=live/web output", "Show the outputs of another configuration."},
			},
			related: []string{"state"},
			run:     withoutInput(showOutput),
		},
		{
			name: "providers", arguments: "[options]",
			summary: "show which module needs which provider",
			description: []string{
				aboutStack,
				"The versions are those that .tofa.lock.hcl has. The remote modules must be installed.",
			},
			options: []option{unitOption},
			idle:    slices.Concat(noValues, noTests),
			related: []string{"init", "version"},
			run:     withoutInput(showProviders),
			subcommands: []*command{
				{
					lines: true, name: "providers lock", arguments: "[options] [PROVIDER...]",
					summary: "add the hashes of the providers for other platforms to the lock file",
					description: []string{
						"Each PROVIDER is an address such as hashicorp/random; all of them without any. The providers are downloaded and checked, then thrown away: init installs them.",
					},
					options: []option{platformsOption, unsignedOption, unitOption},
					idle:    noValues,
					refused: []option{{"fs-mirror", "DIR", aboutMirrors}, {"net-mirror", "URL", aboutMirrors}, {"oci-mirror", "TEMPLATE", aboutMirrors}},
					details: []string{
						"init adds the hash of the platform it runs on, so the lock file changes when the first person with another computer runs it. This command adds them all at once. It downloads each provider again, whatever the cache has.",
					},
					examples: []example{
						{"tofa providers lock -platform=linux_amd64 -platform=darwin_arm64", "Lock the providers for the computers of a team."},
					},
					related: []string{"init", "providers mirror"},
					run:     withoutInput(lockProviders),
				},
				{
					lines: true, name: "providers mirror", arguments: "[options] TARGET",
					summary: "copy the providers to a directory, to use them without a network",
					description: []string{
						"TARGET gets them as the cache of tofa has them: with TOFA_CACHE_DIR=TARGET, init takes them there. Their hashes are added to .tofa.lock.hcl.",
					},
					options: []option{platformsOption, unsignedOption, unitOption},
					idle:    noValues,
					details: []string{
						"The remote modules are not copied: get installs them. The directories of TARGET/providers are HOST/NAMESPACE/TYPE/VERSION/OS_ARCH, those of an unpacked filesystem mirror of tofu.",
					},
					examples: []example{
						{"tofa providers mirror -platform=linux_amd64 /media/usb/tofa", "Take the providers to a computer that has no network."},
					},
					related: []string{"init", "providers lock"},
					run:     withoutInput(mirrorProviders),
				},
				{
					name: "providers schema", arguments: "[options]",
					summary: "show what the providers manage, as JSON",
					description: []string{
						"It has the arguments of their configuration, of their resources and of their data sources. The providers must be installed: they are started on this computer, without any configuration.",
					},
					options: []option{{"json", "", "write JSON, as without it"}, unitOption},
					idle:    noValues,
					details: []string{
						"provider_schemas has the providers by address, or by path for a program, with the names of tofu providers schema -json.",
					},
					related: []string{"providers", "docs"},
					run:     withoutInput(showSchemas),
				},
			},
		},
		{
			name: "push", arguments: "[options]",
			summary: "send to its bucket the state that a former command could not send",
			description: []string{
				"A command that loses the network keeps its state in .tofa/unsent. Nothing else can be done with the state until it is sent.",
			},
			options: []option{unitOption},
			details: []string{
				"It refuses to replace a state that another command changed in the meantime.",
			},
			related: []string{"force-unlock", "init"},
			run:     withoutInput(push),
		},
		{
			lines: true, name: "refresh", arguments: "[options]",
			summary: "record in the state what is there, without changing it",
			description: []string{
				aboutUnits,
				"It is apply -refresh-only -auto-approve: what changed outside of tofa is no longer told as a drift, and what is gone is no longer managed until the next apply makes it again. Nothing changes but the state. plan -refresh-only shows it first.",
			},
			options: []option{varOption, varFileOption, unitOption, hostOption, labelOption, sshOption, parallelismOption, lockOption, lockTimeoutOption, inputOption, targetOption, targetFileOption, excludeOption, excludeFileOption, sensitiveOption},
			idle:    []option{{"refresh-only", "", "changes nothing: refresh does only that"}, {"destroy", "", "changes nothing: refresh only records what is there"}, {"refresh", isFalse, "changes nothing: refresh always reads what is there"}, {"replace", "ADDRESS", "changes nothing: refresh makes nothing again"}},
			refused: []option{{"lint", "RULES", aboutLint}},
			details: []string{
				"The state that was there is copied in .tofa/backups first. The outputs stay those of the last apply. A content that was found is not kept, only its sum. plan and apply do not need this command: they read what is there each time.",
			},
			related: []string{"plan", "apply", "state push"},
			run:     withoutInput(refresh),
		},
		{
			name: "run", arguments: "[options] ACTION",
			summary: "do one action, once confirmed",
			description: []string{
				"ACTION is the address of a declared action, such as action.command.backup.",
			},
			options: []option{varOption, varFileOption, unitOption, sshOption, parallelismOption, waveOption, approveOption, lockOption, lockTimeoutOption, inputOption},
			details: []string{
				"An action also runs when a change triggers it, during apply.",
			},
			examples: []example{
				{"tofa run action.command.backup -auto-approve", "Do an action without asking."},
			},
			related: []string{"apply"},
			run:     runAction,
		},
		{
			documents: true, name: "show", arguments: "[options] [PLAN]",
			summary: "show the state or a saved plan, without reaching any machine",
			description: []string{
				"PLAN is the file that plan -out wrote. Without it, the state is shown.",
			},
			options: []option{{"json", "", "write it as JSON, without the sensitive values"}, unitOption, sensitiveOption, {"state", "", "show the state, as without any other option"}, {"plan", "FILE", "show this saved plan"}, {"config", "", "with -json, write what the files of the configuration declare"}, {"module", "DIR", "with -json, write what the files of this directory declare"}},
			idle:    noValues,
			details: []string{
				"The JSON of the state has the resources by address, with the attributes as they were last applied. The contents are left out.",
				"A saved plan is shown as plan showed it. The configuration may have changed since: the plan has its own copy. The key of the state is needed to read it.",
			},
			examples: []example{
				{"tofa show", "Show what is managed, as it was last applied."},
				{"tofa show -json web.plan", "Give the plan to another program."},
				{"tofa show -json -unit=web", "Give what a unit of a stack manages to another program."},
			},
			related: []string{"plan", "apply", "state", "state show"},
			run:     withoutInput(show),
		},
		{
			name:    "state",
			summary: "look at what is managed, and change it with care",
			description: []string{
				"The state of a configuration tells what is managed. show writes all of it, and these subcommands look at a part of it or edit it: nothing on the machines changes.",
			},
			related:     []string{"show", "output"},
			alone:       127,
			subcommands: stateCommands(),
		},
		{
			lines: true, name: "taint", arguments: "[options] ADDRESS",
			summary: "make the next apply replace an object",
			description: []string{
				"ADDRESS is the one of an instance, as state list shows it. Only the state is changed now. What was there before tofa managed it cannot be replaced.",
			},
			options: []option{unitOption, lockOption, lockTimeoutOption, {"allow-missing", "", "only warn when nothing is managed at the address"}},
			idle:    slices.Concat(noValues, noRemote),
			details: []string{
				"The state that was there is copied in .tofa/backups first. The plan shows the replacement before it is made. To replace an object without changing the state first, use apply -replace. For an action, use tofa run.",
			},
			examples: []example{
				{"tofa taint 'file.motd[\"web1\"]'", "Make an instance again. The quotes keep the shell from changing the address."},
			},
			related: []string{"untaint", "state list", "plan", "apply"},
			run:     withoutInput(taint),
		},
		{
			lines: true, name: "test", arguments: "[options]",
			summary: "run the tests of a configuration or of a module, without any machine unless one is named",
			description: []string{
				"The tests of a configuration are in its directory named tests.",
				"With -machine, the tests that have apply = true are also applied, on a disposable machine: an apply, a second plan that must have nothing to do, the assertions, then the removal of all that was made. Nothing asks before.",
			},
			options: []option{
				{"machine", "HOST=[USER@]ADDRESS[:PORT]", "put this disposable machine, reached over SSH, in the place of a host; can be repeated"},
				sshOption,
				varOption, varFileOption, {"filter", "FILE", "only run the tests of this file, such as tests/web.hcl; can be repeated"}, {"verbose", "", "show what each test evaluates: the resources, the actions and the outputs with their values, and the plan of a test that is applied"}, testDirectoryOption,
			},
			refused: []option{{"unit", "NAME", "run it in the directory of the source of the unit, with -chdir"}},
			details: []string{
				"A test gives values to the variables and tells the conditions that the configuration must then meet. It exits with 1 when one fails.",
				"No address of the files is used with -machine, and a host without a machine is an error. The state is a temporary one. What was made is removed after a failure or an interruption too; a second interruption stops at once and leaves it. What was there before the test and that it changes does not come back.",
			},
			examples: []example{
				{"tofa -chdir=modules/motd test", "Run the tests of a module, without any machine."},
				{"tofa -chdir=modules/motd test -machine web=root@10.0.0.5", "Also apply those that ask for it, on a machine that can be lost."},
			},
			related: []string{"validate"},
			run:     withoutInput(test),
		},

		{
			lines: true, name: "untaint", arguments: "[options] ADDRESS",
			summary: "keep an object that the next apply would replace",
			description: []string{
				"It takes taint back. It also keeps an object whose creation failed, once it is known to be right.",
			},
			options: []option{unitOption, lockOption, lockTimeoutOption, {"allow-missing", "", "only warn when nothing is managed at the address"}},
			idle:    slices.Concat(noValues, noRemote),
			related: []string{"taint"},
			run:     withoutInput(untaint),
		},
		{
			name: "version", arguments: "[options]",
			summary: "show the version of tofa, and of the providers of a configuration",
			description: []string{
				"The versions of the providers are those of its lock file. tofa -version is the same command.",
			},
			options: []option{{"json", "", "write them as JSON"}},
			examples: []example{
				{"tofa version -json", "Give the versions to another program."},
			},
			related: []string{"init"},
			run:     withoutInput(showVersion),
		},
		{
			name:    "workspace",
			alone:   ExitError,
			summary: "keep several states of one configuration",
			description: []string{
				"Each workspace of a configuration has its own state. The default one is where the state is without workspaces. A stack has none: its units have a state each.",
			},
			details: []string{
				"The state of a workspace is in .tofa/workspaces/NAME, or under PATH/workspaces/NAME in a bucket.",
			},
			related: []string{"state", "init"},
			subcommands: []*command{
				{
					lines: true, name: "workspace delete", arguments: "[options] NAME",
					summary: "delete a workspace and its state",
					description: []string{
						"What it manages is not removed: a workspace that still manages something is refused. The default workspace and the selected one cannot be deleted.",
					},
					options: []option{{"force", "", "also when it still manages something, which nothing manages then"}, lockOption, lockTimeoutOption},
					idle:    noValues,
					details: []string{
						"The last state is kept in .tofa/deleted: state push can put it in a new workspace.",
					},
					related: []string{"destroy", "state push"},
					run:     withoutInput(deleteWorkspace),
				},
				{
					lines: true, name: "workspace list", arguments: "[options]",
					summary: "list the workspaces, with a star before the one that is used",
					description: []string{
						"They are those that this computer knows and, for a state in a bucket, those that have a state there.",
					},
					idle:    noValues,
					related: []string{"workspace select"},
					run:     withoutInput(listWorkspaces),
				},
				{
					lines: true, name: "workspace new", arguments: "[options] NAME",
					summary: "create a workspace and select it",
					description: []string{
						"Its state is empty: the next apply creates all that the configuration declares, or adopts what is already right.",
					},
					idle: slices.Concat(noValues, noLock),
					details: []string{
						"All the workspaces have the same hosts and the same resources. Give other values to the variables, or two workspaces manage the same thing and each one undoes what the other did.",
					},
					examples: []example{
						{"tofa workspace new staging", "Create a workspace for the tests."},
					},
					related: []string{"workspace select", "workspace delete"},
					run:     withoutInput(newWorkspace),
				},
				{
					lines: true, name: "workspace select", arguments: "[options] NAME",
					summary: "have the next commands work on a workspace",
					description: []string{
						"The choice is kept on this computer, next to the state. TOFA_WORKSPACE goes before it.",
					},
					options: []option{{"or-create", "", "create the workspace when there is none of this name"}},
					idle:    noValues,
					examples: []example{
						{"tofa workspace select default", "Go back to the first state."},
						{"TOFA_WORKSPACE=staging tofa plan", "Use another workspace for one command."},
						{"tofa workspace select -or-create review-12", "Have a CI use a workspace, new or not."},
					},
					related: []string{"workspace list", "workspace new"},
					run:     withoutInput(selectWorkspace),
				},
				{
					name: "workspace show", arguments: "[options]",
					summary: "show the name of the workspace that is used",
					description: []string{
						"It is the default one, the one that was selected, or the one that TOFA_WORKSPACE names.",
					},
					idle:    noValues,
					related: []string{"workspace list"},
					run:     withoutInput(showWorkspace),
				},
			},
		},
	}
}
