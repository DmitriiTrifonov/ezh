package task

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// TestCase is one runnable test target discovered in a source file.
type TestCase struct {
	Name    string   // display name, e.g. "TestRender", "TestRender/sub", "package core"
	Line    int      // 0-based line number where the gutter Play button sits
	Kind    string   // "test", "subtest", "benchmark", "fuzz", "example", "package", "suite"
	Command []string // executable and arguments
	Dir     string   // working directory (absolute, or "" for project root)
	Shell   string   // copyable command for a terminal started in project root
}

// DiscoverTests scans src for runnable tests (and shell scripts) in path and
// builds both the direct argv Command and the copyable terminal Shell command.
// root is the project root used to format relative package/file paths; when
// empty, filepath.Dir(path) is used. Returned cases are sorted by Line with at
// most one entry per line.
func DiscoverTests(path, root string, src []byte) []TestCase {
	if path == "" {
		return nil
	}
	base := filepath.Base(path)
	lower := strings.ToLower(base)
	switch {
	case strings.HasSuffix(lower, "_test.go"):
		if len(src) == 0 {
			return nil
		}
		return discoverGoTests(path, root, src)
	case strings.HasSuffix(lower, ".rs"):
		if len(src) == 0 {
			return nil
		}
		return discoverRustTests(path, root, src)
	case isPythonTestFile(lower):
		if len(src) == 0 {
			return nil
		}
		return discoverPythonTests(path, root, src)
	case isJSTestFile(lower):
		if len(src) == 0 {
			return nil
		}
		return discoverJSTests(path, root, src)
	case isShellScriptFile(lower) || bytes.HasPrefix(src, []byte("#!")):
		return discoverShellScript(path, root, src)
	default:
		return nil
	}
}

func isPythonTestFile(lowerBase string) bool {
	return strings.HasSuffix(lowerBase, ".py") &&
		(strings.HasPrefix(lowerBase, "test_") || strings.HasSuffix(lowerBase, "_test.py"))
}

func isJSTestFile(lowerBase string) bool {
	for _, ext := range []string{".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs"} {
		if strings.HasSuffix(lowerBase, ".test"+ext) || strings.HasSuffix(lowerBase, ".spec"+ext) {
			return true
		}
	}
	return false
}

func isShellScriptFile(lowerBase string) bool {
	for _, ext := range []string{".sh", ".bash", ".zsh", ".ksh", ".dash", ".ash", ".fish"} {
		if strings.HasSuffix(lowerBase, ext) {
			return true
		}
	}
	return false
}

func isKnownShell(name string) bool {
	switch strings.ToLower(name) {
	case "sh", "bash", "zsh", "dash", "ksh", "ash", "mksh", "fish", "csh", "tcsh":
		return true
	}
	return false
}

func shellForExtension(lowerBase string) string {
	switch {
	case strings.HasSuffix(lowerBase, ".bash"):
		return "bash"
	case strings.HasSuffix(lowerBase, ".zsh"):
		return "zsh"
	case strings.HasSuffix(lowerBase, ".ksh"):
		return "ksh"
	case strings.HasSuffix(lowerBase, ".dash"):
		return "dash"
	case strings.HasSuffix(lowerBase, ".ash"):
		return "ash"
	case strings.HasSuffix(lowerBase, ".fish"):
		return "fish"
	default:
		return "sh"
	}
}

// parseShellShebang extracts the shell interpreter and flags from a `#!`
// header line. It returns ok=false when src does not start with a shell
// shebang (for example, python3 or node scripts).
func parseShellShebang(src []byte) ([]string, bool) {
	if !bytes.HasPrefix(src, []byte("#!")) {
		return nil, false
	}
	first := src
	if nl := bytes.IndexByte(first, '\n'); nl >= 0 {
		first = first[:nl]
	}
	line := strings.TrimSpace(strings.TrimRight(string(first[2:]), "\r"))
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return nil, false
	}
	if filepath.Base(fields[0]) == "env" {
		i := 1
		for i < len(fields) && strings.HasPrefix(fields[i], "-") {
			i++
		}
		if i >= len(fields) {
			return nil, false
		}
		prog := fields[i]
		if !isKnownShell(filepath.Base(prog)) {
			return nil, false
		}
		out := make([]string, 0, len(fields)-i)
		out = append(out, prog)
		out = append(out, fields[i+1:]...)
		return out, true
	}
	prog := fields[0]
	base := filepath.Base(prog)
	if !isKnownShell(base) {
		return nil, false
	}
	dir := filepath.Dir(prog)
	if dir == "/bin" || dir == "/usr/bin" {
		prog = base
	}
	out := make([]string, 0, len(fields))
	out = append(out, prog)
	out = append(out, fields[1:]...)
	return out, true
}

// ShellScriptCase builds a runnable TestCase for a shell script at path in
// workDir (defaulting to filepath.Dir(path)) with optional extra arguments.
func ShellScriptCase(path, root, workDir string, src []byte, extraArgs []string) (TestCase, bool) {
	if path == "" {
		return TestCase{}, false
	}
	base := filepath.Base(path)
	lower := strings.ToLower(base)
	interp, hasShebang := parseShellShebang(src)
	if !hasShebang {
		if !isShellScriptFile(lower) {
			return TestCase{}, false
		}
		interp = []string{shellForExtension(lower)}
	}
	dir := workDir
	if dir == "" {
		dir = filepath.Dir(path)
	}
	target := relFilePath(dir, path)
	cmd := make([]string, 0, len(interp)+1+len(extraArgs))
	cmd = append(cmd, interp...)
	cmd = append(cmd, target)
	cmd = append(cmd, extraArgs...)
	return TestCase{
		Name:    base,
		Line:    0,
		Kind:    "script",
		Command: cmd,
		Dir:     dir,
		Shell:   FormatShellCommand(cmd, dir, root),
	}, true
}

func discoverShellScript(path, root string, src []byte) []TestCase {
	tc, ok := ShellScriptCase(path, root, filepath.Dir(path), src, nil)
	if !ok {
		return nil
	}
	return []TestCase{tc}
}

// SplitShellArgs splits a shell-style argument string (supporting single
// quotes, double quotes, and backslash escapes) into argv elements.
func SplitShellArgs(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\' || s[i+1] == '$' || s[i+1] == '`') {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote = c
			inToken = true
		case c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
			inToken = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, &shellQuoteError{quote: quote}
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}

type shellQuoteError struct{ quote byte }

func (e *shellQuoteError) Error() string {
	return "unterminated " + string(e.quote) + " quote"
}

// FormatShellCommand formats a command for POSIX shells (sh/bash/zsh), quoting
// only arguments that contain shell metacharacters or whitespace. When dir
// differs from root, a `cd <rel> && ` prefix is added so pasting the command
// into a terminal at root runs in the right directory.
func FormatShellCommand(cmd []string, dir, root string) string {
	var b strings.Builder
	if dir != "" && root != "" {
		cDir := filepath.Clean(dir)
		cRoot := filepath.Clean(root)
		if cDir != cRoot {
			target := cDir
			if rel, err := filepath.Rel(cRoot, cDir); err == nil && filepath.IsLocal(rel) && rel != "." {
				target = filepath.ToSlash(rel)
			}
			b.WriteString("cd ")
			b.WriteString(shellQuote(target))
			b.WriteString(" && ")
		}
	}
	for i, arg := range cmd {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(shellQuote(arg))
	}
	return b.String()
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '_', '-', '.', '/', ':', '@', '=', ',', '+':
			continue
		default:
			safe = false
		}
		break
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// findMarkerDir walks upward from start looking for any of markers, stopping
// at root (inclusive) if start is under root.
func findMarkerDir(start, root string, markers ...string) string {
	dir := filepath.Clean(start)
	stop := ""
	if root != "" {
		stop = filepath.Clean(root)
	}
	for {
		for _, m := range markers {
			if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
				return dir
			}
		}
		if stop != "" && dir == stop {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func relPackagePath(workDir, fileDir string) string {
	rel, err := filepath.Rel(workDir, fileDir)
	if err != nil || !filepath.IsLocal(rel) {
		return "."
	}
	if rel == "." {
		return "."
	}
	return "./" + filepath.ToSlash(rel)
}

func relFilePath(workDir, path string) string {
	rel, err := filepath.Rel(workDir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return path
	}
	return filepath.ToSlash(rel)
}

// --- Go ---

var (
	goPkgRe     = regexp.MustCompile(`^\s*package\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	goFuncRe    = regexp.MustCompile(`^func\s+(Test|Benchmark|Fuzz|Example)([A-Za-z0-9_]*)\s*\(`)
	goMethodRe  = regexp.MustCompile(`^func\s*\([^)]+\)\s*(Test[A-Za-z0-9_]*)\s*\(`)
	goSubtestRe = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\.Run\s*\(\s*("(?:[^"\\]|\\.)*"|` + "`[^`]*`" + `)`)
)

type braceScope struct {
	name  string
	depth int
}

func discoverGoTests(path, root string, src []byte) []TestCase {
	fileDir := filepath.Dir(path)
	workDir := findMarkerDir(fileDir, root, "go.mod")
	if workDir == "" {
		if root != "" {
			workDir = root
		} else {
			workDir = fileDir
		}
	}
	pkg := relPackagePath(workDir, fileDir)
	if rel, err := filepath.Rel(workDir, fileDir); err != nil || !filepath.IsLocal(rel) {
		workDir = fileDir
		pkg = "."
	}

	lines := bytes.Split(src, []byte{'\n'})
	var out []TestCase
	var inBlockComment bool
	depth := 0
	var currentFunc string
	var currentKind string
	var subStack []braceScope
	pkgAdded := false

	for lineNum, raw := range lines {
		line := string(bytes.TrimRight(raw, "\r"))
		code, delta, nextBlock := scanCStyleBraces(line, inBlockComment, false)
		trimmed := strings.TrimSpace(code)

		if depth == 0 {
			currentFunc = ""
			currentKind = ""
			subStack = subStack[:0]
		} else {
			for len(subStack) > 0 && depth <= subStack[len(subStack)-1].depth {
				subStack = subStack[:len(subStack)-1]
			}
		}

		if depth == 0 && !inBlockComment {
			if !pkgAdded {
				if m := goPkgRe.FindStringSubmatch(code); m != nil {
					pkgAdded = true
					cmd := []string{"go", "test", "-v", pkg}
					out = append(out, TestCase{
						Name:    "package " + m[1],
						Line:    lineNum,
						Kind:    "package",
						Command: cmd,
						Dir:     workDir,
						Shell:   FormatShellCommand(cmd, workDir, root),
					})
				}
			}
			if m := goFuncRe.FindStringSubmatch(trimmed); m != nil {
				prefix, suffix := m[1], m[2]
				name := prefix + suffix
				if isValidGoTestName(prefix, suffix) {
					var cmd []string
					var kind string
					switch prefix {
					case "Test":
						kind = "test"
						cmd = []string{"go", "test", "-v", "-run", "^" + name + "$", pkg}
					case "Benchmark":
						kind = "benchmark"
						cmd = []string{"go", "test", "-v", "-run", "^$", "-bench", "^" + name + "$", pkg}
					case "Fuzz":
						kind = "fuzz"
						cmd = []string{"go", "test", "-v", "-run", "^" + name + "$", pkg}
					case "Example":
						kind = "example"
						cmd = []string{"go", "test", "-v", "-run", "^" + name + "$", pkg}
					}
					out = append(out, TestCase{
						Name:    name,
						Line:    lineNum,
						Kind:    kind,
						Command: cmd,
						Dir:     workDir,
						Shell:   FormatShellCommand(cmd, workDir, root),
					})
					currentFunc = name
					currentKind = kind
				}
			} else if m := goMethodRe.FindStringSubmatch(trimmed); m != nil {
				name := m[1]
				if isValidGoTestName("Test", strings.TrimPrefix(name, "Test")) {
					cmd := []string{"go", "test", "-v", "-run", "/^" + name + "$", pkg}
					out = append(out, TestCase{
						Name:    name,
						Line:    lineNum,
						Kind:    "suite",
						Command: cmd,
						Dir:     workDir,
						Shell:   FormatShellCommand(cmd, workDir, root),
					})
					currentFunc = name
					currentKind = "suite"
				}
			}
		} else if currentFunc != "" && (currentKind == "test" || currentKind == "benchmark" || currentKind == "suite") && !inBlockComment {
			if m := goSubtestRe.FindStringSubmatch(code); m != nil {
				if sub, err := strconv.Unquote(m[1]); err == nil && sub != "" {
					parts := make([]string, 0, len(subStack)+2)
					displayParts := make([]string, 0, len(subStack)+2)
					if currentKind == "suite" {
						parts = append(parts, "", "^"+regexp.QuoteMeta(currentFunc)+"$")
					} else {
						parts = append(parts, "^"+regexp.QuoteMeta(currentFunc)+"$")
					}
					displayParts = append(displayParts, currentFunc)
					for _, s := range subStack {
						parts = append(parts, "^"+goSubtestPattern(s.name)+"$")
						displayParts = append(displayParts, s.name)
					}
					parts = append(parts, "^"+goSubtestPattern(sub)+"$")
					displayParts = append(displayParts, sub)

					pattern := strings.Join(parts, "/")
					var cmd []string
					if currentKind == "benchmark" {
						cmd = []string{"go", "test", "-v", "-run", "^$", "-bench", pattern, pkg}
					} else {
						cmd = []string{"go", "test", "-v", "-run", pattern, pkg}
					}
					out = append(out, TestCase{
						Name:    strings.Join(displayParts, "/"),
						Line:    lineNum,
						Kind:    "subtest",
						Command: cmd,
						Dir:     workDir,
						Shell:   FormatShellCommand(cmd, workDir, root),
					})
					if delta > 0 {
						subStack = append(subStack, braceScope{name: sub, depth: depth})
					}
				}
			}
		}

		depth += delta
		if depth < 0 {
			depth = 0
		}
		inBlockComment = nextBlock
	}
	return out
}

func isValidGoTestName(prefix, suffix string) bool {
	if prefix == "Test" && suffix == "Main" {
		return false
	}
	if suffix == "" {
		return prefix == "Example" || prefix == "Test"
	}
	r := rune(suffix[0])
	return !unicode.IsLower(r)
}

func goSubtestPattern(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsSpace(r) {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	return regexp.QuoteMeta(b.String())
}

// --- Rust ---

var (
	rustModRe = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+([A-Za-z_][A-Za-z0-9_]*)\s*\{`)
	rustFnRe  = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?fn\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:<[^>]*>)?\s*\(`)
)

func discoverRustTests(path, root string, src []byte) []TestCase {
	fileDir := filepath.Dir(path)
	workDir := findMarkerDir(fileDir, root, "Cargo.toml")
	if workDir == "" {
		if root != "" {
			workDir = root
		} else {
			workDir = fileDir
		}
	}

	lines := bytes.Split(src, []byte{'\n'})
	var out []TestCase
	var inBlockComment bool
	depth := 0
	var modStack []braceScope
	pendingTestAttr := false
	pendingCfgTest := false

	for lineNum, raw := range lines {
		line := string(bytes.TrimRight(raw, "\r"))
		code, delta, nextBlock := scanCStyleBraces(line, inBlockComment, false)
		trimmed := strings.TrimSpace(code)

		for len(modStack) > 0 && depth <= modStack[len(modStack)-1].depth {
			modStack = modStack[:len(modStack)-1]
		}

		if !inBlockComment && trimmed != "" {
			switch {
			case strings.HasPrefix(trimmed, "#["):
				if isRustTestAttr(trimmed) {
					pendingTestAttr = true
				}
				if strings.Contains(trimmed, "cfg(test)") {
					pendingCfgTest = true
				}
			case rustModRe.MatchString(code):
				m := rustModRe.FindStringSubmatch(code)
				modName := m[1]
				fullMod := joinRustPath(modStack, modName)
				if pendingCfgTest {
					cmd := []string{"cargo", "test", fullMod, "--", "--nocapture"}
					out = append(out, TestCase{
						Name:    fullMod,
						Line:    lineNum,
						Kind:    "suite",
						Command: cmd,
						Dir:     workDir,
						Shell:   FormatShellCommand(cmd, workDir, root),
					})
				}
				if delta > 0 {
					modStack = append(modStack, braceScope{name: modName, depth: depth})
				}
				pendingTestAttr = false
				pendingCfgTest = false
			case rustFnRe.MatchString(code):
				if pendingTestAttr {
					m := rustFnRe.FindStringSubmatch(code)
					fullName := joinRustPath(modStack, m[1])
					cmd := []string{"cargo", "test", fullName, "--", "--exact", "--nocapture"}
					out = append(out, TestCase{
						Name:    fullName,
						Line:    lineNum,
						Kind:    "test",
						Command: cmd,
						Dir:     workDir,
						Shell:   FormatShellCommand(cmd, workDir, root),
					})
				}
				pendingTestAttr = false
				pendingCfgTest = false
			default:
				pendingTestAttr = false
				pendingCfgTest = false
			}
		}

		depth += delta
		if depth < 0 {
			depth = 0
		}
		inBlockComment = nextBlock
	}
	return out
}

func isRustTestAttr(trimmed string) bool {
	if trimmed == "#[test]" || strings.HasPrefix(trimmed, "#[test(") {
		return true
	}
	for _, pat := range []string{"::test]", "::test(", "#[rstest]", "#[rstest("} {
		if strings.Contains(trimmed, pat) {
			return true
		}
	}
	return false
}

func joinRustPath(stack []braceScope, leaf string) string {
	if len(stack) == 0 {
		return leaf
	}
	parts := make([]string, 0, len(stack)+1)
	for _, s := range stack {
		parts = append(parts, s.name)
	}
	parts = append(parts, leaf)
	return strings.Join(parts, "::")
}

// --- Python ---

var (
	pyClassRe = regexp.MustCompile(`^class\s+(Test[A-Za-z0-9_]*)\b`)
	pyDefRe   = regexp.MustCompile(`^(?:async\s+)?def\s+(test_[A-Za-z0-9_]*)\s*\(`)
)

type pyClassScope struct {
	name   string
	indent int
}

func discoverPythonTests(path, root string, src []byte) []TestCase {
	workDir := root
	if workDir == "" {
		workDir = filepath.Dir(path)
	}
	rel := relFilePath(workDir, path)

	lines := bytes.Split(src, []byte{'\n'})
	var out []TestCase
	var classes []pyClassScope

	for lineNum, raw := range lines {
		line := string(bytes.TrimRight(raw, "\r"))
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingIndent(line)
		for len(classes) > 0 && indent <= classes[len(classes)-1].indent {
			classes = classes[:len(classes)-1]
		}
		if m := pyClassRe.FindStringSubmatch(trimmed); m != nil {
			cls := m[1]
			target := rel + "::" + cls
			cmd := []string{"pytest", target}
			out = append(out, TestCase{
				Name:    cls,
				Line:    lineNum,
				Kind:    "suite",
				Command: cmd,
				Dir:     workDir,
				Shell:   FormatShellCommand(cmd, workDir, root),
			})
			classes = append(classes, pyClassScope{name: cls, indent: indent})
			continue
		}
		if m := pyDefRe.FindStringSubmatch(trimmed); m != nil {
			fn := m[1]
			name := fn
			target := rel + "::" + fn
			if len(classes) > 0 {
				parts := make([]string, 0, len(classes)+1)
				for _, c := range classes {
					parts = append(parts, c.name)
				}
				parts = append(parts, fn)
				name = strings.Join(parts, "::")
				target = rel + "::" + name
			}
			cmd := []string{"pytest", target}
			out = append(out, TestCase{
				Name:    name,
				Line:    lineNum,
				Kind:    "test",
				Command: cmd,
				Dir:     workDir,
				Shell:   FormatShellCommand(cmd, workDir, root),
			})
		}
	}
	return out
}

func leadingIndent(line string) int {
	n := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

// --- JavaScript / TypeScript ---

var jsCallRe = regexp.MustCompile(`^\s*(describe|it|test)(?:\.(?:only|concurrent))?\s*\(\s*('(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*"|` + "`[^`$]*`" + `)`)

func discoverJSTests(path, root string, src []byte) []TestCase {
	fileDir := filepath.Dir(path)
	workDir := findMarkerDir(fileDir, root, "package.json")
	if workDir == "" {
		if root != "" {
			workDir = root
		} else {
			workDir = fileDir
		}
	}
	rel := relFilePath(workDir, path)
	runner := detectJSRunner(workDir)

	lines := bytes.Split(src, []byte{'\n'})
	var out []TestCase
	var inBlockComment bool
	depth := 0
	var describes []braceScope

	for lineNum, raw := range lines {
		line := string(bytes.TrimRight(raw, "\r"))
		code, delta, nextBlock := scanCStyleBraces(line, inBlockComment, true)

		for len(describes) > 0 && depth <= describes[len(describes)-1].depth {
			describes = describes[:len(describes)-1]
		}

		if !inBlockComment {
			if m := jsCallRe.FindStringSubmatch(code); m != nil {
				callee, lit := m[1], m[2]
				name := unquoteJSString(lit)
				if name != "" {
					parts := make([]string, 0, len(describes)+1)
					for _, d := range describes {
						parts = append(parts, d.name)
					}
					parts = append(parts, name)
					fullName := strings.Join(parts, " ")
					cmd := jsTestCommand(runner, rel, fullName)
					kind := "test"
					if callee == "describe" {
						kind = "suite"
						if delta > 0 {
							describes = append(describes, braceScope{name: name, depth: depth})
						}
					}
					out = append(out, TestCase{
						Name:    fullName,
						Line:    lineNum,
						Kind:    kind,
						Command: cmd,
						Dir:     workDir,
						Shell:   FormatShellCommand(cmd, workDir, root),
					})
				}
			}
		}

		_ = code
		depth += delta
		if depth < 0 {
			depth = 0
		}
		inBlockComment = nextBlock
	}
	return out
}

func detectJSRunner(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return "npm"
	}
	var pkg struct {
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return "npm"
	}
	testScript := pkg.Scripts["test"]
	switch {
	case pkg.DevDependencies["vitest"] != "" || pkg.Dependencies["vitest"] != "" || strings.Contains(testScript, "vitest"):
		return "vitest"
	case pkg.DevDependencies["jest"] != "" || pkg.Dependencies["jest"] != "" || strings.Contains(testScript, "jest"):
		return "jest"
	case strings.Contains(testScript, "bun test"):
		return "bun"
	default:
		return "npm"
	}
}

func jsTestCommand(runner, rel, name string) []string {
	switch runner {
	case "vitest":
		return []string{"npx", "vitest", "run", rel, "-t", name}
	case "jest":
		return []string{"npx", "jest", rel, "-t", name}
	case "bun":
		return []string{"bun", "test", rel, "-t", name}
	default:
		return []string{"npm", "test", "--", rel, "-t", name}
	}
}

func unquoteJSString(lit string) string {
	if len(lit) < 2 {
		return ""
	}
	q := lit[0]
	inner := lit[1 : len(lit)-1]
	if q == '`' {
		return inner
	}
	if q == '"' {
		if s, err := strconv.Unquote(lit); err == nil {
			return s
		}
		return inner
	}
	// Single-quoted JS string: unescape \' and \\.
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		if inner[i] == '\\' && i+1 < len(inner) {
			i++
			b.WriteByte(inner[i])
			continue
		}
		b.WriteByte(inner[i])
	}
	return b.String()
}

// scanCStyleBraces strips C-style comments from one line and counts net `{`/`}`
// brace depth outside comments and string/char literals. When singleQuoteStr is
// false (Go, Rust), `'` is only treated as a char literal when it closes within
// a short character literal so Rust lifetimes like `'a` do not eat braces.
func scanCStyleBraces(line string, inBlock, singleQuoteStr bool) (code string, delta int, nextBlock bool) {
	var b strings.Builder
	b.Grow(len(line))
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inBlock {
			if c == '*' && i+1 < len(line) && line[i+1] == '/' {
				inBlock = false
				i++
			}
			continue
		}
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && quote != '`' && i+1 < len(line) {
				i++
				b.WriteByte(line[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '/' && i+1 < len(line) {
			if line[i+1] == '/' {
				break
			}
			if line[i+1] == '*' {
				inBlock = true
				i++
				continue
			}
		}
		if c == '"' || c == '`' || (c == '\'' && singleQuoteStr) {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == '\'' && !singleQuoteStr {
			// Skip Go/Rust character literals ('a', '\n', '\'') without swallowing Rust lifetimes ('a).
			if i+2 < len(line) && line[i+1] != '\\' && line[i+2] == '\'' {
				b.WriteString(line[i : i+3])
				i += 2
				continue
			}
			if i+3 < len(line) && line[i+1] == '\\' && line[i+3] == '\'' {
				b.WriteString(line[i : i+4])
				i += 3
				continue
			}
		}
		if c == '{' {
			delta++
		} else if c == '}' {
			delta--
		}
		b.WriteByte(c)
	}
	return b.String(), delta, inBlock
}
