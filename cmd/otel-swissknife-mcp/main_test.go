package main

import "testing"

func TestListTools(t *testing.T) {
	t.Setenv(envDeny, "write")
	if err := run([]string{"--list-tools", "--tools-allow", "opamp"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--list-tools", "--tools-allow", "nope"}); err == nil {
		t.Error("an unknown tool is accepted")
	}
	if err := run([]string{"--tools-deny", "nope"}); err == nil {
		t.Error("validate accepts an unknown tool")
	}
}
