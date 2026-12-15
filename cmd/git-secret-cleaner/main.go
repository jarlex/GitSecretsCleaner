package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gitsecretcleaner/internal/rewriter"
	"gitsecretcleaner/internal/scanner"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return runContext(ctx, args, stdin, stdout, stderr)
}

func runContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		printUsage(stdout)
		return 0
	}
	if args[0] != "scan" && args[0] != "clean" {
		fmt.Fprintln(stderr, "unknown command; expected scan or clean")
		return 2
	}
	if len(args) > 1 && (args[1] == "--help" || args[1] == "-h") {
		if args[0] == "clean" {
			printCleanUsage(stdout)
		} else {
			printScanUsage(stdout)
		}
		return 0
	}
	if inputIsCharacterDevice(stdin) && hasSecretStdinFlag(args[1:]) {
		fmt.Fprintln(stderr, "interactive hidden secret input is not available; provide secrets through a protected pipe or file")
		return 2
	}
	if args[0] == "clean" {
		return runClean(ctx, args[1:], stdin, stdout, stderr)
	}
	return runScanWith(scanner.Scan, ctx, args[1:], stdin, stdout, stderr)
}

func runScanWith(scan func(context.Context, string, []string) (scanner.Report, error), ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("scan", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	repoPath := flags.String("repo", "", "path to the local Git repository")
	secretStdin := flags.Bool("secret-stdin", false, "read one secret per line from stdin")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(stderr, "invalid scan options")
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional argument; secrets are read only from stdin")
		return 2
	}
	if *repoPath == "" {
		fmt.Fprintln(stderr, "--repo is required")
		return 2
	}
	if !*secretStdin {
		fmt.Fprintln(stderr, "provide secrets through --secret-stdin; secrets are not accepted as arguments")
		return 2
	}
	secrets, err := readSecrets(stdin)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	report, err := scan(ctx, *repoPath, secrets)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		fmt.Fprintln(stderr, "could not write scan report")
		return 2
	}
	if !report.Complete {
		return 2
	}
	if len(report.Findings) > 0 {
		return 1
	}
	return 0
}

func runClean(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("clean", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	repoPath := flags.String("repo", "", "path to the local Git repository")
	outputPath := flags.String("output", "", "new path for the rewritten bare repository")
	secretStdin := flags.Bool("secret-stdin", false, "read one secret per line from stdin")
	replacement := flags.String("replacement", "***REMOVED***", "single-line replacement for matched secrets")
	removePaths := stringList{}
	flags.Var(&removePaths, "remove-file", "repository-relative historical path to remove; repeatable")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(stderr, "invalid clean options")
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional argument; secrets are read only from stdin")
		return 2
	}
	if *repoPath == "" || *outputPath == "" {
		fmt.Fprintln(stderr, "--repo and --output are required")
		return 2
	}
	if !*secretStdin {
		fmt.Fprintln(stderr, "provide secrets through --secret-stdin; secrets are not accepted as arguments")
		return 2
	}
	replacementSpecified := false
	flags.Visit(func(flag *flag.Flag) {
		if flag.Name == "replacement" {
			replacementSpecified = true
		}
	})
	if len(removePaths) > 0 && replacementSpecified {
		fmt.Fprintln(stderr, "choose either --replacement or --remove-file, not both")
		return 2
	}
	secrets, err := readSecrets(stdin)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	options := rewriter.Options{Action: rewriter.ReplaceSecret, Secrets: secrets, Replacement: *replacement}
	if len(removePaths) > 0 {
		options.Action = rewriter.RemoveFile
		options.RemovePaths = removePaths
	}
	result, err := rewriter.Rewrite(ctx, *repoPath, *outputPath, options)
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if encodeErr := encoder.Encode(result); encodeErr != nil {
		fmt.Fprintln(stderr, "could not write clean report")
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	return 0
}

type stringList []string

func (values *stringList) String() string { return strings.Join(*values, ",") }

func (values *stringList) Set(value string) error {
	*values = append(*values, value)
	return nil
}

func readSecrets(input io.Reader) ([]string, error) {
	reader := bufio.NewScanner(input)
	reader.Buffer(make([]byte, 1024), 1<<20)
	secrets := make([]string, 0, 1)
	for reader.Scan() {
		secret := strings.TrimSuffix(reader.Text(), "\r")
		if secret != "" {
			secrets = append(secrets, secret)
		}
	}
	if err := reader.Err(); err != nil {
		return nil, errors.New("could not read secrets from stdin")
	}
	if len(secrets) == 0 {
		return nil, errors.New("stdin must contain at least one non-empty secret")
	}
	return secrets, nil
}

func hasSecretStdinFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--secret-stdin" || arg == "--secret-stdin=true" {
			return true
		}
	}
	return false
}

func inputIsCharacterDevice(input io.Reader) bool {
	file, ok := input.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return true
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func printUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage:")
	fmt.Fprintln(output, "  git-secret-cleaner scan --repo <local-path> --secret-stdin")
	fmt.Fprintln(output, "  git-secret-cleaner clean --repo <local-path> --output <new-path> --secret-stdin [--replacement <text> | --remove-file <path>]")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, "Read one literal secret per line from protected stdin. Secret values are never accepted as arguments.")
}

func printScanUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage:")
	fmt.Fprintln(output, "  git-secret-cleaner scan --repo <local-path> --secret-stdin")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, "Options:")
	fmt.Fprintln(output, "  --repo <path>       Local Git repository to scan (required).")
	fmt.Fprintln(output, "  --secret-stdin      Read one literal secret per line from a protected pipe or file (required).")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, "Exit codes: 0 clean scan, 1 matches found, 2 error or incomplete scan.")
}

func printCleanUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage:")
	fmt.Fprintln(output, "  git-secret-cleaner clean --repo <local-path> --output <new-path> --secret-stdin [--replacement <text> | --remove-file <path>]")
	fmt.Fprintln(output, "")
	fmt.Fprintln(output, "Options:")
	fmt.Fprintln(output, "  --repo <path>           Local Git repository to read (required).")
	fmt.Fprintln(output, "  --output <path>         New path for the isolated bare output repository (required).")
	fmt.Fprintln(output, "  --secret-stdin          Read one literal secret per line from a protected pipe or file (required).")
	fmt.Fprintln(output, "  --replacement <text>    Replace literal matches; default: ***REMOVED***.")
	fmt.Fprintln(output, "  --remove-file <path>    Remove a historical repository-relative path; repeatable.")
	fmt.Fprintln(output, "Choose one rewrite action. The input repository is never modified; no remote is contacted or updated.")
}
