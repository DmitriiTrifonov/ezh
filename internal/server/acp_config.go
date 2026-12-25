package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/acp"
	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
)

func parseConfigCommand(text string) (kind, arg string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	name := trimmed[1:]
	if idx := strings.IndexAny(name, " \t\n"); idx >= 0 {
		arg = strings.TrimSpace(name[idx+1:])
		name = name[:idx]
	}
	switch strings.ToLower(name) {
	case "model":
		return "model", arg, true
	case "effort", "thinking":
		return "effort", arg, true
	}
	return "", "", false
}

func (a *acpAgent) setSessionMetaLocked(sess acp.SessionInfo) {
	if len(sess.ConfigOptions) > 0 {
		a.configOptions = append(a.configOptions[:0], sess.ConfigOptions...)
	} else {
		a.configOptions = nil
	}
	if sess.Models != nil {
		cp := *sess.Models
		cp.AvailableModels = append([]acp.ModelInfo(nil), sess.Models.AvailableModels...)
		a.models = &cp
	} else {
		a.models = nil
	}
}

func (a *acpAgent) findConfigOptionLocked(kind string) (acp.ConfigOption, bool) {
	switch kind {
	case "model":
		for _, o := range a.configOptions {
			if strings.EqualFold(o.Category, "model") {
				return o, true
			}
		}
		for _, o := range a.configOptions {
			if strings.EqualFold(o.ID, "model") {
				return o, true
			}
		}
	case "effort":
		for _, o := range a.configOptions {
			if strings.EqualFold(o.Category, "thought_level") {
				return o, true
			}
		}
		for _, o := range a.configOptions {
			switch strings.ToLower(o.ID) {
			case "thought_level", "reasoning_effort", "effort", "thinking_level":
				return o, true
			}
		}
	}
	return acp.ConfigOption{}, false
}

func configValueLabel(opts []acp.ConfigOptionValue, value string) string {
	for _, o := range opts {
		if o.Value == value && strings.TrimSpace(o.Name) != "" {
			return strings.TrimSpace(o.Name)
		}
	}
	return value
}

func (a *acpAgent) currentModelEffortLocked() (modelLabel, effortLabel string) {
	if opt, ok := a.findConfigOptionLocked("model"); ok && opt.CurrentValue != "" {
		modelLabel = configValueLabel(opt.Options, opt.CurrentValue)
	} else if a.models != nil && a.models.CurrentModelID != "" {
		modelLabel = a.models.CurrentModelID
		for _, m := range a.models.AvailableModels {
			if m.ModelID == a.models.CurrentModelID && strings.TrimSpace(m.Name) != "" {
				modelLabel = strings.TrimSpace(m.Name)
				break
			}
		}
	}
	if opt, ok := a.findConfigOptionLocked("effort"); ok && opt.CurrentValue != "" {
		effortLabel = configValueLabel(opt.Options, opt.CurrentValue)
	}
	return modelLabel, effortLabel
}

func formatModelEffortBanner(modelLabel, effortLabel string) string {
	switch {
	case modelLabel != "" && effortLabel != "":
		return "model: " + modelLabel + " · effort: " + effortLabel
	case modelLabel != "":
		return "model: " + modelLabel
	case effortLabel != "":
		return "effort: " + effortLabel
	default:
		return ""
	}
}

func legacyModelOptions(m *acp.SessionModels) (current string, opts []acp.ConfigOptionValue) {
	if m == nil {
		return "", nil
	}
	opts = make([]acp.ConfigOptionValue, 0, len(m.AvailableModels))
	for _, item := range m.AvailableModels {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = item.ModelID
		}
		opts = append(opts, acp.ConfigOptionValue{
			Value:       item.ModelID,
			Name:        name,
			Description: item.Description,
		})
	}
	return m.CurrentModelID, opts
}

func matchConfigOptionValue(options []acp.ConfigOptionValue, query string) ([]acp.ConfigOptionValue, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return options, false
	}
	for _, o := range options {
		if strings.ToLower(o.Value) == q || strings.ToLower(strings.TrimSpace(o.Name)) == q {
			return []acp.ConfigOptionValue{o}, true
		}
	}
	var matches []acp.ConfigOptionValue
	for _, o := range options {
		if strings.Contains(strings.ToLower(o.Value), q) || strings.Contains(strings.ToLower(o.Name), q) {
			matches = append(matches, o)
		}
	}
	return matches, len(matches) == 1
}

func (a *acpAgent) handleConfigCommand(text string) {
	kind, arg, ok := parseConfigCommand(text)
	if !ok {
		return
	}
	// Serialize with other config commands: they run in separate
	// goroutines and the busy check below would drop a command sent
	// while the previous one still renders its result line.
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()

	a.mu.Lock()
	if a.busy || a.closed {
		a.mu.Unlock()
		return
	}
	var (
		configID string
		useModel bool
		current  string
		options  []acp.ConfigOptionValue
	)
	if opt, found := a.findConfigOptionLocked(kind); found {
		configID = opt.ID
		current = opt.CurrentValue
		options = append([]acp.ConfigOptionValue(nil), opt.Options...)
	} else if kind == "model" && a.models != nil && len(a.models.AvailableModels) > 0 {
		useModel = true
		current, options = legacyModelOptions(a.models)
	}
	if len(options) == 0 {
		a.mu.Unlock()
		a.resetMessage()
		if kind == "effort" {
			a.line("effort: not supported by this agent or model")
		} else {
			a.line("model: not supported by this agent")
		}
		return
	}

	var chosen string
	candidates := options
	if arg != "" {
		matched, exact := matchConfigOptionValue(options, arg)
		if len(matched) == 0 {
			a.mu.Unlock()
			names := make([]string, 0, len(options))
			for _, o := range options {
				names = append(names, o.Value)
			}
			a.resetMessage()
			a.line(fmt.Sprintf("%s: unknown %q (available: %s)", kind, arg, strings.Join(names, ", ")))
			return
		}
		if exact {
			chosen = matched[0].Value
		} else {
			candidates = matched
		}
	}

	a.busy = true
	a.usage.activeTask = "updating " + kind
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		closed := a.closed
		a.busy = false
		a.usage.activeTask = ""
		a.mu.Unlock()
		if !closed {
			a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, false, "") })
			a.s.invalidateClients()
		}
	}()

	a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, true, "updating "+kind) })
	a.s.invalidateClients()

	if chosen == "" {
		qOpts := make([]core.QuestionOption, len(candidates))
		for i, o := range candidates {
			label := strings.TrimSpace(o.Name)
			if label == "" {
				label = o.Value
			}
			desc := strings.TrimSpace(o.Description)
			if o.Value != "" && !strings.EqualFold(o.Value, label) {
				if desc != "" {
					desc = o.Value + " — " + desc
				} else {
					desc = o.Value
				}
			}
			qOpts[i] = core.QuestionOption{
				Value:       o.Value,
				Label:       label,
				Description: desc,
			}
		}
		title := "Select model"
		if kind == "effort" {
			title = "Select reasoning effort"
		}
		if arg != "" {
			title += fmt.Sprintf(" matching %q", arg)
		}
		fields := []core.QuestionField{{
			Key:      kind,
			Kind:     core.QuestionSingle,
			Required: true,
			Default:  current,
			Options:  qOpts,
		}}
		res, err := a.s.askQuestionCore(a.s.ctx, a.id, "acp."+kind, title, nil, fields)
		if err != nil || res.Cancelled || res.Declined || res.Answer == "" {
			return
		}
		chosen = res.Answer
	}

	parentCtx := a.s.ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()

	var rpcErr error
	if useModel {
		rpcErr = a.cli.SetModel(ctx, chosen)
		if rpcErr == nil {
			a.mu.Lock()
			if a.models != nil {
				a.models.CurrentModelID = chosen
			}
			a.mu.Unlock()
		}
	} else {
		var updated []acp.ConfigOption
		updated, rpcErr = a.cli.SetConfigOption(ctx, configID, chosen)
		if rpcErr == nil {
			a.mu.Lock()
			if len(updated) > 0 {
				a.configOptions = append(a.configOptions[:0], updated...)
			} else {
				for i := range a.configOptions {
					if a.configOptions[i].ID == configID {
						a.configOptions[i].CurrentValue = chosen
						break
					}
				}
			}
			a.mu.Unlock()
		}
	}

	a.mu.Lock()
	closed := a.closed
	modelLabel, effortLabel := a.currentModelEffortLocked()
	a.mu.Unlock()
	if closed {
		return
	}

	// Clear busy before writing the result line: the frame showing
	// the line can reach the client before the deferred reset runs,
	// and the core drops config commands submitted while busy.
	a.mu.Lock()
	a.busy = false
	a.usage.activeTask = ""
	a.mu.Unlock()
	a.s.run(func(c *core.Core) { c.SetChatBusy(a.id, false, "") })
	a.s.invalidateClients()

	a.resetMessage()
	if rpcErr != nil {
		a.line(fmt.Sprintf("error: %s: %v", kind, rpcErr))
		a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp." + kind, Detail: chosen, Result: "error"})
		return
	}

	if kind == "model" {
		if line := formatModelEffortBanner(modelLabel, effortLabel); line != "" {
			a.line(line)
		} else {
			a.line("model: " + chosen)
		}
	} else {
		if effortLabel != "" {
			a.line("effort: " + effortLabel)
		} else {
			a.line("effort: " + chosen)
		}
	}
	a.s.journal.Append(agent.Entry{Agent: a.id, Method: "acp." + kind, Detail: chosen, Result: "ok"})
}
