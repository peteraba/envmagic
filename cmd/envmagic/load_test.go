package main

import (
	"database/sql"
	"strings"
	"testing"
)

func TestLoadSelected(t *testing.T) {
	run := setup(t)
	for _, args := range [][]string{{"set", "A", `a "$x"`}, {"set", "B", "b"}, {"set", "SECRET", "other"}, {"set", "BROKEN", "x"}} {
		if r := run(args...); r.code() != 0 {
			t.Fatal(r.err)
		}
	}
	db, err := sql.Open("sqlite", ".envmagic")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("UPDATE env_vars SET value = x'00' WHERE name = 'BROKEN'"); err != nil {
		t.Fatal(err)
	}

	const a, b = `export A="a \"\$x\""`, `export B="b"`
	for _, tc := range []struct {
		args    string
		code    int
		stdout  string
		message string
	}{
		{"load A B", 0, a + " &&\n" + b + "\n", ""},
		{"load b a", 0, b + " &&\n" + a + "\n", ""},
		{"load A a", 0, a + "\n", ""},
		{"load A --optional B --optional GONE", 0, a + " &&\n" + b + "\n", ""},
		{"load --optional=A A", 0, a + "\n", ""},
		{"load --optional GONE", 0, "", ""},
		{"load --optional=", 2, "", "invalid env var name"},
		{"load --optional A,B", 2, "", "invalid env var name"},
		{"load A BAD-NAME", 2, "", "invalid env var name"},
		{"load A GONE", 1, "", `GONE not found in namespace "default"`},
		{"load --optional GONE A GONE", 1, "", "GONE not found"},
		{"load A GONE LOST", 1, "", "GONE, LOST not found"},
		{"load A BROKEN", 1, "", "decrypt BROKEN"},
		{"load A --optional BROKEN", 1, "", "decrypt BROKEN"},
		{"--format fish load A B", 0, "set -gx A 'a \"$x\"' &&\nset -gx B 'b'\n", ""},
		{"--format pwsh load B --optional GONE", 0, loadAssignment("B", "b", "pwsh") + "\n", ""},
	} {
		t.Run(tc.args, func(t *testing.T) {
			r := run(strings.Fields(tc.args)...)
			if r.code() != tc.code || r.stdout != tc.stdout || (tc.message != "" && !strings.Contains(r.err.Error(), tc.message)) {
				t.Errorf("%+v, want exit %d stdout %q message %q", r, tc.code, tc.stdout, tc.message)
			}
		})
	}
}
