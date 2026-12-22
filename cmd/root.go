// Package cmd is the command line of the crawler: a root command with
// subcommands, parsed with the standard library. Help texts, error messages
// and exit codes follow the cobra command line it replaces.
package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const (
	rootName   = "publiccode-crawler"
	helpName   = "help"
	dryRunName = "dry-run"
)

const rootLong = `A fast and robust publiccode.yml file crawler.
Complete documentation is available at https://github.com/italia/publiccode-crawler`

// command is a subcommand of the crawler.
type command struct {
	name    string
	use     string // usage line after the command path, without [flags]
	short   string
	long    string
	example string
	// hasDryRun adds the -n, --dry-run flag.
	hasDryRun bool
	// exactArgs is the required number of arguments, or -1 for any number.
	exactArgs int
	run       func(args []string, dryRun bool)
}

// options are the parsed flags of a command.
type options struct {
	dryRun bool
	help   bool
}

// errUsage is returned after an error message and usage have been printed.
var errUsage = errors.New("invalid command line")

// commands returns the subcommands in the order of the help text.
func commands() []*command {
	return []*command{crawlCmd(), crawlSoftwareCmd(), downloadPublishersCmd(), helpCmd(), versionCmd()}
}

// Execute runs the command in os.Args. It returns an error if the command
// line is invalid; the error has already been printed to stderr.
func Execute() error {
	return execute(os.Args[1:], os.Stdout, os.Stderr)
}

func execute(args []string, stdout, stderr io.Writer) error {
	index := commandIndex(args)
	if index < 0 {
		return executeRoot(args, stdout, stderr)
	}

	name := args[index]

	cmd := findCommand(name)
	if cmd == nil {
		_, _ = fmt.Fprintf(stderr, "Error: unknown command %q for %q%s\nRun '%s --help' for usage.\n",
			name, rootName, suggestions(name), rootName)

		return fmt.Errorf("unknown command %q for %q", name, rootName)
	}

	cmdArgs := append(append([]string{}, args[:index]...), args[index+1:]...)

	if cmd.name == helpName {
		return executeHelp(cmd, cmdArgs, stdout, stderr)
	}

	positional, opts, err := parseFlags(cmd, cmdArgs)
	if err != nil {
		return usageError(stderr, err, usage(cmd))
	}

	if opts.help {
		_, _ = io.WriteString(stdout, help(cmd))

		return nil
	}

	if cmd.exactArgs >= 0 && len(positional) != cmd.exactArgs {
		return usageError(stderr,
			fmt.Errorf("accepts %d arg(s), received %d", cmd.exactArgs, len(positional)), usage(cmd))
	}

	cmd.run(positional, opts.dryRun)

	return nil
}

// commandIndex returns the index of the first argument that is not a flag,
// or -1.
func commandIndex(args []string) int {
	for i, arg := range args {
		if arg == "--" {
			return -1
		}

		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return i
		}
	}

	return -1
}

func findCommand(name string) *command {
	for _, cmd := range commands() {
		if cmd.name == name {
			return cmd
		}
	}

	return nil
}

// executeRoot runs the crawler without a subcommand: it shows the help.
func executeRoot(args []string, stdout, stderr io.Writer) error {
	if _, _, err := parseFlags(nil, args); err != nil {
		return usageError(stderr, err, rootUsage(true))
	}

	_, _ = io.WriteString(stdout, rootLong+"\n\n"+rootUsage(true))

	return nil
}

// executeHelp shows the help of the command named in args.
func executeHelp(helpCommand *command, args []string, stdout, stderr io.Writer) error {
	positional, opts, err := parseFlags(helpCommand, args)
	if err != nil {
		return usageError(stderr, err, usage(helpCommand))
	}

	if opts.help {
		_, _ = io.WriteString(stdout, help(helpCommand))

		return nil
	}

	if len(positional) == 0 {
		_, _ = io.WriteString(stdout, rootLong+"\n\n"+rootUsage(true))

		return nil
	}

	cmd := findCommand(positional[0])
	if cmd == nil {
		_, _ = fmt.Fprintf(stderr, "Unknown help topic [`%s`]\n%s", strings.Join(positional, "` `"), rootUsage(false))

		return nil
	}

	_, _ = io.WriteString(stdout, help(cmd))

	return nil
}

func usageError(stderr io.Writer, err error, usage string) error {
	_, _ = fmt.Fprintf(stderr, "Error: %s\n%s\n", err, usage)

	return errors.Join(errUsage, err)
}

// parseFlags parses the flags of cmd (nil for the root command) anywhere in
// args, like cobra: -h/--help, and -n/--dry-run if the command has it. A
// boolean flag takes an optional value after "=". After "--" all arguments
// are positional.
func parseFlags(cmd *command, args []string) ([]string, options, error) {
	var (
		positional []string
		opts       options
	)

	hasDryRun := cmd != nil && cmd.hasDryRun

	for i, arg := range args {
		switch {
		case arg == "--":
			return append(positional, args[i+1:]...), opts, nil
		case strings.HasPrefix(arg, "--"):
			name, value, hasValue := strings.Cut(arg[2:], "=")

			var target *bool

			switch {
			case name == helpName:
				target = &opts.help
			case name == dryRunName && hasDryRun:
				target = &opts.dryRun
			default:
				return nil, opts, fmt.Errorf("unknown flag: --%s", name)
			}

			if err := setBool(target, name, value, hasValue); err != nil {
				return nil, opts, err
			}
		case strings.HasPrefix(arg, "-") && arg != "-":
			if err := parseShorthands(arg, hasDryRun, &opts); err != nil {
				return nil, opts, err
			}
		default:
			positional = append(positional, arg)
		}
	}

	return positional, opts, nil
}

// parseShorthands parses one argument with shorthand flags, such as -n,
// -nh or -n=false.
func parseShorthands(arg string, hasDryRun bool, opts *options) error {
	shorthands := arg[1:]

	for j := range len(shorthands) {
		var (
			target *bool
			name   string
		)

		switch {
		case shorthands[j] == 'h':
			target, name = &opts.help, helpName
		case shorthands[j] == 'n' && hasDryRun:
			target, name = &opts.dryRun, dryRunName
		default:
			return fmt.Errorf("unknown shorthand flag: %q in %s", shorthands[j], arg)
		}

		if j+1 < len(shorthands) && shorthands[j+1] == '=' {
			return setBool(target, name, shorthands[j+2:], true)
		}

		*target = true
	}

	return nil
}

// shorthands of the flags, by name.
var flagShorthands = map[string]string{helpName: "h", dryRunName: "n"}

func setBool(target *bool, name, value string, hasValue bool) error {
	if !hasValue {
		*target = true

		return nil
	}

	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fmt.Errorf("invalid argument %q for \"-%s, --%s\" flag: %w", value, flagShorthands[name], name, err)
	}

	*target = parsed

	return nil
}

// help returns the help text of cmd.
func help(cmd *command) string {
	text := cmd.long
	if text == "" {
		text = cmd.short
	}

	return strings.TrimRight(text, " \t\n") + "\n\n" + usage(cmd)
}

// usage returns the usage text of cmd.
func usage(cmd *command) string {
	var sb strings.Builder

	sb.WriteString("Usage:\n  " + rootName + " " + cmd.use + " [flags]\n")

	if cmd.example != "" {
		sb.WriteString("\nExamples:\n" + cmd.example + "\n")
	}

	sb.WriteString("\nFlags:\n")

	if cmd.hasDryRun {
		sb.WriteString("  -n, --dry-run   perform a dry run with no changes made\n")
		sb.WriteString("  -h, --help      help for " + cmd.name + "\n")
	} else {
		sb.WriteString("  -h, --help   help for " + cmd.name + "\n")
	}

	return sb.String()
}

// rootUsage returns the usage text of the crawler without a subcommand.
func rootUsage(withFlags bool) string {
	var sb strings.Builder

	sb.WriteString("Usage:\n  " + rootName)

	if withFlags {
		sb.WriteString(" [flags]")
	}

	sb.WriteString("\n  " + rootName + " [command]\n\nAvailable Commands:\n")

	for _, cmd := range commands() {
		_, _ = fmt.Fprintf(&sb, "  %-19s %s\n", cmd.name, cmd.short)
	}

	if withFlags {
		sb.WriteString("\nFlags:\n  -h, --help   help for " + rootName + "\n")
	}

	sb.WriteString("\nUse \"" + rootName + " [command] --help\" for more information about a command.\n")

	return sb.String()
}

// suggestions returns the "Did you mean this?" lines for an unknown command:
// commands within two edits of name, or starting with it.
func suggestions(name string) string {
	var sb strings.Builder

	for _, cmd := range commands() {
		if cmd.name == helpName {
			continue
		}

		if levenshtein(strings.ToLower(name), cmd.name) <= 2 ||
			strings.HasPrefix(cmd.name, strings.ToLower(name)) {
			if sb.Len() == 0 {
				sb.WriteString("\n\nDid you mean this?\n")
			}

			sb.WriteString("\t" + cmd.name + "\n")
		}
	}

	return sb.String()
}

func levenshtein(s, t string) int {
	previous := make([]int, len(t)+1)
	for j := range previous {
		previous[j] = j
	}

	for i := 1; i <= len(s); i++ {
		current := make([]int, len(t)+1)
		current[0] = i

		for j := 1; j <= len(t); j++ {
			cost := 1
			if s[i-1] == t[j-1] {
				cost = 0
			}

			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}

		previous = current
	}

	return previous[len(t)]
}

func helpCmd() *command {
	return &command{
		name:  helpName,
		use:   "help [command]",
		short: "Help about any command",
		long: "Help provides help for any command in the application.\n" +
			"Simply type " + rootName + " help [path to command] for full details.",
		exactArgs: -1,
	}
}
