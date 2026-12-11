// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package sanitize

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInvalidCommandLineCharset(t *testing.T) {
	assert.Equal(t, "\n\t\r\x00", InvalidCommandLineCharset)

	// the charset must work with strings.ContainsAny, which validators rely on
	assert.True(t, strings.ContainsAny("foo\nbar", InvalidCommandLineCharset))
	assert.False(t, strings.ContainsAny("foobar", InvalidCommandLineCharset))
}

func TestCommandLineArg(t *testing.T) {
	tests := []struct {
		name string
		in   string
		out  string
	}{
		{name: "empty string", in: "", out: ""},
		{name: "clean string is unchanged", in: "foo=bar", out: "foo=bar"},
		{name: "removes newline", in: "foo\nbar", out: "foobar"},
		{name: "removes tab", in: "foo\tbar", out: "foobar"},
		{name: "removes carriage return", in: "foo\rbar", out: "foobar"},
		{name: "removes null", in: "foo\x00bar", out: "foobar"},
		{name: "removes all invalid chars at once", in: "\nfoo\t\rbar\x00", out: "foobar"},
		{name: "removes repeated invalid chars", in: "foo\n\n\nbar", out: "foobar"},
		{name: "keeps regular whitespace", in: "foo bar", out: "foo bar"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.out, CommandLineArg(tt.in))
		})
	}
}

func TestCommandLineArgs(t *testing.T) {
	tests := []struct {
		name   string
		in     []string
		expect []string
	}{
		{"preserve nil", nil, nil},
		{"empty slice", []string{}, []string{}},
		{"sanitize", []string{"foo\nbar", "clean", "a\tb\x00c"}, []string{"foobar", "clean", "abc"}},
		{"keep valid values", []string{"foo", "bar", "baz"}, []string{"foo", "bar", "baz"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := slices.Clone(tt.in)
			assert.Equal(t, tt.expect, CommandLineArgs(tt.in))
			assert.Equal(t, old, tt.in, "input slice was mutated")
		})
	}
}

func Test_ResourceAttributeKey(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{input: "k8s.pod.name", expected: "k8s.pod.name"},
		{input: "dt.application_container_hour", expected: "dt.application_container_hour"},
		{input: "dt.security_context", expected: "dt.security_context"},
		{input: "some/key", expected: "some_key"},
		{input: "key with spaces", expected: "key_with_spaces"},
		{input: "key@domain", expected: "key_domain"},
		{input: "/leading-slash", expected: "leading-slash"},
		{input: "...dots", expected: "dots"},
		{input: "trailing-slash/", expected: "trailing-slash"},
		{input: "dots...", expected: "dots"},
		{input: "///", expected: ""},
		{input: "", expected: ""},
		{input: "My.Key", expected: "my.key"},
		{input: "UPPER/Case", expected: "upper_case"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			assert.Equal(t, tt.expected, ResourceAttributeKey(tt.input))
		})
	}
}

func Test_ResourceAttributeKeyCase(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{input: "k8s.pod.name", expected: "k8s.pod.name"},
		{input: "My.Key", expected: "my.key"},
		{input: "prefix/Name", expected: "prefix/name"},
		{input: "", expected: ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			assert.Equal(t, tt.expected, ResourceAttributeKeyCase(tt.input))
		})
	}
}

func Test_escapeDollar(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty", input: "", expected: ""},
		{name: "no dollar", input: `v2\test "x"`, expected: `v2\test "x"`},
		{name: "kubelet reference", input: "a$(FOO)b", expected: "a$$(FOO)b"},
		{name: "collector reference", input: "${env:FOO}", expected: "$${env:FOO}"},
		{name: "already doubled", input: "$$", expected: "$$$$"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, KubeletArg(tt.input))
			assert.Equal(t, tt.expected, OTelConfigValue(tt.input))
		})
	}
}
