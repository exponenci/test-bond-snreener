package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/sigaziev/bond-screener/internal/connectors/sandboxprobe"
)

var errSandboxProbe = errors.New("sandbox probe unavailable; check opt-in, local credential, or sanitized diagnostics")

func runSandboxProbe(args []string, output io.Writer) error {
	return runSandboxProbeWith(args, output, sandboxprobe.Run)
}

func runSandboxProbeWith(args []string, output io.Writer, probe func(context.Context, string) (sandboxprobe.Result, error)) error {
	flags := flag.NewFlagSet("sandbox-probe", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	allowNetwork := flags.Bool("allow-network", false, "explicitly permit one sandbox read request")
	envFile := flags.String("env-file", "", "private local .env file containing SANDBOX_TINVEST_TOKEN")
	if flags.Parse(args) != nil || len(flags.Args()) != 0 || !*allowNetwork {
		return errSandboxProbe
	}
	var token string
	if *envFile != "" {
		if _, exists := os.LookupEnv("SANDBOX_TINVEST_TOKEN"); exists {
			return errSandboxProbe
		}
		var err error
		token, err = sandboxTokenFromFile(*envFile)
		if err != nil {
			return errSandboxProbe
		}
	} else {
		token = os.Getenv("SANDBOX_TINVEST_TOKEN")
	}
	result, err := probe(context.Background(), token)
	if err != nil {
		return errSandboxProbe
	}
	return json.NewEncoder(output).Encode(result)
}

// The file is parsed as data; it is never evaluated as shell code.
func sandboxTokenFromFile(path string) (string, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errSandboxProbe
	}
	file := os.NewFile(uintptr(fd), "sandbox credential")
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0177 != 0 || info.Size() > 16<<10 {
		return "", errSandboxProbe
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != uint32(os.Geteuid()) {
		return "", errSandboxProbe
	}
	data, err := io.ReadAll(io.LimitReader(file, (16<<10)+1))
	if err != nil || len(data) > 16<<10 {
		return "", errSandboxProbe
	}
	var token string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" || strings.TrimSpace(key) != key {
			return "", errSandboxProbe
		}
		for _, ch := range key {
			if ch != '_' && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
				return "", errSandboxProbe
			}
		}
		if key != "SANDBOX_TINVEST_TOKEN" {
			continue
		}
		if token != "" || value == "" {
			return "", errSandboxProbe
		}
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		if strings.ContainsAny(value, " \t\r\n$`\\\"'") {
			return "", errSandboxProbe
		}
		token = value
	}
	if token == "" {
		return "", errSandboxProbe
	}
	return token, nil
}
