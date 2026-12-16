package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestIsChoicePermission(t *testing.T) {
	cases := []struct {
		name string
		opts []PermissionOption
		want bool
	}{
		{
			name: "empty",
			opts: nil,
			want: false,
		},
		{
			name: "standard allow and reject",
			opts: []PermissionOption{
				{OptionID: "a1", Name: "Allow", Kind: "allow_once"},
				{OptionID: "a2", Name: "Always", Kind: "allow_always"},
				{OptionID: "r1", Name: "Reject", Kind: "reject_once"},
			},
			want: false,
		},
		{
			name: "multiple allow_once choices",
			opts: []PermissionOption{
				{OptionID: "sqlite", Name: "SQLite", Kind: "allow_once"},
				{OptionID: "postgres", Name: "Postgres", Kind: "allow_once"},
				{OptionID: "cancel", Name: "Cancel", Kind: "reject_once"},
			},
			want: true,
		},
		{
			name: "custom option kind",
			opts: []PermissionOption{
				{OptionID: "opt1", Name: "Option 1", Kind: "choice"},
				{OptionID: "opt2", Name: "Option 2", Kind: "choice"},
			},
			want: true,
		},
		{
			name: "empty option kind",
			opts: []PermissionOption{
				{OptionID: "opt1", Name: "Option 1"},
			},
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := IsChoicePermission(PermissionRequest{Options: tc.opts})
			if got != tc.want {
				t.Fatalf("IsChoicePermission = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestElicitationSchemaOrderAndTypes(t *testing.T) {
	raw := `{
		"type": "object",
		"properties": {
			"z_scope": {
				"type": "string",
				"title": "Scope",
				"oneOf": [
					{"const": "mem", "title": "In memory", "description": "Reset on exit"},
					{"const": "disk", "title": "On disk"}
				],
				"default": "mem"
			},
			"a_features": {
				"type": "array",
				"title": "Features",
				"minItems": 1,
				"maxItems": 2,
				"items": {
					"type": "string",
					"anyOf": [
						{"const": "lint", "title": "Linter"},
						{"const": "test", "title": "Tests"}
					]
				}
			},
			"m_legacy": {
				"type": "string",
				"enum": ["sm", "lg"],
				"enumNames": ["Small", "Large"]
			},
			"b_confirm": {
				"type": "boolean",
				"default": true
			},
			"c_retries": {
				"type": ["integer", "null"],
				"default": 3
			}
		},
		"required": ["z_scope", "a_features"]
	}`
	var schema ElicitationSchema
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		t.Fatal(err)
	}
	if len(schema.Properties) != 5 {
		t.Fatalf("properties len = %d, want 5", len(schema.Properties))
	}
	wantOrder := []string{"z_scope", "a_features", "m_legacy", "b_confirm", "c_retries"}
	for i, name := range wantOrder {
		if schema.Properties[i].Name != name {
			t.Fatalf("property[%d].Name = %q, want %q", i, schema.Properties[i].Name, name)
		}
	}
	p0 := schema.Properties[0]
	if !p0.Required || len(p0.Options) != 2 || p0.Options[0].Value != "mem" || p0.Options[0].Title != "In memory" || p0.Options[0].Description != "Reset on exit" {
		t.Fatalf("p0 = %+v", p0)
	}
	p1 := schema.Properties[1]
	if !p1.Multi || !p1.Required || !p1.HasMinItems || p1.MinItems != 1 || !p1.HasMaxItems || p1.MaxItems != 2 || len(p1.Options) != 2 {
		t.Fatalf("p1 = %+v", p1)
	}
	p2 := schema.Properties[2]
	if len(p2.Options) != 2 || p2.Options[1].Value != "lg" || p2.Options[1].Title != "Large" {
		t.Fatalf("p2 = %+v", p2)
	}
	if schema.Properties[3].Type != "boolean" || schema.Properties[4].Type != "integer" {
		t.Fatalf("types = %q, %q", schema.Properties[3].Type, schema.Properties[4].Type)
	}
}

// TestACPElicitationHelperProcess speaks the agent side of ACP elicitation tests.
func TestACPElicitationHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_ACP_ELICIT_HELPER") != "1" {
		return
	}
	enc := json.NewEncoder(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 64<<10), 8<<20)
	var promptID json.RawMessage
	var gotCaps bool
	for in.Scan() {
		var m testMessage
		if json.Unmarshal(in.Bytes(), &m) != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			var p struct {
				ClientCapabilities struct {
					Elicitation *struct {
						Form map[string]any `json:"form"`
					} `json:"elicitation"`
				} `json:"clientCapabilities"`
			}
			_ = json.Unmarshal(m.Params, &p)
			gotCaps = p.ClientCapabilities.Elicitation != nil && p.ClientCapabilities.Elicitation.Form != nil
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]string{"name": "elicit-agent", "version": "1.0"},
				},
			})
		case "session/new":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": m.ID,
				"result": map[string]any{"sessionId": "s1"},
			})
		case "session/prompt":
			promptID = append(json.RawMessage(nil), m.ID...)
			if !gotCaps {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "id": promptID,
					"error": map[string]any{"code": -32001, "message": "missing elicitation.form capability"},
				})
				continue
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": 200,
				"method": "elicitation/create",
				"params": map[string]any{
					"sessionId": "s1",
					"mode":      "form",
					"message":   "Pick database",
					"requestedSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"db": map[string]any{
								"type":  "string",
								"title": "Database",
								"oneOf": []map[string]string{
									{"const": "sqlite", "title": "SQLite"},
									{"const": "postgres", "title": "Postgres"},
								},
							},
						},
						"required": []string{"db"},
					},
				},
			})
		case "":
			if string(m.ID) == "200" {
				var res ElicitationResult
				_ = json.Unmarshal(m.Result, &res)
				// Also verify url mode is rejected with JSON-RPC -32602.
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "id": 201,
					"method": "elicitation/create",
					"params": map[string]any{
						"sessionId": "s1",
						"mode":      "url",
						"message":   "Open browser",
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "method": "session/update",
					"params": map[string]any{
						"sessionId": "s1",
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"messageId":     "m1",
							"content":       map[string]string{"type": "text", "text": res.Action + ":" + formatScalar(res.Content["db"])},
						},
					},
				})
			} else if string(m.ID) == "201" {
				var rpcErr Error
				_ = json.Unmarshal(m.Error, &rpcErr)
				stop := "end_turn"
				if rpcErr.Code != -32602 {
					stop = "bad_url_error"
				}
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "id": promptID,
					"result": map[string]any{"stopReason": stop},
				})
			}
		}
	}
}

func TestElicitationRoundTrip(t *testing.T) {
	var updates []SessionUpdate
	var gotReq ElicitationRequest
	s, err := Start(Options{
		Command: []string{os.Args[0], "-test.run=TestACPElicitationHelperProcess"},
		Env:     []string{"GO_WANT_ACP_ELICIT_HELPER=1"},
		OnUpdate: func(u SessionUpdate) {
			updates = append(updates, u)
		},
		OnElicitation: func(req ElicitationRequest) ElicitationResult {
			gotReq = req
			return ElicitationResult{
				Action:  "accept",
				Content: map[string]any{"db": "postgres"},
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.Initialize(ctx, Implementation{Name: "ezh", Version: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NewSession(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	stop, err := s.Prompt(ctx, "ask me")
	if err != nil {
		t.Fatal(err)
	}
	if stop != "end_turn" {
		t.Fatalf("stop = %q, want end_turn", stop)
	}
	if gotReq.Message != "Pick database" || gotReq.RequestedSchema == nil || len(gotReq.RequestedSchema.Properties) != 1 {
		t.Fatalf("elicitation req = %+v", gotReq)
	}
	if len(updates) == 0 || updates[0].Content == nil || updates[0].Content.Text != "accept:postgres" {
		t.Fatalf("updates = %+v", updates)
	}
}
