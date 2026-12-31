package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/krezh/leavarr/internal/config"
)

const usage = `Usage:
  leavarr               run the server with the config file in LEAVARR_CONFIG
  leavarr check [file]  check a config file, or the one in LEAVARR_CONFIG
  leavarr schema        print the JSON Schema of the config file, for editors
  leavarr restore-posters
                        put every original poster back, before you stop using
                        Leavarr. Stop the server first
`

// Exit codes of the commands.
const (
	exitValid   = 0
	exitInvalid = 1
	exitUsage   = 2
)

// command runs the command in args and returns its exit code. The config file
// is checked without reading the secrets it refers to.
func command(args []string, defaultPath string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "schema" {
		schema, err := config.Schema()
		if err == nil {
			_, err = stdout.Write(schema)
		}
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return exitInvalid
		}
		return exitValid
	}
	if args[0] != "check" || len(args) > 2 {
		_, _ = io.WriteString(stderr, usage)
		return exitUsage
	}
	path := defaultPath
	if len(args) == 2 {
		path = args[1]
	}
	if path == "" {
		_, _ = io.WriteString(stderr, usage)
		return exitUsage
	}
	cfg, err := config.Load(path)
	if invalid, ok := errors.AsType[*config.Error](err); ok {
		for _, problem := range invalid.Problems {
			_, _ = fmt.Fprintf(stderr, "%s: %s\n", path, problem)
		}
		return exitInvalid
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return exitInvalid
	}
	if len(cfg.Ignored) > 0 {
		for _, setting := range cfg.Ignored {
			_, _ = fmt.Fprintf(stderr, "%s: warning: %s\n", path, setting)
		}
		return exitValid
	}
	_, _ = fmt.Fprintf(stdout, "%s: no mistakes found\n", path)
	return exitValid
}
