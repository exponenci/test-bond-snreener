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
	"syscall"

	"github.com/sigaziev/bond-screener/internal/connectors/sandboxprobe"
)

var errSandboxProbe = errors.New("sandbox probe unavailable; check opt-in, local credential, or sanitized diagnostics")

func sandboxCommandError(code string) error { return fmt.Errorf("%w [%s]", errSandboxProbe, code) }

func runSandboxProbe(args []string, output io.Writer) error {
	return runSandboxProbeWith(args, output, sandboxprobe.Run)
}

func runSandboxProbeWith(args []string, output io.Writer, probe func(context.Context, string) (sandboxprobe.Result, error)) error {
	flags := flag.NewFlagSet("sandbox-probe", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	allowNetwork := flags.Bool("allow-network", false, "explicitly permit one sandbox read request")
	envFile := flags.String("env-file", "", "private local .env file containing SANDBOX_TINVEST_TOKEN")
	if flags.Parse(args) != nil || len(flags.Args()) != 0 {
		return sandboxCommandError("PROBE_USAGE_INVALID")
	}
	if !*allowNetwork {
		return sandboxCommandError("OPT_IN_REQUIRED")
	}
	var token string
	if *envFile != "" {
		if _, exists := os.LookupEnv("SANDBOX_TINVEST_TOKEN"); exists {
			return sandboxCommandError("CREDENTIAL_AMBIGUOUS")
		}
		var err error
		token, err = sandboxTokenFromFile(*envFile)
		if err != nil {
			return err
		}
	} else {
		token = os.Getenv("SANDBOX_TINVEST_TOKEN")
	}
	if !sandboxprobe.ValidToken(token) {
		return sandboxCommandError("CREDENTIAL_INVALID")
	}
	result, err := probe(context.Background(), token)
	if err != nil {
		if code := sandboxprobe.FailureCode(err); code != "" {
			return sandboxCommandError(code)
		}
		return sandboxCommandError("PROBE_UNAVAILABLE")
	}
	return json.NewEncoder(output).Encode(result)
}

// The file is parsed as data; it is never evaluated as shell code.
func sandboxTokenFromFile(path string) (string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", sandboxCommandError("CREDENTIAL_FILE_UNAVAILABLE")
	}
	file := os.NewFile(uintptr(fd), "sandbox credential")
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0177 != 0 || info.Size() > 16<<10 {
		return "", sandboxCommandError("CREDENTIAL_FILE_UNSAFE")
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != uint32(os.Geteuid()) {
		return "", sandboxCommandError("CREDENTIAL_FILE_UNSAFE")
	}
	data, err := io.ReadAll(io.LimitReader(file, (16<<10)+1))
	if err != nil || len(data) > 16<<10 {
		return "", sandboxCommandError("CREDENTIAL_FILE_UNSAFE")
	}
	var token string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" || strings.TrimSpace(key) != key {
			return "", sandboxCommandError("CREDENTIAL_SYNTAX_UNSUPPORTED")
		}
		for _, ch := range key {
			if ch != '_' && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
				return "", sandboxCommandError("CREDENTIAL_SYNTAX_UNSUPPORTED")
			}
		}
		if key != "SANDBOX_TINVEST_TOKEN" {
			continue
		}
		if token != "" {
			return "", sandboxCommandError("CREDENTIAL_AMBIGUOUS")
		}
		if value == "" {
			return "", sandboxCommandError("CREDENTIAL_UNAVAILABLE")
		}
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		if strings.ContainsAny(value, " \t\r\n$`\\\"'") {
			return "", sandboxCommandError("CREDENTIAL_SYNTAX_UNSUPPORTED")
		}
		token = value
	}
	if token == "" {
		return "", sandboxCommandError("CREDENTIAL_UNAVAILABLE")
	}
	if !sandboxprobe.ValidToken(token) {
		return "", sandboxCommandError("CREDENTIAL_INVALID")
	}
	return token, nil
}
