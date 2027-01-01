package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Config is config.toml (docs/ARCHITECTURE.md, section 11). Only the parts
// implemented so far are here; unknown keys are an error so typos show up.
type Config struct {
	Editor    Editor              `toml:"editor"`
	Agents    Agents              `toml:"agents"`
	Languages map[string]Language `toml:"languages"`
	Debuggers map[string]Debugger `toml:"debuggers"`
	Databases map[string]Database `toml:"databases"`
	Plugins   Plugins             `toml:"plugins"`
	Remote    Remote              `toml:"remote"`
	SpannerCG SpannerCG           `toml:"spannercg"`
	MCP       MCP                 `toml:"mcp"`
}

// SpannerCG configures the SpannerCG MCP server passed to ACP agents and
// printed by `ezh mcp config --server spannercg`.
type SpannerCG struct {
	Enabled *bool             `toml:"enabled"`
	Command []string          `toml:"command"`
	Env     map[string]string `toml:"env"`
	Tools   string            `toml:"tools"`
}

func (s SpannerCG) IsEnabled() bool {
	return s.Enabled != nil && *s.Enabled
}

func (s SpannerCG) MCPCommand() []string {
	if len(s.Command) > 0 {
		return append([]string(nil), s.Command...)
	}
	return []string{"spannercg", "serve", "--mcp"}
}

func (s SpannerCG) MCPEnv() map[string]string {
	out := make(map[string]string, len(s.Env)+1)
	for k, v := range s.Env {
		out[k] = v
	}
	if s.Tools != "" {
		if _, ok := s.Env["SPANNERCG_MCP_TOOLS"]; !ok {
			out["SPANNERCG_MCP_TOOLS"] = s.Tools
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ResolveSpannerCG overlays project settings on global settings.
func ResolveSpannerCG(global, project SpannerCG) SpannerCG {
	out := SpannerCG{
		Enabled: global.Enabled,
		Tools:   global.Tools,
	}
	if project.Enabled != nil {
		out.Enabled = project.Enabled
	}
	if len(project.Command) > 0 {
		out.Command = append([]string(nil), project.Command...)
	} else if len(global.Command) > 0 {
		out.Command = append([]string(nil), global.Command...)
	}
	if len(global.Env) > 0 || len(project.Env) > 0 {
		out.Env = make(map[string]string, len(global.Env)+len(project.Env))
		for k, v := range global.Env {
			out.Env[k] = v
		}
		for k, v := range project.Env {
			out.Env[k] = v
		}
	}
	if project.Tools != "" {
		out.Tools = project.Tools
	}
	return out
}

// Database configures one connection shown in the database tool window
// (docs/ARCHITECTURE.md, section 9.1). Driver is "postgres", "mysql" or
// "sqlite". Secrets should come from url_env or the CLI's own credential
// files, not from config.toml.
type Database struct {
	Driver   string   `toml:"driver"`
	URL      string   `toml:"url"`
	URLEnv   string   `toml:"url_env"`
	Host     string   `toml:"host"`
	Port     int      `toml:"port"`
	User     string   `toml:"user"`
	Database string   `toml:"database"`
	Path     string   `toml:"path"`
	ReadOnly bool     `toml:"read_only"`
	Timeout  string   `toml:"timeout"`
	Command  []string `toml:"command"`
}

// Remote is the [remote] section used by `ezh ssh`. SSH is the ssh binary
// (default "ssh"); Args are inserted before -T and the host, so port and
// identity flags work without a wrapper script. Ezh is the executable searched
// on the remote host (default "ezh").
type Remote struct {
	SSH  string   `toml:"ssh"`
	Args []string `toml:"args"`
	Ezh  string   `toml:"ezh"`
}

// Debugger configures one DAP adapter (docs/ARCHITECTURE.md, section 8.1).
// Transport is "stdio" (the default) or "tcp"; Request is "launch" or
// "attach". Launch and Attach are sent as the adapter's arguments, so their
// keys are adapter-specific (for dlv: mode, program, args, …).
type Debugger struct {
	Extensions []string       `toml:"extensions"`
	Command    []string       `toml:"command"`
	Transport  string         `toml:"transport"`
	Request    string         `toml:"request"`
	Launch     map[string]any `toml:"launch"`
	Attach     map[string]any `toml:"attach"`
}

// Plugins is the declarative [plugins] section. Install lists plugin sources
// in the same form as `ezh plugin add`; `ezh plugin sync` makes the installed
// set match it (docs/ARCHITECTURE.md, section 10.1).
type Plugins struct {
	Install []string `toml:"install"`
}

// Language configures one LSP language: which files it owns, where its
// workspace root is, and which server to start. An empty Command disables
// the server while keeping the language known to the editor.
type Language struct {
	Extensions  []string       `toml:"extensions"`
	RootMarkers []string       `toml:"root_markers"`
	Command     []string       `toml:"command"`
	LanguageID  string         `toml:"language_id"`
	Settings    map[string]any `toml:"settings"`
}

// Agents is the [agents] section. The top-level mode/allow/ask/deny lists are
// the default policy for MCP and ACP agents; [agents.policies.<name>]
// overrides them per agent identity (docs/ARCHITECTURE.md, section 4.4).
type Agents struct {
	Default   []string          `toml:"default"`
	ClaudeIDE bool              `toml:"claude_ide"`
	Mode      string            `toml:"mode"`
	Allow     []string          `toml:"allow"`
	Ask       []string          `toml:"ask"`
	Deny      []string          `toml:"deny"`
	Policies  map[string]Policy `toml:"policies"`
	ACP       ACPAgents         `toml:"acp"`
	RPC       RPCAgents         `toml:"rpc"`
}

// RPCAgents configures Pi-style JSONL RPC agents launched with `:agent rpc`
// or `ezh agent rpc`. Permissions controls external file diff review ("ask"
// default or "auto"); Debug logs incoming JSONL messages (<- ...) to the
// agent log file under <EZH_HOME>/state/agents/<id>.log.
type RPCAgents struct {
	Permissions string `toml:"permissions"`
	Debug       bool   `toml:"debug"`
}

// ParseRPCPermissions validates one RPC diff-review permission mode. Empty
// means "ask".
func ParseRPCPermissions(mode string) (string, error) {
	switch mode {
	case "", ACPAsk:
		return ACPAsk, nil
	case ACPAuto:
		return ACPAuto, nil
	default:
		return "", fmt.Errorf("unknown RPC permission mode %q, want \"ask\" or \"auto\"", mode)
	}
}

// ACP permission modes. "ask" shows every ACP tool call in the approvals
// window, "semi" approves the auto_approve tool kinds without asking, and
// "auto" approves every request the agent offers an allow option for.
const (
	ACPAsk  = "ask"
	ACPSemi = "semi"
	ACPAuto = "auto"
)

// ACPAgents configures how permission requests from ACP agents are answered.
// AutoApprove lists tool kinds (read, search, edit, execute, ...) that semi
// mode approves without a human; nil means the read-only defaults.
// Debug enables logging incoming ACP protocol messages (<- ...) to the agent
// log file under <EZH_HOME>/state/agents/<id>.log.
type ACPAgents struct {
	Permissions string   `toml:"permissions"`
	AutoApprove []string `toml:"auto_approve"`
	Debug       bool     `toml:"debug"`
}

// PermissionMode returns the configured mode, defaulting to "ask".
func (a ACPAgents) PermissionMode() string {
	if a.Permissions == "" {
		return ACPAsk
	}
	return a.Permissions
}

// AutoApproves reports whether semi mode answers a tool kind without asking.
func (a ACPAgents) AutoApproves(kind string) bool {
	if kind == "" {
		return false
	}
	kinds := a.AutoApprove
	if kinds == nil {
		kinds = DefaultACPAutoApprove()
	}
	kind = strings.ToLower(kind)
	for _, k := range kinds {
		if strings.ToLower(k) == kind {
			return true
		}
	}
	return false
}

// DefaultACPAutoApprove is the read-only set semi mode trusts.
func DefaultACPAutoApprove() []string {
	return []string{"read", "search", "think"}
}

// ParseACPPermissions validates one ACP permission mode. An empty mode means
// "ask".
func ParseACPPermissions(mode string) (string, error) {
	switch mode {
	case "", ACPAsk:
		return ACPAsk, nil
	case ACPSemi:
		return ACPSemi, nil
	case ACPAuto:
		return ACPAuto, nil
	default:
		return "", fmt.Errorf("unknown ACP permission mode %q, want \"ask\", \"semi\" or \"auto\"", mode)
	}
}

// Policy is one agent's access policy. Mode is "propose" (edits accumulate in
// a reviewable changeset) or "direct" (edits apply immediately). Patterns are
// method names such as "buffer.read", "lsp.*" or "*".
type Policy struct {
	Mode  string   `toml:"mode"`
	Allow []string `toml:"allow"`
	Ask   []string `toml:"ask"`
	Deny  []string `toml:"deny"`
}

// Project is the optional .ezh.toml in a project root. It never contains
// machine state and is never created automatically.
type Project struct {
	Agents    ProjectAgents   `toml:"agents"`
	Tasks     map[string]Task `toml:"tasks"`
	SpannerCG SpannerCG       `toml:"spannercg"`
	MCP       MCP             `toml:"mcp"`
}

// ProjectAgents is the [agents] section of .ezh.toml. Unlike config.toml it
// has no command and no Claude bridge switch.
type ProjectAgents struct {
	Mode     string            `toml:"mode"`
	Allow    []string          `toml:"allow"`
	Ask      []string          `toml:"ask"`
	Deny     []string          `toml:"deny"`
	Policies map[string]Policy `toml:"policies"`
}

// Task is one named command from .ezh.toml.
type Task struct {
	Command []string `toml:"command"`
	Dir     string   `toml:"dir,omitempty"` // relative to the project root
}

// Editor is the [editor] section.
type Editor struct {
	Keys        string `toml:"keys"`         // "vim" or "select"
	TabWidth    int    `toml:"tab_width"`    // display width of a tab
	Mouse       bool   `toml:"mouse"`        // capture the mouse
	LineNumbers bool   `toml:"line_numbers"` // show the gutter
	Wrap        *bool  `toml:"wrap"`         // nil = unset (prompts on overflow), true/false = explicit
	WrapMode    string `toml:"wrap_mode"`    // "word" (default) or "char"
	BreakIndent *bool  `toml:"break_indent"` // nil = default (true for word wrap, false for char wrap)
	MouseScroll string `toml:"mouse_scroll"` // "cursor" or "free"; empty prompts on first wheel event
	ScrollOff   int    `toml:"scroll_off"`   // lines kept visible around the cursor
	InlayHints  bool   `toml:"inlay_hints"`  // render language-server inlay hints
	ToolStrip   bool   `toml:"tool_strip"`   // show the clickable tool-window icon stripe
	Breadcrumbs bool   `toml:"breadcrumbs"`  // show the symbol path bar above the editor
	Tiles       Tiles  `toml:"tiles"`        // default dock side per tool window
}

// BoolPtr returns a pointer to v, used for optional boolean config fields.
func BoolPtr(v bool) *bool { return &v }

// SoftWrap reports whether soft wrapping is enabled. An unset Wrap defaults to
// false until the user enables it or answers the overflow prompt.
func (e Editor) SoftWrap() bool { return e.Wrap != nil && *e.Wrap }

// WrapConfigured reports whether [editor] wrap has been explicitly chosen.
func (e Editor) WrapConfigured() bool { return e.Wrap != nil }

// WordWrap reports whether soft wrapping breaks at word/separator boundaries.
// Unset WrapMode defaults to "word".
func (e Editor) WordWrap() bool { return e.WrapMode != "char" }

// SoftBreakIndent reports whether wrapped continuation rows repeat the logical
// line's leading indentation. Unset BreakIndent defaults to true in word-wrap
// mode and false in char-wrap mode.
func (e Editor) SoftBreakIndent() bool {
	if e.BreakIndent != nil {
		return *e.BreakIndent
	}
	return e.WordWrap()
}

// Tiles configures the default dock side ("left", "right", "top", "bottom")
// for each tool window kind. Unset fields fall back to IDEA-style defaults.
type Tiles struct {
	Project   string `toml:"project"`
	Structure string `toml:"structure"`
	Commit    string `toml:"commit"`
	Problems  string `toml:"problems"`
	Debug     string `toml:"debug"`
	Git       string `toml:"git"`
	Test      string `toml:"test"`
	DB        string `toml:"db"`
	Chat      string `toml:"chat"`
	Terminal  string `toml:"terminal"`
}

// DefaultTiles returns the IDEA-style default dock sides.
func DefaultTiles() Tiles {
	return Tiles{
		Project:   "left",
		Structure: "left",
		Commit:    "left",
		Problems:  "bottom",
		Debug:     "bottom",
		Git:       "bottom",
		Test:      "bottom",
		DB:        "bottom",
		Chat:      "right",
		Terminal:  "right",
	}
}

// Default is the configuration used when config.toml is missing.
func Default() Config {
	return Config{
		Editor: Editor{
			Keys:        "vim",
			TabWidth:    4,
			Mouse:       true,
			LineNumbers: true,
			ScrollOff:   3,
			InlayHints:  true,
			ToolStrip:   true,
			Tiles:       DefaultTiles(),
		},
		Agents: Agents{
			ClaudeIDE: false, Mode: "propose",
			ACP: ACPAgents{Permissions: ACPAsk, AutoApprove: DefaultACPAutoApprove()},
			RPC: RPCAgents{Permissions: ACPAsk},
		},
		Languages: DefaultLanguages(),
		Debuggers: DefaultDebuggers(),
		Remote:    Remote{SSH: "ssh", Ezh: "ezh"},
	}
}

// DefaultDebuggers are the built-in DAP adapters. Delve is the only adapter
// ezh knows how to launch out of the box; other languages are configured with
// [debuggers.<name>] (docs/ARCHITECTURE.md, section 8.1).
func DefaultDebuggers() map[string]Debugger {
	return map[string]Debugger{
		"go": {
			Extensions: []string{".go"},
			Command:    []string{"dlv", "dap"},
			Transport:  "tcp",
			Request:    "launch",
			Launch:     map[string]any{"mode": "debug", "program": "${fileDir}"},
		},
	}
}

// DefaultLanguages are the built-in LSP servers (docs/ARCHITECTURE.md,
// section 8). They are used when config.toml does not override the language;
// a missing executable only disables that language, it is not an error.
func DefaultLanguages() map[string]Language {
	return map[string]Language{
		"go": {
			Extensions: []string{".go"}, RootMarkers: []string{"go.mod", "go.work", ".git"},
			Command: []string{"gopls"}, LanguageID: "go",
		},
		"rust": {
			Extensions: []string{".rs"}, RootMarkers: []string{"Cargo.toml", "rust-toolchain.toml", ".git"},
			Command: []string{"rust-analyzer"}, LanguageID: "rust",
		},
		"python": {
			Extensions: []string{".py", ".pyi"}, RootMarkers: []string{"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", ".git"},
			Command: []string{"pyright-langserver", "--stdio"}, LanguageID: "python",
		},
		"javascript": {
			Extensions: []string{".js", ".mjs", ".cjs", ".jsx"}, RootMarkers: []string{"package.json", "jsconfig.json", ".git"},
			Command: []string{"typescript-language-server", "--stdio"}, LanguageID: "javascript",
		},
		"typescript": {
			Extensions: []string{".ts", ".mts", ".cts"}, RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
			Command: []string{"typescript-language-server", "--stdio"}, LanguageID: "typescript",
		},
		"tsx": {
			Extensions: []string{".tsx"}, RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
			Command: []string{"typescript-language-server", "--stdio"}, LanguageID: "typescriptreact",
		},
		"json": {
			Extensions: []string{".json", ".jsonc"}, RootMarkers: []string{"package.json", ".git"},
			Command: []string{"vscode-json-language-server", "--stdio"}, LanguageID: "json",
		},
		"c": {
			Extensions: []string{".c", ".h"}, RootMarkers: []string{"compile_commands.json", "CMakeLists.txt", ".git"},
			Command: []string{"clangd"}, LanguageID: "c",
		},
		"cpp": {
			Extensions: []string{".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx"}, RootMarkers: []string{"compile_commands.json", "CMakeLists.txt", ".git"},
			Command: []string{"clangd"}, LanguageID: "cpp",
		},
		"lua": {
			Extensions: []string{".lua"}, RootMarkers: []string{".luarc.json", ".git"},
			Command: []string{"lua-language-server"}, LanguageID: "lua",
		},
	}
}

// Load reads path over the defaults; a missing file is not an error.
func Load(path string) (Config, error) {
	c := Default()
	defaults := DefaultLanguages()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		var sm *toml.StrictMissingError
		if errors.As(err, &sm) {
			return c, fmt.Errorf("%s: %s", path, sm.String())
		}
		return c, fmt.Errorf("%s: %w", path, err)
	}
	c.mergeLanguages(defaults)
	c.mergeDebuggers(DefaultDebuggers())
	return c, c.validate(path)
}

// mergeLanguages fills missing fields of user-defined languages from the
// built-in defaults, so `[languages.go]` may override only the command.
func (c *Config) mergeLanguages(defaults map[string]Language) {
	if c.Languages == nil {
		c.Languages = make(map[string]Language, len(defaults))
	}
	for name, def := range defaults {
		lang, ok := c.Languages[name]
		if !ok {
			c.Languages[name] = def
			continue
		}
		if len(lang.Extensions) == 0 {
			lang.Extensions = def.Extensions
		}
		if len(lang.RootMarkers) == 0 {
			lang.RootMarkers = def.RootMarkers
		}
		if len(lang.Command) == 0 {
			lang.Command = def.Command
		}
		if lang.LanguageID == "" {
			lang.LanguageID = def.LanguageID
		}
		c.Languages[name] = lang
	}
	for name, lang := range c.Languages {
		if lang.LanguageID == "" {
			lang.LanguageID = name
			c.Languages[name] = lang
		}
	}
}

// mergeDebuggers fills missing fields of user-defined debuggers from the
// built-in defaults, so `[debuggers.go]` may override only the launch program.
func (c *Config) mergeDebuggers(defaults map[string]Debugger) {
	if c.Debuggers == nil {
		c.Debuggers = make(map[string]Debugger, len(defaults))
	}
	for name, def := range defaults {
		dbg, ok := c.Debuggers[name]
		if !ok {
			c.Debuggers[name] = def
			continue
		}
		if len(dbg.Extensions) == 0 {
			dbg.Extensions = def.Extensions
		}
		if len(dbg.Command) == 0 {
			dbg.Command = def.Command
		}
		if dbg.Transport == "" {
			dbg.Transport = def.Transport
		}
		if dbg.Request == "" {
			dbg.Request = def.Request
		}
		if len(dbg.Launch) == 0 {
			dbg.Launch = cloneMap(def.Launch)
		}
		if len(dbg.Attach) == 0 {
			dbg.Attach = cloneMap(def.Attach)
		}
		c.Debuggers[name] = dbg
	}
	for name, dbg := range c.Debuggers {
		if dbg.Transport == "" {
			dbg.Transport = "stdio"
		}
		if dbg.Request == "" {
			dbg.Request = "launch"
		}
		c.Debuggers[name] = dbg
	}
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (c Config) validate(path string) error {
	e := c.Editor
	switch {
	case e.Keys != "vim" && e.Keys != "select":
		return fmt.Errorf("%s: editor.keys = %q, want \"vim\" or \"select\"", path, e.Keys)
	case e.TabWidth < 1 || e.TabWidth > 16:
		return fmt.Errorf("%s: editor.tab_width = %d, want 1..16", path, e.TabWidth)
	case e.ScrollOff < 0:
		return fmt.Errorf("%s: editor.scroll_off = %d, want >= 0", path, e.ScrollOff)
	case e.WrapMode != "" && e.WrapMode != "word" && e.WrapMode != "char":
		return fmt.Errorf("%s: editor.wrap_mode = %q, want \"word\" or \"char\"", path, e.WrapMode)
	case e.MouseScroll != "" && e.MouseScroll != "cursor" && e.MouseScroll != "free":
		return fmt.Errorf("%s: editor.mouse_scroll = %q, want \"cursor\" or \"free\"", path, e.MouseScroll)
	}
	for _, entry := range []struct {
		name, side string
	}{
		{"project", e.Tiles.Project},
		{"structure", e.Tiles.Structure},
		{"commit", e.Tiles.Commit},
		{"problems", e.Tiles.Problems},
		{"debug", e.Tiles.Debug},
		{"git", e.Tiles.Git},
		{"test", e.Tiles.Test},
		{"db", e.Tiles.DB},
		{"chat", e.Tiles.Chat},
		{"terminal", e.Tiles.Terminal},
	} {
		if entry.side != "" && !validTileSide(entry.side) {
			return fmt.Errorf("%s: editor.tiles.%s = %q, want left, right, top or bottom", path, entry.name, entry.side)
		}
	}
	if len(c.Agents.Default) > 0 && c.Agents.Default[0] == "" {
		return fmt.Errorf("%s: agents.default command must not be empty", path)
	}
	if err := validatePolicy(path, "agents", Policy{
		Mode: c.Agents.Mode, Allow: c.Agents.Allow, Ask: c.Agents.Ask, Deny: c.Agents.Deny,
	}); err != nil {
		return err
	}
	for name, p := range c.Agents.Policies {
		if name == "" {
			return fmt.Errorf("%s: agents.policies: empty agent name", path)
		}
		if err := validatePolicy(path, "agents.policies."+name, p); err != nil {
			return err
		}
	}
	if err := validateACP(path, "agents.acp", c.Agents.ACP); err != nil {
		return err
	}
	if _, err := ParseRPCPermissions(c.Agents.RPC.Permissions); err != nil {
		return fmt.Errorf("%s: agents.rpc.permissions: %w", path, err)
	}
	if err := validateSpannerCG(path, "spannercg", c.SpannerCG); err != nil {
		return err
	}
	if err := validateMCP(path, "mcp", c.MCP, false); err != nil {
		return err
	}
	for name, lang := range c.Languages {
		if name == "" {
			return fmt.Errorf("%s: languages: empty language name", path)
		}
		for _, ext := range lang.Extensions {
			if len(ext) < 2 || ext[0] != '.' {
				return fmt.Errorf("%s: languages.%s.extensions: %q must start with a dot", path, name, ext)
			}
		}
		if len(lang.Command) > 0 && lang.Command[0] == "" {
			return fmt.Errorf("%s: languages.%s.command must not start with an empty argument", path, name)
		}
	}
	for _, source := range c.Plugins.Install {
		if strings.TrimSpace(source) == "" {
			return fmt.Errorf("%s: plugins.install: empty source", path)
		}
	}
	for name, database := range c.Databases {
		if name == "" {
			return fmt.Errorf("%s: databases: empty database name", path)
		}
		switch database.Driver {
		case "postgres", "mysql", "sqlite":
		default:
			return fmt.Errorf("%s: databases.%s.driver = %q, want postgres, mysql or sqlite", path, name, database.Driver)
		}
		if database.Driver == "sqlite" && strings.TrimSpace(database.Path) == "" {
			return fmt.Errorf("%s: databases.%s.path must not be empty for sqlite", path, name)
		}
		if database.Timeout != "" {
			d, err := time.ParseDuration(database.Timeout)
			if err != nil || d <= 0 {
				return fmt.Errorf("%s: databases.%s.timeout = %q, want a positive duration such as 30s", path, name, database.Timeout)
			}
		}
		if len(database.Command) > 0 && database.Command[0] == "" {
			return fmt.Errorf("%s: databases.%s.command must not start with an empty argument", path, name)
		}
	}
	for name, dbg := range c.Debuggers {
		if name == "" {
			return fmt.Errorf("%s: debuggers: empty debugger name", path)
		}
		for _, ext := range dbg.Extensions {
			if len(ext) < 2 || ext[0] != '.' {
				return fmt.Errorf("%s: debuggers.%s.extensions: %q must start with a dot", path, name, ext)
			}
		}
		if len(dbg.Command) > 0 && dbg.Command[0] == "" {
			return fmt.Errorf("%s: debuggers.%s.command must not start with an empty argument", path, name)
		}
		switch dbg.Transport {
		case "", "stdio", "tcp":
		default:
			return fmt.Errorf("%s: debuggers.%s.transport = %q, want \"stdio\" or \"tcp\"", path, name, dbg.Transport)
		}
		switch dbg.Request {
		case "", "launch", "attach":
		default:
			return fmt.Errorf("%s: debuggers.%s.request = %q, want \"launch\" or \"attach\"", path, name, dbg.Request)
		}
	}
	if strings.TrimSpace(c.Remote.SSH) == "" {
		return fmt.Errorf("%s: remote.ssh must not be empty", path)
	}
	if strings.TrimSpace(c.Remote.Ezh) == "" {
		return fmt.Errorf("%s: remote.ezh must not be empty", path)
	}
	for _, arg := range c.Remote.Args {
		if arg == "" {
			return fmt.Errorf("%s: remote.args: empty argument", path)
		}
	}
	return nil
}

func validateSpannerCG(path, key string, s SpannerCG) error {
	if len(s.Command) > 0 && strings.TrimSpace(s.Command[0]) == "" {
		return fmt.Errorf("%s: %s.command must not start with an empty argument", path, key)
	}
	for name := range s.Env {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("%s: %s.env: variable name must not be empty", path, key)
		}
	}
	return nil
}

func validateACP(path, key string, a ACPAgents) error {
	if _, err := ParseACPPermissions(a.Permissions); err != nil {
		return fmt.Errorf("%s: %s.permissions: %w", path, key, err)
	}
	for _, kind := range a.AutoApprove {
		if strings.TrimSpace(kind) == "" {
			return fmt.Errorf("%s: %s.auto_approve: empty tool kind", path, key)
		}
	}
	return nil
}

func validatePolicy(path, key string, p Policy) error {
	switch p.Mode {
	case "", "propose", "direct":
	default:
		return fmt.Errorf("%s: %s.mode = %q, want \"propose\" or \"direct\"", path, key, p.Mode)
	}
	for _, list := range []struct {
		name string
		vals []string
	}{{"allow", p.Allow}, {"ask", p.Ask}, {"deny", p.Deny}} {
		for _, v := range list.vals {
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("%s: %s.%s: empty method pattern", path, key, list.name)
			}
		}
	}
	return nil
}

// PolicyFor returns the configured policy for an agent identity. A policy
// named after the agent overrides the top-level [agents] fields; missing
// fields inherit. An unset mode means "propose".
func (a Agents) PolicyFor(name string) Policy {
	base := Policy{Mode: a.Mode, Allow: a.Allow, Ask: a.Ask, Deny: a.Deny}
	if p, ok := a.Policies[name]; ok {
		base = MergePolicy(base, p)
	}
	return normalizePolicy(base)
}

// PolicyForProject returns the effective policy when both config.toml and the
// project's .ezh.toml define one. Project fields win.
func (a Agents) PolicyForProject(name string, project ProjectAgents) Policy {
	p := a.PolicyFor(name)
	over := Policy{Mode: project.Mode, Allow: project.Allow, Ask: project.Ask, Deny: project.Deny}
	if named, ok := project.Policies[name]; ok {
		over = MergePolicy(over, named)
	}
	return normalizePolicy(MergePolicy(p, over))
}

// MergePolicy overlays non-zero fields of over on base.
func MergePolicy(base, over Policy) Policy {
	if over.Mode != "" {
		base.Mode = over.Mode
	}
	if over.Allow != nil {
		base.Allow = over.Allow
	}
	if over.Ask != nil {
		base.Ask = over.Ask
	}
	if over.Deny != nil {
		base.Deny = over.Deny
	}
	return base
}

func normalizePolicy(p Policy) Policy {
	if p.Mode == "" {
		p.Mode = "propose"
	}
	return p
}

// LoadProject reads the optional .ezh.toml in root. A missing file is not an
// error and returns an empty project.
func LoadProject(root string) (Project, error) {
	var p Project
	if root == "" {
		return p, nil
	}
	path := filepath.Join(root, ".ezh.toml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		var sm *toml.StrictMissingError
		if errors.As(err, &sm) {
			return p, fmt.Errorf("%s: %s", path, sm.String())
		}
		return p, fmt.Errorf("%s: %w", path, err)
	}
	if err := validatePolicy(path, "agents", Policy{
		Mode: p.Agents.Mode, Allow: p.Agents.Allow, Ask: p.Agents.Ask, Deny: p.Agents.Deny,
	}); err != nil {
		return p, err
	}
	for name, pol := range p.Agents.Policies {
		if name == "" {
			return p, fmt.Errorf("%s: agents.policies: empty agent name", path)
		}
		if err := validatePolicy(path, "agents.policies."+name, pol); err != nil {
			return p, err
		}
	}
	for name, task := range p.Tasks {
		if name == "" {
			return p, fmt.Errorf("%s: tasks: empty task name", path)
		}
		if len(task.Command) == 0 || task.Command[0] == "" {
			return p, fmt.Errorf("%s: tasks.%s.command must not be empty", path, name)
		}
	}
	if err := validateSpannerCG(path, "spannercg", p.SpannerCG); err != nil {
		return p, err
	}
	if err := validateMCP(path, "mcp", p.MCP, true); err != nil {
		return p, err
	}
	return p, nil
}

// LanguageForPath returns the configured language owning path. The longest
// matching extension wins, so .tsx is not mistaken for a generic .ts rule.
func (c Config) LanguageForPath(path string) (string, Language, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	bestName, bestLen := "", 0
	for name, lang := range c.Languages {
		for _, candidate := range lang.Extensions {
			if strings.EqualFold(candidate, ext) && len(candidate) > bestLen {
				bestName, bestLen = name, len(candidate)
			}
		}
	}
	if bestName == "" {
		return "", Language{}, false
	}
	return bestName, c.Languages[bestName], true
}

// DebuggerForPath returns the configured debug adapter owning path. The
// longest matching extension wins, like LanguageForPath.
func (c Config) DebuggerForPath(path string) (string, Debugger, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	bestName, bestLen := "", 0
	for name, dbg := range c.Debuggers {
		for _, candidate := range dbg.Extensions {
			if strings.EqualFold(candidate, ext) && len(candidate) > bestLen {
				bestName, bestLen = name, len(candidate)
			}
		}
	}
	if bestName == "" {
		return "", Debugger{}, false
	}
	return bestName, c.Debuggers[bestName], true
}

func validTileSide(side string) bool {
	switch side {
	case "left", "right", "top", "bottom":
		return true
	}
	return false
}

// SaveEditorWrap persists `[editor] wrap = true|false` in config.toml.
func SaveEditorWrap(path string, wrap bool) error {
	value := "false"
	if wrap {
		value = "true"
	}
	return saveEditorSetting(path, "wrap", value)
}

// SaveEditorMouseScroll persists `[editor] mouse_scroll = "cursor"|"free"`.
func SaveEditorMouseScroll(path, mode string) error {
	if mode != "cursor" && mode != "free" {
		return fmt.Errorf("unknown mouse scroll mode %q", mode)
	}
	return saveEditorSetting(path, "mouse_scroll", fmt.Sprintf("%q", mode))
}

// saveEditorSetting preserves existing sections and comments and writes
// atomically inside path's directory.
func saveEditorSetting(path, key, value string) error {
	if path == "" {
		return fmt.Errorf("empty config path")
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	updated := upsertEditorSettingTOML(string(data), key, key+" = "+value)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.WriteString(updated); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func upsertEditorSettingTOML(src, key, setting string) string {
	if strings.TrimSpace(src) == "" {
		return "[editor]\n" + setting + "\n"
	}
	newline := "\n"
	if strings.Contains(src, "\r\n") {
		newline = "\r\n"
	}
	hadTrailingNL := strings.HasSuffix(src, "\n")
	raw := strings.TrimSuffix(src, "\n")
	raw = strings.TrimSuffix(raw, "\r")
	lines := strings.Split(raw, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}

	inEditor := false
	editorStart := -1
	editorEnd := len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(stripTOMLComment(line))
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if inEditor {
				editorEnd = i
				break
			}
			if trimmed == "[editor]" {
				inEditor = true
				editorStart = i
			}
			continue
		}
		if inEditor && isTOMLKey(trimmed, key) {
			lines[i] = setting
			return joinTOMLLines(lines, newline, true)
		}
	}

	if editorStart >= 0 {
		// Insert before any trailing blank lines at the end of the [editor] section.
		insertAt := editorEnd
		for insertAt > editorStart+1 && strings.TrimSpace(lines[insertAt-1]) == "" {
			insertAt--
		}
		out := make([]string, 0, len(lines)+1)
		out = append(out, lines[:insertAt]...)
		out = append(out, setting)
		out = append(out, lines[insertAt:]...)
		return joinTOMLLines(out, newline, true)
	}

	out := append([]string(nil), lines...)
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
		out = append(out, "")
	}
	out = append(out, "[editor]", setting)
	_ = hadTrailingNL
	return joinTOMLLines(out, newline, true)
}

func joinTOMLLines(lines []string, newline string, trailing bool) string {
	res := strings.Join(lines, newline)
	if trailing {
		res += newline
	}
	return res
}

func stripTOMLComment(line string) string {
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '#':
			return line[:i]
		}
	}
	return line
}

func isTOMLKey(trimmed, key string) bool {
	if !strings.HasPrefix(trimmed, key) {
		return false
	}
	rest := strings.TrimSpace(trimmed[len(key):])
	return strings.HasPrefix(rest, "=")
}
