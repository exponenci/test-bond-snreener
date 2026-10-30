package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigaziev/bond-screener/internal/connectors/sandboxprobe"
)

func TestSandboxCommandRequiresExplicitOptIn(t *testing.T) {
	t.Setenv("SANDBOX_TINVEST_TOKEN", "mock-only-secret")
	called := false
	probe := func(context.Context, string) (sandboxprobe.Result, error) {
		called = true
		return sandboxprobe.Result{}, nil
	}
	for _, args := range [][]string{nil, {"-json"}, {"-allow-network", "-config", "configs/local.example.json"}, {"-allow-network", "unexpected"}} {
		var output bytes.Buffer
		if err := runSandboxProbeWith(args, &output, probe); !errors.Is(err, errSandboxProbe) || called || output.Len() != 0 {
			t.Fatal("sandbox probe ran without exact opt-in")
		}
	}
}

func TestSandboxCommandUsesPrivateFileOnlyWithExplicitFlag(t *testing.T) {
	t.Setenv("SANDBOX_TINVEST_TOKEN", "")
	if err := os.Unsetenv("SANDBOX_TINVEST_TOKEN"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("# local only\nOTHER_KEY=unrelated\nSANDBOX_TINVEST_TOKEN='mock-only-secret'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	called := 0
	probe := func(_ context.Context, token string) (sandboxprobe.Result, error) {
		called++
		if token != "mock-only-secret" {
			t.Fatal("parsed credential changed")
		}
		zero := 0
		return sandboxprobe.Result{State: "SANDBOX_READ_ONLY_OBSERVED", AccountCount: &zero}, nil
	}
	var output bytes.Buffer
	if err := runSandboxProbeWith([]string{"-allow-network", "-env-file", path}, &output, probe); err != nil || called != 1 || strings.Contains(output.String(), "mock-only-secret") || !strings.Contains(output.String(), `"account_count":0`) {
		t.Fatalf("private file probe failed: output=%s error=%v", output.String(), err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("sandbox probe wrote state")
	}
}

func TestSandboxCredentialParserRejectsUnsafeFilesAndSyntax(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, ".env")
	if err := os.WriteFile(good, []byte("SANDBOX_TINVEST_TOKEN=mock-only-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(dir, "link.env")
	if err := os.Symlink(good, symlink); err != nil {
		t.Fatal(err)
	}
	if _, err := sandboxTokenFromFile(symlink); !errors.Is(err, errSandboxProbe) {
		t.Fatal("symlink accepted")
	}
	if err := os.Chmod(good, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := sandboxTokenFromFile(good); !errors.Is(err, errSandboxProbe) {
		t.Fatal("world-readable secret accepted")
	}
	if err := os.Chmod(good, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(good, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := sandboxTokenFromFile(good); !errors.Is(err, errSandboxProbe) {
		t.Fatal("executable secret accepted")
	}
	if err := os.Chmod(good, 0600); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		"SANDBOX_TINVEST_TOKEN=one\nSANDBOX_TINVEST_TOKEN=two\n",
		"export SANDBOX_TINVEST_TOKEN=mock-only-secret\n",
		"SANDBOX_TINVEST_TOKEN=$(echo unsafe)\n",
		"SANDBOX_TINVEST_TOKEN=`echo unsafe`\n",
		"SANDBOX_TINVEST_TOKEN=\"unterminated\n",
		strings.Repeat("x", (16<<10)+1),
	} {
		if err := os.WriteFile(good, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if token, err := sandboxTokenFromFile(good); !errors.Is(err, errSandboxProbe) || token != "" {
			t.Fatal("unsafe credential file accepted")
		}
	}
}

func TestSandboxCommandRedactsProbeFailure(t *testing.T) {
	t.Setenv("SANDBOX_TINVEST_TOKEN", "mock-only-secret")
	var output bytes.Buffer
	err := runSandboxProbeWith([]string{"-allow-network"}, &output, func(context.Context, string) (sandboxprobe.Result, error) {
		return sandboxprobe.Result{}, errors.New("private-account mock-only-secret")
	})
	if !errors.Is(err, errSandboxProbe) || output.Len() != 0 || strings.Contains(err.Error(), "private-account") || strings.Contains(err.Error(), "mock-only-secret") {
		t.Fatal("probe error leaked")
	}
}
