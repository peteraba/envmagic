package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	reuseProdKey  = "prod-key-4f9a1c7be2d05863"
	reuseOtherKey = "test-key-90cc31ab77ef4412"
)

func TestReuseAcrossStores(t *testing.T) {
	manifest := filepath.Join(t.TempDir(), "manifest.json")
	publish := func(t *testing.T, run func(...string) result, names ...string) {
		t.Helper()
		r := run(append([]string{"-n", "prod", "reuse-manifest"}, names...)...)
		if r.code() != 0 || r.stderr != "" {
			t.Fatalf("reuse-manifest: %+v", r)
		}
		for _, leak := range []string{reuseProdKey, reuseOtherKey, "PAYMENT_KEY"} {
			if strings.Contains(r.stdout, leak) {
				t.Errorf("manifest contains %q", leak)
			}
		}
		if err := os.WriteFile(manifest, []byte(r.stdout), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set := func(t *testing.T, run func(...string) result, args ...string) {
		t.Helper()
		if r := run(args...); r.code() != 0 {
			t.Fatal(r.err)
		}
	}

	// Each setup call has its own store and its own encryption key.
	t.Run("trusted", func(t *testing.T) {
		run := setup(t)
		set(t, run, "-n", "prod", "set", "PAYMENT_KEY", reuseProdKey)
		publish(t, run, "payment_key")
	})
	check := func(t *testing.T, run func(...string) result, code int, stdout, message string, names ...string) {
		t.Helper()
		r := run(append([]string{"reuse-check", manifest}, names...)...)
		output := r.stderr
		if r.err != nil {
			output += r.err.Error()
		}
		if r.code() != code || r.stdout != stdout || !strings.Contains(output, message) {
			t.Errorf("reuse-check %v: %+v, want exit %d stdout %q message %q", names, r, code, stdout, message)
		}
		if strings.Contains(r.stdout+output, reuseProdKey) || strings.Contains(r.stdout+output, reuseOtherKey) {
			t.Errorf("reuse-check %v printed a value", names)
		}
	}
	t.Run("isolated", func(t *testing.T) {
		run := setup(t)
		set(t, run, "set", "RENAMED", reuseProdKey)
		set(t, run, "set", "SAFE", reuseOtherKey)
		set(t, run, "set", "SHORT", "hunter2")
		check(t, run, 0, "", "no match for 1 selected value(s)", "SAFE")
		check(t, run, 3, "RENAMED\n", "1 of 2 selected value(s) match", "safe", "renamed")
		check(t, run, 1, "", "MISSING not found", "SAFE", "MISSING")
		check(t, run, 1, "", "SHORT is shorter than 16 bytes", "SAFE", "SHORT")
		check(t, run, 3, "RENAMED\n", "MISSING not found", "MISSING", "RENAMED")
		check(t, run, 2, "", "usage:")
		check(t, run, 2, "", "invalid env var name", "BAD-NAME")
	})
	t.Run("unreadable value", func(t *testing.T) {
		run := setup(t)
		set(t, run, "set", "SAFE", reuseOtherKey)
		set(t, run, "key", "--set", strings.Repeat("A", 43)+"=")
		check(t, run, 1, "", "cannot read SAFE", "SAFE")
	})
	t.Run("rotation", func(t *testing.T) {
		trusted := setup(t)
		set(t, trusted, "-n", "prod", "set", "PAYMENT_KEY", "rotated-key-aa81c02be6f3")
		set(t, trusted, "set", "LOCAL", "rotated-key-aa81c02be6f3")
		set(t, trusted, "set", "OLD", reuseProdKey)
		check(t, trusted, 0, "", "no match", "LOCAL")
		check(t, trusted, 3, "OLD\n", "match", "OLD")
		publish(t, trusted, "PAYMENT_KEY")
		check(t, trusted, 3, "LOCAL\n", "match", "LOCAL")
		check(t, trusted, 0, "", "no match", "OLD")
	})
}

func TestReuseManifestRejectsSelection(t *testing.T) {
	run := setup(t)
	for name, value := range map[string]string{"GOOD": reuseProdKey, "SHORT": "hunter2"} {
		if r := run("set", name, value); r.code() != 0 {
			t.Fatal(r.err)
		}
	}
	for _, tc := range []struct {
		names []string
		code  int
	}{
		{nil, 2},
		{[]string{"BAD-NAME"}, 2},
		{[]string{"GOOD", "MISSING"}, 1},
		{[]string{"GOOD", "SHORT"}, 1},
	} {
		if r := run(append([]string{"reuse-manifest"}, tc.names...)...); r.code() != tc.code || r.stdout != "" {
			t.Errorf("reuse-manifest %v: %+v, want exit %d without output", tc.names, r, tc.code)
		}
	}

	first, second := run("reuse-manifest", "GOOD"), run("reuse-manifest", "GOOD")
	var a, b reuseManifest
	if json.Unmarshal([]byte(first.stdout), &a) != nil || json.Unmarshal([]byte(second.stdout), &b) != nil {
		t.Fatalf("invalid manifests: %+v %+v", first, second)
	}
	if string(a.Salt) == string(b.Salt) || string(a.Fingerprints[0]) == string(b.Fingerprints[0]) {
		t.Error("manifests share a salt or fingerprint")
	}
}

func TestReuseCheckRejectsMalformedManifest(t *testing.T) {
	run := setup(t)
	if r := run("set", "GOOD", reuseProdKey); r.code() != 0 {
		t.Fatal(r.err)
	}
	valid := run("reuse-manifest", "GOOD").stdout
	var m reuseManifest
	if err := json.Unmarshal([]byte(valid), &m); err != nil {
		t.Fatal(err)
	}
	encode := func(change func(*reuseManifest)) string {
		c := m
		change(&c)
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	path := "manifest.json"
	for name, tc := range map[string]struct{ content, message string }{
		"empty":             {"", "not a valid"},
		"plaintext":         {"TOKEN=" + reuseOtherKey, "not a valid"},
		"truncated":         {valid[:len(valid)/2], "not a valid"},
		"trailing":          {valid + valid, "not a valid"},
		"null":              {"null", "not a valid"},
		"quoted secret":     {strings.Replace(valid, m.Created.Format("2006-01-02T15:04:05Z"), reuseOtherKey, 1), "not a valid"},
		"future version":    {encode(func(m *reuseManifest) { m.Version = 2 }), "unsupported reuse manifest version 2"},
		"short salt":        {encode(func(m *reuseManifest) { m.Salt = m.Salt[1:] }), "not a valid"},
		"no fingerprints":   {encode(func(m *reuseManifest) { m.Fingerprints = nil }), "not a valid"},
		"short fingerprint": {encode(func(m *reuseManifest) { m.Fingerprints = append(m.Fingerprints[:1:1], []byte("x")) }), "not a valid"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			r := run("reuse-check", path, "GOOD")
			if r.code() != 1 || r.stdout != "" || !strings.Contains(r.err.Error(), tc.message) || strings.Contains(r.stderr+r.err.Error(), reuseOtherKey) {
				t.Errorf("%+v, want exit 1 with %q", r, tc.message)
			}
		})
	}
	if r := run("reuse-check", "absent.json", "GOOD"); r.code() != 1 {
		t.Errorf("absent manifest: %+v", r)
	}
}

func TestReuseHelpArguments(t *testing.T) {
	run := setup(t)
	for _, name := range []string{"help", "h"} {
		if r := run("set", name, reuseProdKey); r.code() != 0 {
			t.Fatal(r.err)
		}
		r := run("reuse-manifest", name)
		if r.code() != 0 || !strings.Contains(r.stdout, `"fingerprints"`) {
			t.Fatalf("reuse-manifest %s: %+v", name, r)
		}
		if r := run("reuse-check", name); r.code() != 2 {
			t.Errorf("reuse-check %s: %+v, want exit 2", name, r)
		}
		if err := os.WriteFile(name, []byte(r.stdout), 0o600); err != nil {
			t.Fatal(err)
		}
		if r := run("reuse-check", name, name); r.code() != 3 || r.stdout != strings.ToUpper(name)+"\n" {
			t.Errorf("reuse-check %s %s: %+v, want a match", name, name, r)
		}
	}
	// Both names hold the same value; the manifest must not reveal that.
	var m reuseManifest
	if err := json.Unmarshal([]byte(run("reuse-manifest", "HELP", "H").stdout), &m); err != nil || len(m.Fingerprints) != 1 {
		t.Errorf("fingerprints=%d err=%v, want 1", len(m.Fingerprints), err)
	}
}
