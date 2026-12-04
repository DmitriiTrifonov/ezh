package dap

import "context"

// Launch sends a launch or attach request without waiting. Some adapters do
// not answer it until configurationDone, so the caller keeps the response
// channel and checks it after the initialized event.
func (c *Client) Launch(command string, args map[string]any) (<-chan Response, error) {
	if command != "launch" && command != "attach" {
		command = "launch"
	}
	return c.Go(command, args)
}

// WaitResponse waits for a response previously returned by Launch.
func (c *Client) WaitResponse(ctx context.Context, command string, ch <-chan Response) error {
	return c.wait(ctx, command, ch, nil)
}

// ConfigurationDone tells the adapter that breakpoints are set.
func (c *Client) ConfigurationDone(ctx context.Context) error {
	return c.Request(ctx, "configurationDone", struct{}{}, nil)
}

// SetBreakpoints replaces the breakpoints of one source file.
func (c *Client) SetBreakpoints(ctx context.Context, path string, lines []int) ([]Breakpoint, error) {
	points := make([]map[string]any, len(lines))
	for i, line := range lines {
		points[i] = map[string]any{"line": line}
	}
	var body struct {
		Breakpoints []Breakpoint `json:"breakpoints"`
	}
	err := c.Request(ctx, "setBreakpoints", map[string]any{
		"source":      map[string]any{"path": path},
		"breakpoints": points,
		"lines":       lines,
	}, &body)
	return body.Breakpoints, err
}

// Threads lists the adapter's threads.
func (c *Client) Threads(ctx context.Context) ([]Thread, error) {
	var body struct {
		Threads []Thread `json:"threads"`
	}
	err := c.Request(ctx, "threads", struct{}{}, &body)
	return body.Threads, err
}

// StackTrace lists frames of one thread. Start and levels are zero for the
// beginning and the adapter's default page size.
func (c *Client) StackTrace(ctx context.Context, threadID int) ([]StackFrame, error) {
	var body struct {
		StackFrames []StackFrame `json:"stackFrames"`
	}
	err := c.Request(ctx, "stackTrace", map[string]any{"threadId": threadID}, &body)
	return body.StackFrames, err
}

// Scopes lists the variable scopes of one frame.
func (c *Client) Scopes(ctx context.Context, frameID int) ([]Scope, error) {
	var body struct {
		Scopes []Scope `json:"scopes"`
	}
	err := c.Request(ctx, "scopes", map[string]any{"frameId": frameID}, &body)
	return body.Scopes, err
}

// Variables lists the children of a scope or of a structured variable.
func (c *Client) Variables(ctx context.Context, reference int) ([]Variable, error) {
	var body struct {
		Variables []Variable `json:"variables"`
	}
	err := c.Request(ctx, "variables", map[string]any{"variablesReference": reference}, &body)
	return body.Variables, err
}

// Continue resumes one thread.
func (c *Client) Continue(ctx context.Context, threadID int) error {
	args := map[string]any{}
	if threadID != 0 {
		args["threadId"] = threadID
	}
	return c.Request(ctx, "continue", args, nil)
}

// Next steps over one source line.
func (c *Client) Next(ctx context.Context, threadID int) error {
	return c.Request(ctx, "next", map[string]any{"threadId": threadID}, nil)
}

// StepIn steps into a call.
func (c *Client) StepIn(ctx context.Context, threadID int) error {
	return c.Request(ctx, "stepIn", map[string]any{"threadId": threadID}, nil)
}

// StepOut finishes the current function.
func (c *Client) StepOut(ctx context.Context, threadID int) error {
	return c.Request(ctx, "stepOut", map[string]any{"threadId": threadID}, nil)
}

// Pause stops a running program.
func (c *Client) Pause(ctx context.Context, threadID int) error {
	args := map[string]any{}
	if threadID != 0 {
		args["threadId"] = threadID
	}
	return c.Request(ctx, "pause", args, nil)
}

// Evaluate evaluates an expression, optionally in a stack frame.
func (c *Client) Evaluate(ctx context.Context, expression string, frameID int) (Variable, error) {
	args := map[string]any{"expression": expression, "context": "repl"}
	if frameID != 0 {
		args["frameId"] = frameID
	}
	var body struct {
		Result             string `json:"result"`
		Type               string `json:"type,omitempty"`
		VariablesReference int    `json:"variablesReference"`
	}
	if err := c.Request(ctx, "evaluate", args, &body); err != nil {
		return Variable{}, err
	}
	return Variable{Value: body.Result, Type: body.Type, VariablesReference: body.VariablesReference}, nil
}

// Disconnect ends the debug session. terminate asks the adapter to stop the
// debuggee as well.
func (c *Client) Disconnect(ctx context.Context, terminate bool) error {
	return c.Request(ctx, "disconnect", map[string]any{
		"terminateDebuggee": terminate,
	}, nil)
}
