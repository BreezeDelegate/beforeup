package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const version = "0.5.0"

type listFlag []string

func (f *listFlag) String() string { return strings.Join(*f, ",") }
func (f *listFlag) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("empty value")
	}
	*f = append(*f, v)
	return nil
}

const help = `BeforeUp shows what "docker compose up" would do, without doing it.

Usage:
  beforeup [options]         show what would change, why, and what would go wrong
  beforeup check [options]   check the file and this machine only, with security advice
  beforeup version

Options:
  -f, --file FILE        Compose file (can be repeated)
  -p, --project-name N   project name
  --env-file FILE        environment file (can be repeated)
  --profile NAME         enable a profile (can be repeated)
  --format text|json     output format (default text)
  --strict               exit with 1 for warnings too
  --min-free-gib N       warn below N GiB of free disk space, 0 to disable (default 2)

Exit codes: 0 no blocker, 1 blocker found, 2 the project could not be read.
`

func main() { os.Exit(start(os.Args[1:], os.Stdout, os.Stderr)) }

func start(args []string, out, errw io.Writer) int {
	command := "plan"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	switch command {
	case "plan", "check":
	case "compare": // name used up to v0.4
		command = "plan"
	case "version":
		fmt.Fprintln(out, version)
		return 0
	case "help":
		fmt.Fprint(out, help)
		return 0
	default:
		fmt.Fprintf(errw, "Unknown command %q. Run beforeup help.\n", command)
		return 2
	}
	var files, envFiles, profiles listFlag
	var o Options
	var format string
	var strict, showVersion bool
	fs := flag.NewFlagSet("beforeup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Var(&files, "f", "")
	fs.Var(&files, "file", "")
	fs.Var(&envFiles, "env-file", "")
	fs.Var(&profiles, "profile", "")
	fs.StringVar(&o.ProjectName, "p", "", "")
	fs.StringVar(&o.ProjectName, "project-name", "", "")
	fs.StringVar(&format, "format", "text", "")
	fs.Uint64Var(&o.MinFreeGiB, "min-free-gib", 2, "")
	fs.BoolVar(&strict, "strict", false, "")
	fs.BoolVar(&showVersion, "version", false, "")
	fs.BoolVar(&showVersion, "v", false, "")
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(out, help)
		return 0
	case err != nil:
		fmt.Fprintf(errw, "%s. Run beforeup help.\n", strings.TrimPrefix(err.Error(), "flag "))
		return 2
	case showVersion:
		fmt.Fprintln(out, version)
		return 0
	case fs.NArg() > 0:
		fmt.Fprintf(errw, "Unexpected argument %q. Run beforeup help.\n", fs.Arg(0))
		return 2
	case format != "text" && format != "json":
		fmt.Fprintln(errw, "--format must be text or json.")
		return 2
	}
	o.Files, o.EnvFiles, o.Profiles = files, envFiles, profiles
	action, render := plan, renderPlan
	if command == "check" {
		action, render = check, renderCheck
	}
	report, scanErr := action(context.Background(), o, realHost(), thisOS())
	switch {
	case format == "json":
		b, _ := json.MarshalIndent(report, "", "  ")
		fmt.Fprintln(out, string(b))
	case scanErr != nil:
		renderFindings(out, report, terminal(out), false)
	default:
		render(out, report, terminal(out))
	}
	return exitCode(report, scanErr, strict)
}

func exitCode(report Report, scanErr error, strict bool) int {
	switch {
	case scanErr != nil:
		return 2
	case report.Summary.Blockers > 0, strict && report.Summary.Warnings > 0:
		return 1
	}
	return 0
}
