// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

// strip-descriptions removes the OpenAPI "description" entries of the fields nested in the given schema properties of a CRD file.
// The description of the given properties themselves is kept.
//
// Usage: strip-descriptions <crd-file> <property>[,<property>...]
//
// The file is edited line-wise so the formatting produced by controller-gen is preserved.
package main

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: strip-descriptions <crd-file> <property>[,<property>...]")
		os.Exit(2)
	}

	if err := run(os.Args[1], strings.Split(os.Args[2], ",")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, properties []string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	stripped, err := stripDescriptions(content, properties)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	return os.WriteFile(path, stripped, 0o644) //nolint:gosec
}

func stripDescriptions(content []byte, properties []string) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return nil, err
	}

	// 1-based line numbers of the "description" keys to remove
	var descriptionLines []int

	collectDescriptions(&root, properties, false, false, &descriptionLines)

	if len(descriptionLines) == 0 {
		return content, nil
	}

	lines := bytes.Split(content, []byte("\n"))
	remove := make([]bool, len(lines))

	for _, start := range descriptionLines {
		first := start - 1
		indent := indentOf(lines[first])
		remove[first] = true

		// continuation lines of multi-line scalars are indented deeper than the key, blank lines inside block scalars belong to it
		for i := first + 1; i < len(lines); i++ {
			if len(bytes.TrimSpace(lines[i])) == 0 {
				if next := nextNonBlank(lines, i); next < len(lines) && indentOf(lines[next]) > indent {
					remove[i] = true

					continue
				}

				break
			}

			if indentOf(lines[i]) <= indent {
				break
			}

			remove[i] = true
		}
	}

	var result [][]byte

	for i, line := range lines {
		if !remove[i] {
			result = append(result, line)
		}
	}

	return bytes.Join(result, []byte("\n")), nil
}

// collectDescriptions walks the node tree. Once a key from properties is entered, every "description" key with a scalar value below it is collected.
// The description of the property itself (the "top" mapping) is kept, only the descriptions of its nested fields are collected.
// A schema property that is itself named "description" has a mapping as value and is therefore kept.
func collectDescriptions(node *yaml.Node, properties []string, inside, top bool, lines *[]int) {
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			collectDescriptions(child, properties, inside, false, lines)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]

			if inside && !top && key.Value == "description" && value.Kind == yaml.ScalarNode {
				*lines = append(*lines, key.Line)

				continue
			}

			enters := !inside && slices.Contains(properties, key.Value)
			collectDescriptions(value, properties, inside || enters, enters, lines)
		}
	}
}

func nextNonBlank(lines [][]byte, from int) int {
	for i := from; i < len(lines); i++ {
		if len(bytes.TrimSpace(lines[i])) > 0 {
			return i
		}
	}

	return len(lines)
}

func indentOf(line []byte) int {
	return len(line) - len(bytes.TrimLeft(line, " "))
}
