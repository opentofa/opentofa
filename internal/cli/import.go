// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/opentofa/opentofa/internal/plan"
	"github.com/opentofa/opentofa/internal/provider/registry"
)

// importObject starts to manage an object of a provider that already exists.
func importObject(args []string, stdout, stderr io.Writer) int {
	const missing = "import needs the address of a resource, such as random_uuid.name, then the ID of an object. An ID that starts with a dash comes after --"
	flags := newFlags("import")
	sshConfig := addSSHConfig(flags)
	from, code, ok := parseAfter(2, missing, flags, args, stdout, stderr)
	if !ok {
		return code
	}
	if flags.Arg(1) == "" {
		return usageError(stderr, missing)
	}
	from.sshConfig = *sshConfig
	from, err := one(from)
	if err == nil {
		err = from.fill()
	}
	if err != nil {
		return failure(stderr, err)
	}
	return importIn(from, flags.Arg(0), flags.Arg(1), stdout, stderr)
}

// importIn imports an object in the state of a configuration, or of a unit.
func importIn(from source, address, id string, stdout, stderr io.Writer) int {
	saved, key, err := store(from)
	if err != nil {
		return failure(stderr, err)
	}
	defer func() { warnNewKey(stderr, saved, key) }()
	unlock, err := lock(saved, stderr)
	if err != nil {
		return failure(stderr, err)
	}
	defer unlock()
	recorded, err := saved.Read()
	if err != nil {
		return failure(stderr, err)
	}
	_, _ = io.WriteString(stderr, paint(stderr, yellow, saved.Notice()))
	engine := plan.NewEngine(context.Background(), registry.NewInstalled(from.dir))
	defer engine.Close()
	// The other objects are only needed to configure the providers.
	engine.Recall(recorded)
	engine.ReadRemoteStates(remoteOutputs)
	connector := from.connector()
	engine.OpenTunnels(connector.Tunnel)
	engine.SendProviders(connector.Send, stderr)
	configuration, diags := from.load(engine)
	if diags.HasErrors() {
		return report(stderr, configuration, diags)
	}
	imported, importDiags := plan.Import(configuration, saved, address, id)
	if code := report(stderr, configuration, append(diags, importDiags...)); code != ExitOK {
		return code
	}
	text := address + ": imported, nothing else was changed\n"
	if imported.ID != "" {
		text += "  id: " + imported.ID + "\n"
	}
	if len(imported.Others) > 0 {
		text += fmt.Sprintf("The provider also gave %s, not imported.\n", harmless(strings.Join(imported.Others, ", ")))
	}
	return printTo(stdout, text+"To see what the next apply will change, run tofa plan.\n")
}
