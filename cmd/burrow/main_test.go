package main

import (
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	for _, c := range []struct {
		args     []string
		code     int
		out, err string
	}{
		{[]string{"--version"}, exitOK, "burrow ", ""},
		{[]string{"--help"}, exitOK, "--version", ""},
		{nil, exitFailed, "", "cannot accept players yet"},
		{[]string{"--port", "25565"}, exitFailed, "", "cannot accept players yet"},
	} {
		var out, err strings.Builder
		code := run(c.args, &out, &err)
		if code != c.code || !strings.Contains(out.String(), c.out) || !strings.Contains(err.String(), c.err) {
			t.Errorf("run(%q) = %d, %q, %q", c.args, code, out.String(), err.String())
		}
	}
}
