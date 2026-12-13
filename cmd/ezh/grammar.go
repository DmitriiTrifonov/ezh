package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/syntax"
)

type grammarSpec struct {
	repository string
	subdir     string
	queryDir   string
}

var grammarSpecs = map[string]grammarSpec{
	"go":           {repository: "https://github.com/tree-sitter/tree-sitter-go.git"},
	"rust":         {repository: "https://github.com/tree-sitter/tree-sitter-rust.git"},
	"python":       {repository: "https://github.com/tree-sitter/tree-sitter-python.git"},
	"javascript":   {repository: "https://github.com/tree-sitter/tree-sitter-javascript.git"},
	"typescript":   {repository: "https://github.com/tree-sitter/tree-sitter-typescript.git", subdir: "typescript", queryDir: "queries"},
	"tsx":          {repository: "https://github.com/tree-sitter/tree-sitter-typescript.git", subdir: "tsx", queryDir: "queries"},
	"json":         {repository: "https://github.com/tree-sitter/tree-sitter-json.git"},
	"c":            {repository: "https://github.com/tree-sitter/tree-sitter-c.git"},
	"cpp":          {repository: "https://github.com/tree-sitter/tree-sitter-cpp.git"},
	"lua":          {repository: "https://github.com/tree-sitter-grammars/tree-sitter-lua.git"},
	"linkerscript": {repository: "https://github.com/tree-sitter-grammars/tree-sitter-linkerscript.git"},
}

var grammarAliases = map[string]string{
	"ld": "linkerscript",
}

func grammarCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || args[0] != "fetch" {
		fmt.Fprintln(stderr, "usage: ezh grammar fetch <go|rust|python|javascript|typescript|tsx|json|c|cpp|lua|linkerscript|ld>")
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh grammar:", err)
		return 1
	}
	path, err := fetchGrammar(p, args[1])
	if err != nil {
		fmt.Fprintln(stderr, "ezh grammar:", err)
		return 1
	}
	fmt.Fprintln(stdout, path)
	return 0
}

func fetchGrammar(p config.Paths, name string) (string, error) {
	if canonical, ok := grammarAliases[name]; ok {
		name = canonical
	}
	spec, ok := grammarSpecs[name]
	if !ok {
		return "", fmt.Errorf("unknown grammar %q", name)
	}
	checkout := filepath.Join(p.Cache, "grammars", name)
	if err := os.MkdirAll(filepath.Dir(checkout), 0o700); err != nil {
		return "", err
	}
	if err := os.RemoveAll(checkout); err != nil {
		return "", err
	}
	temporaryDir := filepath.Join(p.Cache, "tmp")
	if err := os.MkdirAll(temporaryDir, 0o700); err != nil {
		return "", err
	}
	command := func(name string, args ...string) *exec.Cmd {
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), "TMPDIR="+temporaryDir)
		return cmd
	}
	if output, err := command("git", "clone", "--depth", "1", spec.repository, checkout).CombinedOutput(); err != nil {
		return "", fmt.Errorf("git clone: %w: %s", err, strings.TrimSpace(string(output)))
	}
	source := filepath.Join(checkout, spec.subdir, "src")
	queryDir := spec.queryDir
	if queryDir == "" {
		queryDir = filepath.Join(spec.subdir, "queries")
	}
	querySource := filepath.Join(checkout, queryDir, "highlights.scm")
	if _, err := os.Stat(filepath.Join(source, "parser.c")); err != nil {
		return "", fmt.Errorf("grammar source: %w", err)
	}
	if err := os.MkdirAll(p.Grammars, 0o700); err != nil {
		return "", err
	}
	library := syntax.GrammarLibrary(p.Grammars, name)
	temporaryLibrary := library + ".tmp"
	args := []string{"-O2", "-fPIC", "-shared", "-I", source, "-o", temporaryLibrary, filepath.Join(source, "parser.c")}
	if _, err := os.Stat(filepath.Join(source, "scanner.c")); err == nil {
		args = append(args, filepath.Join(source, "scanner.c"))
	}
	if output, err := command("cc", args...).CombinedOutput(); err != nil {
		os.Remove(temporaryLibrary)
		return "", fmt.Errorf("cc: %w: %s", err, strings.TrimSpace(string(output)))
	}
	query, err := os.ReadFile(querySource)
	if err != nil {
		os.Remove(temporaryLibrary)
		return "", fmt.Errorf("highlight query: %w", err)
	}
	queryTarget := syntax.GrammarQuery(p.Grammars, name)
	temporaryQuery := queryTarget + ".tmp"
	if err := os.WriteFile(temporaryQuery, query, 0o600); err != nil {
		os.Remove(temporaryLibrary)
		return "", err
	}
	if err := os.Rename(temporaryQuery, queryTarget); err != nil {
		os.Remove(temporaryLibrary)
		os.Remove(temporaryQuery)
		return "", err
	}
	if err := os.Rename(temporaryLibrary, library); err != nil {
		os.Remove(temporaryLibrary)
		return "", err
	}
	return library, nil
}
