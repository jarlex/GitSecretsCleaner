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
	if args[0] != "scan" {
		fmt.Fprintln(stderr, "unknown command; expected scan")
		return 2
	}
	if len(args) > 1 && (args[1] == "--help" || args[1] == "-h") {
		printScanUsage(stdout)
		return 0
	}
	if inputIsCharacterDevice(stdin) && hasSecretStdinFlag(args[1:]) {
		fmt.Fprintln(stderr, "interactive hidden secret input is not available; provide secrets through a protected pipe or file")
		return 2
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
