package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary is mast itself when a test runs it with asMast set.
const asMast = "MAST_TEST_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(asMast) != "" {
		main()
	}
	os.Exit(m.Run())
}

// command runs mast in dir and returns what it printed and its exit code.
func command(t *testing.T, dir string, env []string, args ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append([]string{asMast + "=1"}, env...)
	out, err := cmd.CombinedOutput()
	if exit, ok := errors.AsType[*exec.ExitError](err); err != nil && (!ok || !exit.Exited()) {
		t.Fatalf("mast %q: %v\n%s", args, err, out)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// writeConfigs writes prod.toml, and the default file, which has no database.
func writeConfigs(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "deploy"), 0o700); err != nil {
		t.Fatal(err)
	}
	secrets := "[secrets]\nkey = \"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=\"\n"
	for name, text := range map[string]string{
		"deploy/mast.toml": secrets,
		"console.toml":     secrets + "[database]\nurl = \"postgres://127.0.0.1:1/mast\"\n[auth]\nissuer = \"http://127.0.0.1:1\"\nconsole_app = \"shop\"\n",
		"prod.toml":        secrets + "[database]\nurl = \"postgres://127.0.0.1:1/mast\"\n[internal]\ndisabled = true\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The flag package stops at the first argument that is not a flag, so a
// mistyped subcommand used to drop -config and serve the default file.
func TestExtraArguments(t *testing.T) {
	dir := writeConfigs(t)
	for _, tt := range []struct{ args, extra string }{
		{"chekc -config prod.toml", "chekc"},
		{"-config prod.toml check", "check"},
		{"check prod.toml", "prod.toml"},
		{"check -config prod.toml extra", "extra"},
		{"key -operator true", "true"},
	} {
		t.Run(tt.args, func(t *testing.T) {
			t.Parallel()
			out, code := command(t, dir, nil, strings.Fields(tt.args)...)
			if want := `unexpected argument "` + tt.extra + `"`; code != 2 || !strings.Contains(out, want) || strings.Count(out, "\n") != 1 {
				t.Errorf("exit code %d, want 2 and %s:\n%s", code, want, out)
			}
		})
	}
}

func TestCommandLines(t *testing.T) {
	dir := writeConfigs(t)
	const ok = "configuration ok"
	for _, tt := range []struct {
		env, args string
		code      int
		want      string
	}{
		{"", "check -config prod.toml", 0, ok},
		{"", "check --config=prod.toml", 0, ok},
		{"MAST_CONFIG=prod.toml", "check", 0, ok},
		// A warning does not fail it.
		{"", "check -config console.toml", 0, "warning: auth.console_app \"shop\" was not looked up"},
		{"", "check -config console.toml", 0, ok},
		{"MAST_CONFIG=nowhere.toml", "check -config prod.toml", 0, ok},
		// The default file, with and without the environment.
		{"MAST_DATABASE_URL=postgres://127.0.0.1:1/mast", "check", 0, ok},
		{"", "check", 2, "database.url"},
		// An empty -config names no file.
		{"MAST_DATABASE_URL=postgres://127.0.0.1:1/mast", "check -config=", 2, "secrets.key"},
		{"", "check -config nowhere.toml", 2, "nowhere.toml"},
		{"", "check -nope", 2, "-nope"},
		{"", "-h", 0, "-config"},
		{"", "check -h", 0, "-config"},
		// Serving gets as far as the database, which is not there.
		{"", "-config prod.toml", 1, "127.0.0.1:1"},
		{"MAST_DATABASE_URL=postgres://127.0.0.1:1/mast MAST_INTERNAL_DISABLED=true", "", 1, "127.0.0.1:1"},
		{"", "key", 2, "in the console"},
		{"", "keygen", 0, "="},
		{"", "key -operator", 0, "mo_"},
		{"", "key -read-only", 2, "in the console"},
		{"", "import", 2, "usage: mast import"},
		{"", "import nowhere.toml", 2, "nowhere.toml"},
		{"", "import prod.toml", 2, "nothing to import"},
		{"", "user", 2, "usage: mast user"},
		{"", "user remove", 2, "usage: mast user"},
		{"", "user delete -config prod.toml shop", 2, "usage: mast user"},
		{"", "user delete shop -config prod.toml u-1", 2, "u-1"},
		{"", "user status shop u-1 -config prod.toml", 2, "usage: mast user"},
		{"", "user status shop -yes", 2, "usage: mast user"},
		{"", "user status shop -nope", 2, "-nope"},
		{"", "user status shop -config prod.toml", 1, "127.0.0.1:1"},
		{"", "version", 0, "\n"},
	} {
		t.Run(tt.env+" mast "+tt.args, func(t *testing.T) {
			t.Parallel()
			out, code := command(t, dir, strings.Fields(tt.env), strings.Fields(tt.args)...)
			if code != tt.code || !strings.Contains(out, tt.want) {
				t.Errorf("exit code %d, want %d and %q:\n%s", code, tt.code, tt.want, out)
			}
		})
	}
}
