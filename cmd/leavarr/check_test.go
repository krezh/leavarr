package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchema(t *testing.T) {
	var stdout, stderr strings.Builder
	if code := command([]string{"schema"}, "", &stdout, &stderr); code != exitValid || stderr.String() != "" {
		t.Errorf("exit code %d, stderr %q", code, stderr.String())
	}
	if !json.Valid([]byte(stdout.String())) {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	valid := write("valid.yaml", `
database: { url: { env: LEAVARR_TEST_UNSET } }
connections:
  radarr:
    - { name: main, url: "http://radarr:7878", api_key: { file: /does/not/exist } }
`)
	invalid := write("invalid.yaml", `
load_every: often
connections:
  radarr:
    - { name: main, url: radarr, api_key: { file: /does/not/exist } }
`)
	misplaced := write("misplaced.yaml", `
database: { url: { env: LEAVARR_TEST_UNSET } }
connections:
  radarr:
    - { name: main, url: "http://radarr:7878", api_key: hunter2 }
`)
	unknown := write("unknown.yaml", "database: { url: { env: LEAVARR_TEST_UNSET } }\nload_evry: hunter2\n")
	missing := filepath.Join(dir, "missing.yaml")

	for name, test := range map[string]struct {
		args        []string
		defaultPath string
		code        int
		stdout      string
		stderr      []string
	}{
		"valid without the secrets": {args: []string{"check", valid}, stdout: valid + ": no mistakes found\n"},
		"file from the environment": {args: []string{"check"}, defaultPath: valid, stdout: valid + ": no mistakes found\n"},
		"argument wins":             {args: []string{"check", valid}, defaultPath: invalid, stdout: valid + ": no mistakes found\n"},
		"every mistake": {args: []string{"check", invalid}, code: exitInvalid, stderr: []string{
			invalid + ": database: url is missing\n",
			invalid + ": load_every must be a length of time such as 2h or 1d\n",
			invalid + ": radarr \"main\": url must look like http://host:port\n",
		}},
		"unknown setting":  {args: []string{"check", unknown}, stderr: []string{unknown + ": warning: line 2: unknown setting \"load_evry\"\n"}},
		"misplaced secret": {args: []string{"check", misplaced}, code: exitInvalid, stderr: []string{misplaced + ": line 5: "}},
		"no such file":     {args: []string{"check", missing}, code: exitInvalid, stderr: []string{"missing.yaml"}},
		"no file given":    {args: []string{"check"}, code: exitUsage, stderr: []string{usage}},
		"too many files":   {args: []string{"check", valid, invalid}, code: exitUsage, stderr: []string{usage}},
		"unknown command":  {args: []string{"chekc", valid}, code: exitUsage, stderr: []string{usage}},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if code := command(test.args, test.defaultPath, &stdout, &stderr); code != test.code {
				t.Errorf("exit code %d, want %d", code, test.code)
			}
			if stdout.String() != test.stdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), test.stdout)
			}
			for _, want := range test.stderr {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want %q", stderr.String(), want)
				}
			}
			if len(test.stderr) == 0 && stderr.String() != "" || strings.Contains(stderr.String(), "hunter2") {
				t.Errorf("unexpected stderr %q", stderr.String())
			}
		})
	}
}
