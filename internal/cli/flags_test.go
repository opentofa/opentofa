// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package cli

import (
	"fmt"
	"strings"
	"testing"
)

func TestFlags(t *testing.T) {
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"nothing":                 {nil, `[] false "" 3 []`},
		"one dash":                {[]string{"-text", "a", "-auto-approve", "-number=5"}, `[] true "a" 5 [a]`},
		"two dashes":              {[]string{"--text", "a", "--auto-approve", "--number=5"}, `[] true "a" 5 [a]`},
		"an equals sign":          {[]string{"-text=a=b"}, `[] false "a=b" 3 [a=b]`},
		"several times":           {[]string{"-text=a,b", "-text", "c"}, `[] false "c" 3 [a,b c]`},
		"after the arguments":     {[]string{"one", "-auto-approve", "two", "-text", "a"}, `[one two] true "a" 3 [a]`},
		"false":                   {[]string{"-auto-approve=false"}, `[] false "" 3 []`},
		"after two dashes":        {[]string{"-auto-approve", "--", "-text", "a"}, `[-text a] true "" 3 []`},
		"the standard input":      {[]string{"-", "-auto-approve", "next"}, `[- next] true "" 3 []`},
		"a dash as a value":       {[]string{"-text", "-", "-auto-approve"}, `[] true "-" 3 [-]`},
		"spaces stay":             {[]string{" one ", "-text=a ", "-text", " -b "}, `[ one ] false " -b " 3 [a   -b ]`},
		"an empty value":          {[]string{"-text", "", "", "-auto-approve"}, `[] true "" 3 []`},
		"an empty value of equal": {[]string{"-text=", "one"}, `[one] false "" 3 []`},
		"a value like an option":  {[]string{"-text", "-auto-approve"}, `[] false "-auto-approve" 3 [-auto-approve]`},
	} {
		t.Run(name, func(t *testing.T) {
			flags := newFlags("test")
			yes, number := flags.Bool("auto-approve", false), flags.Int("number", 3)
			text, all := "", []string{}
			flags.Func("text", func(one string) error { text, all = one, append(all, one); return nil })
			if err := flags.parse(tt.args); err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%s %t %q %d %s", flags.Args(), *yes, text, *number, all); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestFlagsRefuse(t *testing.T) {
	for line, want := range map[string]string{
		"-other":          "flag provided but not defined: -other",
		"--other=a":       "flag provided but not defined: -other",
		"-number":         "flag needs an argument: -number",
		"-number=a":       `invalid value "a" for flag -number: it is a whole number`,
		"-auto-approve=a": `invalid value "a" for flag -auto-approve: it is true or false`,
		"a -h":            "help",
	} {
		flags := newFlags("test")
		flags.Bool("auto-approve", false)
		flags.Int("number", 3)
		if err := flags.parse(strings.Fields(line)); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %s", line, err, want)
		}
	}
}
