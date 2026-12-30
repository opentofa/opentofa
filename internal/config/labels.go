// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"strings"

	"github.com/zclconf/go-cty/cty"
)

// labelsName is the argument of a host with the labels that choose it, a map of texts. It
// tells nothing of the machine.
const labelsName = "labels"

// checkHostLabels returns what is wrong with a known map of labels, some of which may have an
// unknown value.
func checkHostLabels(labels cty.Value) string {
	for name, value := range labels.AsValueMap() {
		switch {
		case name == "" || strings.Contains(name, "="):
			return "The name of a label is not empty and has no =, which -label NAME=VALUE needs."
		case value.IsKnown() && value.IsNull():
			return "The label " + name + " has no value."
		}
	}
	return ""
}

// orNoLabel returns a map of labels, empty without one.
func orNoLabel(labels cty.Value) cty.Value {
	if labels.IsNull() {
		return cty.MapValEmpty(cty.String)
	}
	return labels
}

// Labels returns the labels of a host. Those that are not known are not there, and complete
// tells that there are none.
func (h *Host) Labels() (labels map[string]string, complete bool) {
	labels = map[string]string{}
	if !h.Value.Type().HasAttribute(labelsName) {
		return labels, true
	}
	value := h.Value.GetAttr(labelsName)
	if !value.IsKnown() || !value.Type().IsMapType() {
		return labels, false
	}
	complete = true
	for name, one := range value.AsValueMap() {
		if !one.IsKnown() || one.IsNull() {
			complete = false
			continue
		}
		labels[name] = one.AsString()
	}
	return labels, complete
}
