package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/DmitriiTrifonov/ezh/internal/config"
	"github.com/DmitriiTrifonov/ezh/internal/plugin"
)

// pluginStdin is the prompt source; tests replace it.
var pluginStdin io.Reader = os.Stdin

func pluginCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		pluginUsage(stderr)
		return 2
	}
	p, err := config.Resolve(config.OSEnv)
	if err != nil {
		fmt.Fprintln(stderr, "ezh plugin:", err)
		return 1
	}
	switch sub := args[0]; sub {
	case "add":
		return pluginAdd(p, args[1:], stdout, stderr)
	case "list", "ls":
		return pluginList(p, args[1:], stdout, stderr)
	case "rm", "remove":
		return pluginRemove(p, args[1:], stdout, stderr)
	case "update", "upgrade":
		return pluginUpdate(p, args[1:], stdout, stderr)
	case "sync":
		return pluginSync(p, args[1:], stdout, stderr)
	case "help", "-h", "--help":
		pluginUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "ezh plugin: unknown command %q\n", sub)
		pluginUsage(stderr)
		return 2
	}
}

func pluginUsage(w io.Writer) {
	fmt.Fprint(w, `usage:
  ezh plugin add [--yes] <source>       install and pin a plugin
  ezh plugin list                       list installed plugins
  ezh plugin rm [--yes] <name>          remove a plugin and its data
  ezh plugin update [--yes] [name]      update one or every plugin
  ezh plugin sync [--yes]               match [plugins] install in config.toml

Sources look like github.com/user/repo@v1.2.0, https://host/repo.git@<sha>
or a local path. Without a ref the latest tag is used. Everything is kept
under $EZH_HOME/plugins with exact commits in $EZH_HOME/config/plugins.lock.
`)
}

func parsePluginFlags(name string, args []string, stderr io.Writer) (yes bool, rest []string, ok bool) {
	fs := flag.NewFlagSet("plugin "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&yes, "yes", false, "approve requested capabilities without asking")
	fs.BoolVar(&yes, "y", false, "approve requested capabilities without asking")
	if err := fs.Parse(args); err != nil {
		return false, nil, false
	}
	return yes, fs.Args(), true
}

func pluginAdd(p config.Paths, args []string, stdout, stderr io.Writer) int {
	yes, rest, ok := parsePluginFlags("add", args, stderr)
	if !ok {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: ezh plugin add [--yes] <source>")
		return 2
	}
	source := rest[0]
	approve := func(m plugin.Manifest) bool {
		return confirmPlugin(stdout, pluginStdin, m, "install", yes)
	}
	entry, err := plugin.Add(p, source, plugin.AddOptions{Approve: approve})
	if err != nil {
		fmt.Fprintln(stderr, "ezh plugin add:", err)
		return 1
	}
	fmt.Fprintf(stdout, "installed %s %s at %s\n", entry.Name, entry.Version, shortCommit(entry.Commit))
	fmt.Fprintf(stdout, "  source %s\n  lock   %s\n", entry.Source, plugin.LockPath(p))
	return 0
}

func pluginList(p config.Paths, args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: ezh plugin list")
		return 2
	}
	installed, errs := plugin.List(p)
	for _, err := range errs {
		fmt.Fprintln(stderr, "ezh plugin list:", err)
	}
	if len(installed) == 0 {
		fmt.Fprintln(stdout, "no plugins installed")
		if len(errs) > 0 {
			return 1
		}
		return 0
	}
	lock, _ := plugin.ReadLock(p)
	commits := make(map[string]plugin.LockedPlugin, len(lock.Plugins))
	for _, entry := range lock.Plugins {
		commits[entry.Name] = entry
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tVERSION\tKIND\tCOMMIT\tCAPABILITIES")
	for _, inst := range installed {
		m := inst.Manifest
		commit := "-"
		if entry, ok := commits[m.Name]; ok {
			commit = shortCommit(entry.Commit)
		}
		caps := append([]string(nil), m.Capabilities...)
		sort.Strings(caps)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", m.Name, valueOrDash(m.Version), m.Kind, commit, valueOrDash(strings.Join(caps, ",")))
	}
	_ = tw.Flush()
	if len(errs) > 0 {
		return 1
	}
	return 0
}

func pluginRemove(p config.Paths, args []string, stdout, stderr io.Writer) int {
	yes, rest, ok := parsePluginFlags("rm", args, stderr)
	if !ok {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: ezh plugin rm [--yes] <name>")
		return 2
	}
	name := rest[0]
	if !yes {
		fmt.Fprintf(stdout, "remove plugin %s and %s? [y/N] ", name, p.PluginData(name))
		if !readYes(pluginStdin) {
			fmt.Fprintln(stdout, "cancelled")
			return 1
		}
	}
	if err := plugin.Remove(p, name); err != nil {
		fmt.Fprintln(stderr, "ezh plugin rm:", err)
		return 1
	}
	fmt.Fprintf(stdout, "removed %s\n", name)
	return 0
}

func pluginUpdate(p config.Paths, args []string, stdout, stderr io.Writer) int {
	yes, rest, ok := parsePluginFlags("update", args, stderr)
	if !ok {
		return 2
	}
	if len(rest) > 1 {
		fmt.Fprintln(stderr, "usage: ezh plugin update [--yes] [name]")
		return 2
	}
	name := ""
	if len(rest) == 1 {
		name = rest[0]
	}
	approve := func(m plugin.Manifest) bool {
		return confirmPlugin(stdout, pluginStdin, m, "update", yes)
	}
	updated, err := plugin.Update(p, name, plugin.AddOptions{Approve: approve, Report: stdout})
	if err != nil {
		fmt.Fprintln(stderr, "ezh plugin update:", err)
		return 1
	}
	if len(updated) == 0 {
		fmt.Fprintln(stdout, "plugins are up to date")
		return 0
	}
	for _, entry := range updated {
		fmt.Fprintf(stdout, "updated %s to %s\n", entry.Name, shortCommit(entry.Commit))
	}
	return 0
}

func pluginSync(p config.Paths, args []string, stdout, stderr io.Writer) int {
	yes, rest, ok := parsePluginFlags("sync", args, stderr)
	if !ok {
		return 2
	}
	if len(rest) != 0 {
		fmt.Fprintln(stderr, "usage: ezh plugin sync [--yes]")
		return 2
	}
	cfg, err := config.Load(p.ConfigFile())
	if err != nil {
		fmt.Fprintln(stderr, "ezh plugin sync:", err)
		return 1
	}
	approve := func(m plugin.Manifest) bool {
		return confirmPlugin(stdout, pluginStdin, m, "install", yes)
	}
	if err := plugin.Sync(p, cfg.Plugins.Install, plugin.AddOptions{Approve: approve, Report: stdout}); err != nil {
		fmt.Fprintln(stderr, "ezh plugin sync:", err)
		return 1
	}
	fmt.Fprintf(stdout, "plugins match %s (%d configured)\n", p.ConfigFile(), len(cfg.Plugins.Install))
	return 0
}

func confirmPlugin(w io.Writer, stdin io.Reader, m plugin.Manifest, verb string, yes bool) bool {
	fmt.Fprintf(w, "%s %s %s (%s plugin, API %s)\n", verb, m.Name, valueOrDash(m.Version), m.Kind, m.API)
	if len(m.Capabilities) == 0 {
		fmt.Fprintln(w, "  capabilities: none")
		return true
	}
	caps := append([]string(nil), m.Capabilities...)
	sort.Strings(caps)
	fmt.Fprintln(w, "  capabilities:", strings.Join(caps, ", "))
	if yes {
		return true
	}
	fmt.Fprintf(w, "%s? [y/N] ", verb)
	return readYes(stdin)
}

func readYes(stdin io.Reader) bool {
	if stdin == nil {
		return false
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "д", "да":
		return true
	}
	return false
}

func valueOrDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func shortCommit(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
