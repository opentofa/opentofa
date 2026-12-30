// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Limit tells how many machines of a wave may fail while the next one still starts: a
// number, or a share of the machines of the wave. The zero value allows none.
type Limit struct {
	Number  int `json:"number,omitempty"`
	Percent int `json:"percent,omitempty"`
}

// ParseLimit reads a number of machines, such as 2, or a share of a wave, such as 20%.
func ParseLimit(text string) (Limit, error) {
	digits, isShare := strings.CutSuffix(text, "%")
	number, err := strconv.ParseUint(digits, 10, 31)
	if err != nil || isShare && number > 100 {
		return Limit{}, errors.New("the machines that may fail are a number, such as 2, or a share of the wave, from 0% to 100%")
	}
	if isShare {
		return Limit{Percent: int(number)}, nil
	}
	return Limit{Number: int(number)}, nil
}

func (l Limit) String() string {
	if l.Percent > 0 {
		return fmt.Sprintf("%d%%", l.Percent)
	}
	return strconv.Itoa(l.Number)
}

// allows tells whether the next wave starts after some failures among the machines of one.
func (l Limit) allows(failed, size int) bool {
	if l.Percent > 0 {
		return failed*100 <= l.Percent*size
	}
	return failed <= l.Number
}

// text tells when the waves stop.
func (l Limit) text() string {
	switch {
	case l.Percent > 0:
		return fmt.Sprintf("when more than %d%% of the machines of a wave fail", l.Percent)
	case l.Number > 0:
		return fmt.Sprintf("when more than %d of the machines of a wave fail", l.Number)
	}
	return "when a machine of a wave fails"
}
