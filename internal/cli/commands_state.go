// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

// stateCommands returns the subcommands of state.
func stateCommands() []*command {
	return []*command{
		{
			name: "state list", arguments: "[options] [ADDRESS...]",
			summary: "list the addresses of what is managed",
			description: []string{
				"With an ADDRESS, list only what it names: a resource with its instances, such as file.motd, what a module has, such as module.web, or what is on a host, such as host.web1. An address that names nothing is an error.",
			},
			options: []option{unitOption},
			examples: []example{
				{"tofa state list module.web", "List what a module has."},
				{"tofa state list host.web1", "List what is on a host."},
			},
			related: []string{"state show"},
			run:     withoutInput(listState),
		},
		{
			name: "state pull", arguments: "[options]",
			summary: "write the whole state to the standard output, as it is kept",
			description: []string{
				"It is encrypted with the key of the states, unless the configuration keeps it in clear: it then has all the secrets. tofa show shows it without them.",
			},
			options: []option{unitOption},
			refused: []string{"var"},
			details: []string{
				"Whatever state it was, a later state push takes it: it is a way to keep a copy elsewhere.",
			},
			examples: []example{
				{"tofa state pull >copy.age", "Keep a copy of the state."},
			},
			related: []string{"state push"},
			run:     withoutInput(pullState),
		},
		{
			name: "state push", arguments: "[options] FILE",
			summary: "replace the whole state by the one of a file",
			description: []string{
				"FILE is what state pull wrote, one of the copies in .tofa/backups, or a state in clear. Given -, it is read from the standard input. A state that is older, or the one of something else, is refused.",
				"It is not push, which sends the state that a former command could not send.",
			},
			options: []option{{"force", "", "replace the state even by an older one"}, unitOption},
			details: []string{
				"The number of the state grows, so that a plan that was saved before is refused. The state that was there is copied in .tofa/backups first. The contents that tofa keeps to show the differences are not in a state: they come back with the next changes.",
			},
			examples: []example{
				{"tofa state push copy.age", "Put back a copy, if nothing was applied since."},
			},
			related: []string{"state pull", "push"},
			run:     pushState,
		},
		{
			name: "state rm", arguments: "[options] ADDRESS",
			summary: "stop managing a resource or a host, without reaching the machine",
			description: []string{
				"ADDRESS is the one of a resource, such as file.motd, or a host, such as host.web1, whose resources are all forgotten. Nothing is deleted: only the state changes.",
			},
			options: []option{unitOption},
			details: []string{
				"The next plan proposes to adopt or to create what is still declared. To delete it from the machine too, remove it from the configuration and apply.",
			},
			examples: []example{
				{"tofa state rm host.web1", "Forget all that was on a machine that no longer exists."},
			},
			related: []string{"destroy", "import"},
			run:     withoutInput(removeState),
		},
		{
			name: "state show", arguments: "[options] ADDRESS",
			summary: "show the attributes of a resource, as they were last applied",
			description: []string{
				"The sensitive values are hidden.",
			},
			options: []option{{"json", "", "write them as JSON, as they are in tofa show -json"}, unitOption},
			examples: []example{
				{"tofa state show 'file.motd[\"web1\"]'", "Show an instance. The quotes keep the shell from changing the address."},
			},
			related: []string{"state list"},
			run:     withoutInput(showManaged),
		},
	}
}
