// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"errors"
	"time"
)

// The options that change the view of a command, wherever it has them.
var (
	lockOption        = option{"lock", isFalse, "do not lock the state. Dangerous: another command may change it at the same time, and one of the two is lost"}
	lockTimeoutOption = option{"lock-timeout", "DURATION", "wait for this long when another command holds the lock of the state, such as 30s or 5m"}
	sensitiveOption   = option{"show-sensitive", "", "show the sensitive values in the texts. They then stay in the terminal, and in the logs of a CI"}
	inputOption       = option{"input", isFalse, "ask nothing: what would be asked is an error"}
)

// addOptions adds the options of a command that work the same way in all the commands that
// have them: those that change its view, those that change nothing and those that are refused.
func (c *command) addOptions(flags *flagSet, shown *view) {
	if c.lines {
		flags.BoolVar(&shown.eventsOut, "json")
		flags.StringVar(&shown.eventsFile, "json-into")
	}
	for _, option := range c.options {
		switch option.name {
		case lockOption.name:
			flags.add([]string{lockOption.name}, not(&shown.unlocked), true)
		case lockTimeoutOption.name:
			flags.Func(lockTimeoutOption.name, func(text string) (err error) {
				if shown.lockTimeout, err = time.ParseDuration(text); err != nil || shown.lockTimeout < 0 {
					return errors.New("it is a duration, such as 30s or 5m")
				}
				return nil
			})
		case sensitiveOption.name:
			flags.BoolVar(&shown.sensitive, sensitiveOption.name)
		case inputOption.name:
			flags.add([]string{inputOption.name}, not(&shown.asksNothing), true)
		}
	}
	for _, option := range c.idle {
		if option.isBool() {
			flags.Bool(option.name, false)
		} else {
			flags.String(option.name)
		}
	}
	for _, option := range c.refused {
		flags.add([]string{option.name}, func(string) error {
			flags.refused = "tofa has no -" + option.name + " here: " + option.text
			return errors.New("refused")
		}, option.isBool())
	}
}

func (o option) isBool() bool { return o.value == "" || o.value == isFalse }
