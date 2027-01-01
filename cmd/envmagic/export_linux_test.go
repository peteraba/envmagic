package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
)

func TestExportDevFull(t *testing.T) {
	run := setup(t)
	if r := run("set", "TOKEN", "secret"); r.code() != 0 {
		t.Fatal(r.err)
	}
	if r := run("export", "/dev/full"); r.code() != 1 || r.err == nil || !strings.Contains(r.err.Error(), "envmagic: write /dev/full:") || r.stderr != "" {
		t.Errorf("export /dev/full: exit=%d stderr=%q err=%v", r.code(), r.stderr, r.err)
	}
	info, err := os.Stat("/dev/full")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		t.Errorf("/dev/full mode=%v, want character device", info.Mode())
	}
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = full.Close() }()
	original := os.Stdout
	os.Stdout = full
	defer func() { os.Stdout = original }()
	app := newApp()
	app.ExitErrHandler = func(_ context.Context, _ *cli.Command, _ error) {}
	err = runApp(app, []string{"envmagic", "export"})
	if (result{err: err}).code() != 1 || err == nil || !strings.Contains(err.Error(), "envmagic: write stdout:") {
		t.Errorf("export stdout: err=%v", err)
	}
}

func TestExportDevFD(t *testing.T) {
	run := setup(t)
	if r := run("set", "TOKEN", "secret"); r.code() != 0 {
		t.Fatal(r.err)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "output.env"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	path := fmt.Sprintf("/dev/fd/%d", f.Fd())
	if r := run("export", path); r.code() != 0 {
		t.Fatal(r.err)
	}
	content, err := os.ReadFile(f.Name())
	if err != nil || string(content) != "TOKEN=\"secret\"\n" {
		t.Errorf("descriptor target content=%q err=%v", content, err)
	}
}

func TestOutputDevFull(t *testing.T) {
	run := setup(t)
	if r := run("set", "TOKEN", reuseProdKey); r.code() != 0 {
		t.Fatal(r.err)
	}
	if err := os.WriteFile("manifest.json", []byte(run("reuse-manifest", "TOKEN").stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = full.Close() }()
	original := os.Stdout
	os.Stdout = full
	defer func() { os.Stdout = original }()
	for args, code := range map[string]int{
		"get TOKEN":                       1,
		"load":                            1,
		"load TOKEN":                      1,
		"load TOKEN --optional GONE":      1,
		"reuse-manifest TOKEN":            1,
		"reuse-check manifest.json TOKEN": 3,
	} {
		app := newApp()
		app.ExitErrHandler = func(_ context.Context, _ *cli.Command, _ error) {}
		err := runApp(app, append([]string{"envmagic"}, strings.Fields(args)...))
		if got := (result{err: err}).code(); got != code {
			t.Errorf("%s: exit=%d err=%v, want %d", args, got, err, code)
		}
	}
}
