package coreruntime

import (
	"slices"
	"strings"

	"github.com/hacrubin/hacbox/core-shared/topology"
)

// ConnectionNames belongs to one running tracker and uses its lock. Only
// compiled node tags may be renamed. Routing and accounting keep the raw tags.
type ConnectionNames map[string]string

func NewConnectionNames(names map[string]string) ConnectionNames {
	var labels ConnectionNames
	for tag, name := range names {
		if _, ok := topology.ParseProfileIDFromTag(tag); !ok {
			continue
		}
		if labels == nil {
			labels = make(ConnectionNames)
		}
		labels[tag] = strings.TrimSpace(name)
	}
	return labels
}

// Update keeps the last name of a removed node for connections still using it.
func (names ConnectionNames) Update(changes map[string]string) {
	for tag, name := range changes {
		if _, ok := names[tag]; ok && strings.TrimSpace(name) != "" {
			names[tag] = strings.TrimSpace(name)
		}
	}
}

func (names ConnectionNames) Label(tag string) string {
	if name := names[tag]; name != "" {
		return name
	}
	return tag
}

func (names ConnectionNames) Chain(tags []string) []string {
	out := slices.Clone(tags)
	for i, tag := range out {
		out[i] = names.Label(tag)
	}
	return out
}
