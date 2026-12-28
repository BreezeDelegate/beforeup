package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

type palette struct{ on bool }

func (p palette) paint(code, s string) string {
	if !p.on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// colors are used only in a terminal that understands them.
func terminal(out io.Writer) palette {
	f, ok := out.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return palette{}
	}
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return palette{}
	}
	return palette{ansiReady(f)}
}

var actions = map[string]struct{ sign, color, text string }{
	actionCreate:    {"+", "32", "will be created"},
	actionRecreate:  {"~", "33", "will be recreated"},
	actionScale:     {"~", "33", "will change size"},
	actionStart:     {">", "36", "will be started"},
	actionRestart:   {">", "36", "will be restarted"},
	actionUnchanged: {"=", "2", "stays as it is"},
	actionOrphan:    {"?", "33", "left over"},
}

func renderPlan(out io.Writer, r Report, c palette) {
	fmt.Fprintln(out, c.paint("1", "docker compose up")+" would do this for "+c.paint("1", r.Project)+":")
	fmt.Fprintln(out)
	width := 0
	for _, s := range r.Services {
		width = max(width, len(s.Name))
	}
	for _, s := range r.Services {
		a := actions[s.Action]
		fmt.Fprintf(out, "  %s %-*s  %s\n", c.paint(a.color, a.sign), width, s.Name, c.paint(a.color, a.text))
		for _, change := range s.Changes {
			fmt.Fprintf(out, "      %-12s %s\n", change.Field, change.Detail)
		}
		for _, note := range s.Notes {
			fmt.Fprintf(out, "      %s\n", c.paint("2", note))
		}
	}
	if len(r.Services) == 0 {
		fmt.Fprintln(out, "  nothing")
	}
	renderFindings(out, r, c, false)
	fmt.Fprintln(out)
	n := r.Summary.Actions
	var parts []string
	for _, a := range []struct{ action, text string }{
		{actionCreate, "to create"}, {actionRecreate, "to recreate"}, {actionScale, "to resize"}, {actionStart, "to start"},
		{actionRestart, "to restart"}, {actionUnchanged, "unchanged"}, {actionOrphan, "left over"},
	} {
		if n[a.action] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[a.action], a.text))
		}
	}
	if len(parts) > 0 {
		fmt.Fprint(out, strings.Join(parts, ", ")+". ")
	}
	fmt.Fprintln(out, verdict(r, c)+" Nothing was changed.")
}

func renderFindings(out io.Writer, r Report, c palette, passed bool) {
	first := true
	for _, level := range []struct{ name, tag, color string }{{"blocker", "BLOCKER", "31"}, {"warning", "WARNING", "33"}, {"pass", "OK", "32"}} {
		if level.name == "pass" && !passed {
			continue
		}
		var group []Finding
		for _, f := range r.Findings {
			if f.Level == level.name {
				group = append(group, f)
			}
		}
		for i, f := range group {
			if first {
				fmt.Fprintln(out)
				first = false
			}
			subject := ""
			if f.Service != "" {
				subject = c.paint("1", f.Service) + ": "
			}
			fmt.Fprintf(out, "%s  %s%s\n", c.paint(level.color, fmt.Sprintf("%-7s", level.tag)), subject, f.Message)
			// The same advice for several services is printed once, after the last.
			repeated := i+1 < len(group) && group[i+1].Advice == f.Advice
			if f.Advice != "" && level.name != "pass" && !repeated {
				fmt.Fprintf(out, "         %s\n", c.paint("2", f.Advice))
			}
		}
	}
}

func verdict(r Report, c palette) string {
	count := func(n int, word string) string {
		if n == 1 {
			return "1 " + word
		}
		return fmt.Sprintf("%d %ss", n, word)
	}
	if r.Summary.Blockers > 0 {
		return c.paint("31", count(r.Summary.Blockers, "blocker")) + ", " + count(r.Summary.Warnings, "warning") + "."
	}
	if r.Summary.Warnings > 0 {
		return c.paint("33", count(r.Summary.Warnings, "warning")) + "."
	}
	return c.paint("32", "No problem found.")
}

func renderCheck(out io.Writer, r Report, c palette) {
	fmt.Fprintln(out, "Check of "+c.paint("1", r.Project)+":")
	renderFindings(out, r, c, true)
	fmt.Fprintln(out)
	fmt.Fprintln(out, verdict(r, c)+" Nothing was changed.")
}
