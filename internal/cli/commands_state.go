// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import "slices"

var trialOption = option{"dry-run", "", "only tell what would be done"}

// stateCommands returns the subcommands of state.
func stateCommands() []*command {
	return []*command{
		{
			lines: true, name: "state list", arguments: "[options] [ADDRESS...]",
			summary: "list the addresses of what is managed",
			description: []string{
				"With an ADDRESS, list only what it names: a resource with its instances, such as file.motd, what a module has, such as module.web, or what is on a host, such as host.web1. An address that names nothing is an error.",
			},
			options: []option{unitOption, {"id", "ID", "only list what has this attribute id"}},
			idle:    noValues,
			examples: []example{
				{"tofa state list module.web", "List what a module has."},
				{"tofa state list host.web1", "List what is on a host."},
			},
			related: []string{"state show"},
			run:     withoutInput(listState),
		},
		{
			lines: true, name: "state mv", arguments: "[options] SOURCE DESTINATION",
			summary: "give another address to what is managed",
			description: []string{
				"SOURCE is the address of a resource, with all its instances or with the key of one, of an action or of a module. The type stays the same. What depends on it follows. Nothing else is changed: the configuration must have the new address.",
			},
			options: []option{trialOption, unitOption, lockOption, lockTimeoutOption},
			idle:    slices.Concat(noValues, noRemote),
			details: []string{
				"The state that was there is copied in .tofa/backups first. To do the same for everyone who uses the configuration, declare a moved block: it is planned and reviewed as any change.",
			},
			examples: []example{
				{"tofa state mv file.motd file.welcome", "Follow the new name of a resource."},
				{"tofa state mv file.motd 'file.motd[\"web1\"]'", "Follow the for_each that a resource now has."},
			},
			related: []string{"state list"},
			run:     withoutInput(moveState),
		},
		{
			name: "state pull", arguments: "[options]",
			summary: "write the whole state to the standard output, as it is kept",
			description: []string{
				"It is encrypted with the key of the states, unless the configuration keeps it in clear: it then has all the secrets. tofa show shows it without them.",
			},
			options: []option{unitOption},
			idle:    noValues,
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
			lines: true, name: "state push", arguments: "[options] FILE",
			summary: "replace the whole state by the one of a file",
			description: []string{
				"FILE is what state pull wrote, one of the copies in .tofa/backups, or a state in clear. Given -, it is read from the standard input. A state that is older, or the one of something else, is refused.",
				"It is not push, which sends the state that a former command could not send.",
			},
			options: []option{{"force", "", "replace the state even by an older one"}, unitOption, lockOption, lockTimeoutOption},
			idle:    slices.Concat(noValues, noRemote),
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
			lines: true, name: "state replace-provider", arguments: "[options] FROM TO",
			summary: "give the objects of a provider to another one, once confirmed",
			description: []string{
				"FROM and TO are the names that the configuration gives to the providers, such as random, and not their addresses: the state only has the names.",
			},
			options: []option{approveOption, unitOption, lockOption, lockTimeoutOption},
			idle:    slices.Concat(noValues, noRemote),
			details: []string{
				"The state that was there is copied in .tofa/backups first. The new provider must have the types of the former one. The address of a provider, such as registry.opentofu.org/hashicorp/random, is only in the configuration and in .tofa.lock.hcl: a change there needs tofa init, and nothing in the state.",
			},
			examples: []example{
				{"tofa state replace-provider random chance", "Follow the new name of a provider."},
			},
			run: replaceProvider,
		},
		{
			lines: true, name: "state rm", arguments: "[options] ADDRESS...",
			summary: "stop managing resources, without reaching the machines",
			description: []string{
				"Each ADDRESS is one that state list knows: a resource with its instances, such as file.motd, a module or a host, such as host.web1. Nothing is deleted: only the state changes.",
			},
			options: []option{trialOption, unitOption, lockOption, lockTimeoutOption},
			idle:    slices.Concat(noValues, noRemote),
			details: []string{
				"The state that was there is copied in .tofa/backups first. A resource that is still declared is created by the next apply, or adopted if it is already right. To do the same for everyone who uses the configuration, declare a removed block.",
				"To delete it from the machine too, remove it from the configuration and apply. When waves stopped on a host, the next apply no longer starts with it.",
			},
			examples: []example{
				{"tofa state rm module.web", "Stop managing all that a module has."},
				{"tofa state rm host.web1", "Forget all that was on a machine that no longer exists."},
			},
			related: []string{"destroy", "import", "state list"},
			run:     withoutInput(removeState),
		},
		{
			documents: true, name: "state show", arguments: "[options] ADDRESS",
			summary: "show the attributes of a resource, as they were last applied",
			description: []string{
				"The sensitive values are hidden.",
			},
			options: []option{{"json", "", "write them as JSON, as they are in tofa show -json"}, unitOption, sensitiveOption},
			idle:    noValues,
			examples: []example{
				{"tofa state show 'file.motd[\"web1\"]'", "Show an instance. The quotes keep the shell from changing the address."},
			},
			related: []string{"state list"},
			run:     withoutInput(showManaged),
		},
	}
}
