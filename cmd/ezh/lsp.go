package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/config"
)

type lspInstallSpec struct {
	binary string
	kind   string // go, npm, rust
	pkg    string
}

var lspInstallSpecs = map[string]lspInstallSpec{
	"gopls": {binary: "gopls", kind: "go", pkg: "golang.org/x/tools/gopls@latest"},
	"go":    {binary: "gopls", kind: "go", pkg: "golang.org/x/tools/gopls@latest"},

	"rust-analyzer": {binary: "rust-analyzer", kind: "rust"},
	"rust":          {binary: "rust-analyzer", kind: "rust"},

	"pyright":            {binary: "pyright-langserver", kind: "npm", pkg: "pyright"},
	"pyright-langserver": {binary: "pyright-langserver", kind: "npm", pkg: "pyright"},
	"python":             {binary: "pyright-langserver", kind: "npm", pkg: "pyright"},

	"typescript-language-server": {binary: "typescript-language-server", kind: "npm", pkg: "typescript-language-server typescript"},
	"typescript":                 {binary: "typescript-language-server", kind: "npm", pkg: "typescript-language-server typescript"},
	"javascript":                 {binary: "typescript-language-server", kind: "npm", pkg: "typescript-language-server typescript"},
	"tsx":                        {binary: "typescript-language-server", kind: "npm", pkg: "typescript-language-server typescript"},

	"vscode-json-language-server": {binary: "vscode-json-language-server", kind: "npm", pkg: "vscode-langservers-extracted"},
	"json":                        {binary: "vscode-json-language-server", kind: "npm", pkg: "vscode-langservers-extracted"},
}

func lspCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "status" {
		return lspStatusCmd(stdout, stderr)
	}
	if args[0] != "install" {
		fmt.Fprintln(stderr, "usage: ezh lsp [status] | lsp install <name>")
		return 2
	}
	if len(args) == 1 {
		names := make([]string, 0, len(lspInstallSpecs))
		for name := range lspInstallSpecs {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintln(stderr, "usage: ezh lsp install <name>")
		fmt.Fprintln(stderr, "supported:", strings.Join(names, ", "))
		return 2
	}
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: ezh lsp install <name>")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh lsp:", err)
		return 1
	}
	path, err := installLSP(p, args[1])
	if err != nil {
		fmt.Fprintln(stderr, "ezh lsp:", err)
		return 1
	}
	fmt.Fprintln(stdout, path)
	return 0
}

func lspStatusCmd(stdout, stderr io.Writer) int {
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh lsp:", err)
		return 1
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh lsp:", err)
		return 1
	}
	names := make([]string, 0, len(cfg.Languages))
	for name := range cfg.Languages {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		lang := cfg.Languages[name]
		command := strings.Join(lang.Command, " ")
		if command == "" {
			command = "(disabled)"
		}
		fmt.Fprintf(stdout, "%-12s %s\n", name, command)
	}
	return 0
}

func installLSP(p config.Paths, name string) (string, error) {
	spec, ok := lspInstallSpecs[name]
	if !ok {
		return "", fmt.Errorf("unknown language server %q", name)
	}
	if found, err := exec.LookPath(spec.binary); err == nil {
		return found, nil
	}
	binDir := filepath.Join(p.LSP, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(binDir, spec.binary)
	if fi, err := os.Stat(target); err == nil && !fi.IsDir() {
		return target, nil
	}
	switch spec.kind {
	case "go":
		if err := goInstall(p, binDir, spec.pkg); err != nil {
			return "", err
		}
	case "npm":
		if err := npmInstall(p, binDir, spec); err != nil {
			return "", err
		}
	case "rust":
		if err := downloadRustAnalyzer(target); err != nil {
			return "", err
		}
	}
	if _, err := os.Stat(target); err != nil {
		return "", fmt.Errorf("%s was not installed at %s", spec.binary, target)
	}
	return target, nil
}

func goInstall(p config.Paths, binDir, pkg string) error {
	cache := filepath.Join(p.Cache, "go")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return err
	}
	cmd := exec.Command("go", "install", pkg)
	cmd.Env = append(os.Environ(),
		"GOBIN="+binDir,
		"GOCACHE="+filepath.Join(cache, "build"),
		"GOPATH="+filepath.Join(cache, "path"),
		"GOMODCACHE="+filepath.Join(cache, "mod"),
		"TMPDIR="+filepath.Join(p.Cache, "tmp"),
	)
	if err := os.MkdirAll(filepath.Join(p.Cache, "tmp"), 0o700); err != nil {
		return err
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go install %s: %w: %s", pkg, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func npmInstall(p config.Paths, binDir string, spec lspInstallSpec) error {
	if _, err := exec.LookPath("npm"); err != nil {
		return fmt.Errorf("npm is required to install %s", spec.binary)
	}
	if err := os.MkdirAll(p.LSP, 0o700); err != nil {
		return err
	}
	args := []string{"install", "--prefix", p.LSP, "--cache", filepath.Join(p.Cache, "npm"), "--no-audit", "--no-fund"}
	args = append(args, strings.Fields(spec.pkg)...)
	cmd := exec.Command("npm", args...)
	cmd.Env = append(os.Environ(), "TMPDIR="+filepath.Join(p.Cache, "tmp"))
	if err := os.MkdirAll(filepath.Join(p.Cache, "tmp"), 0o700); err != nil {
		return err
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("npm install %s: %w: %s", spec.pkg, err, strings.TrimSpace(string(output)))
	}
	source := filepath.Join(p.LSP, "node_modules", ".bin", spec.binary)
	if _, err := os.Stat(source); err != nil {
		return fmt.Errorf("npm installed %s but %s is missing", spec.pkg, source)
	}
	link := filepath.Join(binDir, spec.binary)
	_ = os.Remove(link)
	return os.Symlink(source, link)
}

func downloadRustAnalyzer(target string) error {
	platform := ""
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		platform = "aarch64-apple-darwin"
	case "darwin/amd64":
		platform = "x86_64-apple-darwin"
	case "linux/arm64":
		platform = "aarch64-unknown-linux-gnu"
	case "linux/amd64":
		platform = "x86_64-unknown-linux-gnu"
	default:
		return fmt.Errorf("no rust-analyzer release for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	url := "https://github.com/rust-lang/rust-analyzer/releases/latest/download/rust-analyzer-" + platform + ".gz"
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return err
	}
	defer gz.Close()
	tmp, err := os.CreateTemp(filepath.Dir(target), ".rust-analyzer-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := io.Copy(tmp, gz); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, target); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
