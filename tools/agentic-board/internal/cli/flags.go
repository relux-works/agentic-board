package cli

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

type flagValues map[string][]string

func (f flagValues) valuePtr(name string) *string {
	values := f[name]
	if len(values) == 0 {
		return nil
	}
	return &values[len(values)-1]
}

func (f flagValues) value(name string) string {
	if p := f.valuePtr(name); p != nil {
		return *p
	}
	return ""
}

func (f flagValues) enabled(name string) bool { return f.value(name) == "true" }

func (f flagValues) csv(name string) []string {
	var out []string
	for _, value := range f[name] {
		for part := range strings.SplitSeq(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func (f flagValues) csvStrict(name string) ([]string, error) {
	values, ok := f[name]
	if !ok {
		return nil, nil
	}
	var out []string
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				return nil, invalid("--%s contains an empty entry", name)
			}
			out = append(out, part)
		}
	}
	return out, nil
}

type commandSpec struct {
	usage  string
	values string
	bools  string
	min    int
	max    int
}

var commands = map[string]commandSpec{
	"init":          {"init [--project ID] [--dir PATH]", "dir", "", 0, 0},
	"info":          {"info [--revision]", "", "revision", 0, 0},
	"add":           {"add <epic|story|task|bug> <title> [--parent ID] [--desc TEXT] [--ac TEXT] [--priority PRIORITY] [--repo NAME] [--label LABELS] [--blocked-by IDS] [--check TEXT]...", "parent desc ac priority repo label blocked-by check", "", 2, 2},
	"show":          {"show <ID>", "", "", 1, 1},
	"list":          {"list [--type TYPE] [--status STATUS] [--parent ID] [--repo NAME] [--assignee NAME] [--label LABEL] [--blocked|--unblocked] [--search TEXT]", "type status parent repo assignee label search", "blocked unblocked", 0, 0},
	"update":        {"update <ID> [--title TEXT] [--desc TEXT] [--ac TEXT] [--status STATUS] [--priority PRIORITY] [--parent ID] [--repo NAME] [--assignee NAME] [--branch NAME] [--commit SHA] [--add-label LABELS] [--rm-label LABELS]", "title desc ac status priority parent repo assignee branch commit add-label rm-label", "", 1, 1},
	"status":        {"status <ID> <status> [--commit SHA] [--note TEXT] [--author NAME]", "commit note author", "", 2, 2},
	"claim":         {"claim <ID> --by WORKER [--branch NAME] [--note TEXT]", "by branch note", "", 1, 1},
	"release":       {"release <ID> [--by WORKER] [--status open|blocked] [--note TEXT]", "by status note", "", 1, 1},
	"link":          {"link <ID> --blocked-by BLOCKER_ID", "blocked-by", "", 1, 1},
	"unlink":        {"unlink <ID> --blocked-by BLOCKER_ID", "blocked-by", "", 1, 1},
	"note":          {"note <ID> <text> [--author NAME]", "author", "", 2, 2},
	"check":         {"check <ID> <add|done|undo|rm> <text-or-index>", "", "", 3, 3},
	"rm":            {"rm <ID>", "", "", 1, 1},
	"resource":      {"resource <add|link|list|get|rm>", "", "", 0, 0},
	"resource add":  {"resource add <ID> [file-path] [--name NAME] [--content TEXT | --stdin] [--desc TEXT]", "name content desc", "stdin", 1, 2},
	"resource link": {"resource link <ID> <uri-or-path> [--name NAME] [--desc TEXT]", "name desc", "", 2, 2},
	"resource list": {"resource list <ID>", "", "", 1, 1},
	"resource get":  {"resource get <ID> <name> [-o OUT_FILE]", "o", "", 2, 2},
	"resource rm":   {"resource rm <ID> <name>", "", "", 2, 2},
	"frontier":      {"frontier [--all] [--type TYPE] [--repo NAME]", "type repo", "all", 0, 0},
	"plan":          {"plan [SCOPE_ID] [--active] [--phase N] [--critical-path]", "phase", "active critical-path", 0, 1},
	"diagnose":      {"diagnose", "", "", 0, 0},
	"export":        {"export <file|->", "", "", 1, 1},
	"import":        {"import <file|->", "", "", 1, 1},
	"q":             {"q <query> [--format compact|llm|json]", "format", "", 1, 1},
	"m":             {"m <mutation> [--format compact|llm|json] [--dry-run] [--confirm] [--author NAME]", "format author", "dry-run confirm", 1, 1},
	"grep":          {"grep <pattern> [--file GLOB] [-i|--ignore-case] [-C|--context N] [--format compact|llm|json]", "file context format", "ignore-case", 1, 1},
	"version":       {"version [--remote]", "", "remote", 0, 0},
}

const globalUsage = "Global flags: --store TARGET --project ID --token TOKEN --if-match REV --json -h/--help --version"

type invocation struct {
	command string
	args    []string
	global  flagValues
	flags   flagValues
}

// Parse both sets of flags in one pass so that a command flag can consume
// a value that looks like a global flag.
func parse(args []string) (invocation, error) {
	inv := invocation{global: make(flagValues), flags: make(flagValues)}
	literal := false
	var parseErr error
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !literal && arg == "--" {
			literal = true
			continue
		}
		if !literal && arg != "-" && strings.HasPrefix(arg, "-") {
			key, value, hasValue := strings.Cut(arg, "=")
			name, dest, boolean := inv.flag(key)
			if dest == nil {
				if parseErr == nil {
					parseErr = invalid("unknown flag %s", key)
				}
				continue
			}
			switch {
			case boolean:
				if !hasValue {
					value = "true"
				}
				on, err := strconv.ParseBool(value)
				if err != nil {
					if parseErr == nil {
						parseErr = invalid("%s expects a boolean", key)
					}
					continue
				}
				value = strconv.FormatBool(on)
			case !hasValue:
				if i+1 == len(args) || args[i+1] == "--" {
					if parseErr == nil {
						parseErr = invalid("%s requires a value", key)
					}
					continue
				}
				i++
				value = args[i]
			}
			dest[name] = append(dest[name], value)
			continue
		}
		switch inv.command {
		case "":
			if arg == "" {
				inv.args = append(inv.args, arg)
			} else {
				inv.command = arg
				switch arg {
				case "get":
					inv.command = "show"
				case "ls":
					inv.command = "list"
				}
			}
		case "resource":
			inv.command += " " + arg
		default:
			inv.args = append(inv.args, arg)
		}
	}
	if _, ok := commands[inv.command]; !ok && inv.command != "" && parseErr == nil {
		parseErr = invalid("unknown command %q", inv.command)
	}
	return inv, parseErr
}

func (inv invocation) flag(key string) (name string, dest flagValues, boolean bool) {
	switch key {
	case "--store", "--project", "--token", "--if-match":
		return key[2:], inv.global, false
	case "--json":
		return "json", inv.global, true
	case "-h", "--help":
		return "help", inv.global, true
	case "-version", "--version":
		return "version", inv.global, true
	}
	switch {
	case key == "-o":
		name = "o"
	case key == "-i":
		name = "ignore-case"
	case key == "-C":
		name = "context"
	case strings.HasPrefix(key, "--") && !strings.HasPrefix(key, "---"):
		name = key[2:]
	default:
		return "", nil, false
	}
	if name == "" {
		return "", nil, false
	}
	spec := commands[inv.command]
	if slices.Contains(strings.Fields(spec.values), name) {
		return name, inv.flags, false
	}
	if slices.Contains(strings.Fields(spec.bools), name) {
		return name, inv.flags, true
	}
	return "", nil, false
}

func printHelp(out io.Writer, command string) error {
	if command != "" {
		_, err := fmt.Fprintf(out, "Usage: agentic-board %s\n%s\n", commands[command].usage, globalUsage)
		return err
	}
	_, err := fmt.Fprintln(out, "Usage: agentic-board [global flags] <command> [args]\n"+
		"Commands: init info add show (get) list (ls) update status claim release\n"+
		"          link unlink note check rm resource frontier plan diagnose export import\n"+
		"          q m grep version\n"+
		globalUsage+"\nRun agentic-board <command> --help for command flags.")
	return err
}
