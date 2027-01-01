package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/proto"
)

func TestParseAndFormatAgyQuota(t *testing.T) {
	loc := time.FixedZone("MSK", 3*3600)
	now := time.Date(2026, 12, 21, 10, 11, 0, 0, loc)

	raw := `warning: something on stdout
{"status":"SUCCESS","response":"fallback","command":{"name":"usage","data":{"groups":[
  {"name":"Gemini Models","buckets":[
    {"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.0409356,"reset_time":"2026-12-21T08:13:19Z"},
    {"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.9871362,"reset_time":"2026-12-21T12:08:10Z"}
  ]},
  {"name":"Claude and GPT models","buckets":[
    {"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0,"reset_time":"2026-12-24T08:11:00Z"},
    {"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1}
  ]}
]}}}`

	q, err := parseAgyUsageJSON([]byte(raw))
	if err != nil {
		t.Fatalf("parseAgyUsageJSON error: %v", err)
	}
	var b strings.Builder
	formatAgyQuota(&b, q, nil, now)
	got := b.String()

	wants := []string{
		"quota:",
		"Gemini Models:",
		"weekly:   4% [█░░░░░░░░░░░░░░░] resets 11:13 (in 1h02m)",
		"5h:      99% [████████████████] resets 15:08 (in 4h57m)",
		"Claude and GPT models:",
		"weekly:   0% [░░░░░░░░░░░░░░░░] resets Dec 24 11:11 (in 3d01h)",
		"5h:     100% [████████████████]",
	}
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Fatalf("formatted quota missing %q:\n%s", want, got)
		}
	}
}

func TestParseAndFormatAgyQuotaSummaryFallbackAndErrors(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	t.Run("summary_fallback", func(t *testing.T) {
		raw := `{"status":"SUCCESS","response":"Gemini Teams Quota\nActive seat"}`
		q, err := parseAgyUsageJSON([]byte(raw))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var b strings.Builder
		formatAgyQuota(&b, q, nil, now)
		got := b.String()
		if !strings.Contains(got, "Gemini Teams Quota") || !strings.Contains(got, "Active seat") {
			t.Fatalf("missing fallback summary:\n%s", got)
		}
	})

	t.Run("status_error", func(t *testing.T) {
		raw := `{"status":"ERROR","error":"not signed in"}`
		if _, err := parseAgyUsageJSON([]byte(raw)); err == nil || !strings.Contains(err.Error(), "not signed in") {
			t.Fatalf("got err=%v, want 'not signed in'", err)
		}
	})

	t.Run("format_error", func(t *testing.T) {
		var b strings.Builder
		formatAgyQuota(&b, nil, context.DeadlineExceeded, now)
		if !strings.Contains(b.String(), "quota: unavailable (context deadline exceeded)") {
			t.Fatalf("unexpected error format: %q", b.String())
		}
	})
}

func TestRunAgyUsageSubprocess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture requires POSIX shell")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := `#!/bin/sh
if [ "$1" = "usage" ] && [ "$2" = "--json" ]; then
  echo "spinner noise" >&2
  printf '%s\n' '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"weekly","remaining_fraction":0.75}]}]}}}'
  exit 0
fi
echo "bad args: $*" >&2
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	q, err := fetchAgyQuota(context.Background(), bin, dir)
	if err != nil {
		t.Fatalf("fetchAgyQuota error: %v", err)
	}
	if len(q.Groups) != 1 || len(q.Groups[0].Buckets) != 1 || q.Groups[0].Buckets[0].RemainingFraction == nil || *q.Groups[0].Buckets[0].RemainingFraction != 0.75 {
		t.Fatalf("unexpected quota: %+v", q)
	}

	failBin := filepath.Join(dir, "agy-fail")
	failScript := "#!/bin/sh\necho 'auth expired' >&2\nexit 1\n"
	if err := os.WriteFile(failBin, []byte(failScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchAgyQuota(context.Background(), failBin, dir); err == nil || !strings.Contains(err.Error(), "auth expired") {
		t.Fatalf("expected stderr error, got %v", err)
	}
}

func TestACPUsageShowsAgyQuotaNonBlocking(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture requires POSIX shell")
	}
	t.Setenv("GO_WANT_SERVER_ACP", "1")
	t.Setenv("EZH_TEST_ACP_COMMANDS", "compact")

	// Wrapper named "agy" routes `agy acp` to the Go ACP test helper and
	// `agy usage --json` to a deterministic quota payload.
	binDir := t.TempDir()
	agyBin := filepath.Join(binDir, "agy")
	wrapper := "#!/bin/sh\n" +
		"if [ \"$1\" = \"usage\" ] && [ \"$2\" = \"--json\" ]; then\n" +
		"  printf '%s\\n' '{\"status\":\"SUCCESS\",\"command\":{\"name\":\"usage\",\"data\":{\"groups\":[{\"name\":\"Gemini Models\",\"buckets\":[{\"window\":\"weekly\",\"remaining_fraction\":0.42},{\"window\":\"5h\",\"remaining_fraction\":0.88}]}]}}}'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exec \"" + os.Args[0] + "\" -test.run=TestACPServerHelperProcess\n"
	if err := os.WriteFile(agyBin, []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}

	opt, s, _, cleanup := newTestSession(t, "package main\n")
	defer cleanup()
	cli := dialSession(t, opt.Paths, opt.Name)
	defer cli.Close()
	initialize(t, cli)
	frames := attachTUI(t, cli, 110, 28, "")

	info, err := s.startACPAgent([]string{agyBin, "acp"}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, frames, "connected to")
	a := s.acpAgent(info.ID)

	sendKeys := func(text string) {
		for _, r := range text {
			notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: string(r)})
		}
		notify(t, cli, proto.MethodInputKey, proto.InputKey{Key: "<CR>"})
	}

	// Start slowtask so the agent stays busy while /usage fetches quota.
	sendKeys("slowtask")
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		ready := a.busy && a.usage.hasContext
		a.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("slowtask did not become busy with usage_update")
		}
		time.Sleep(10 * time.Millisecond)
	}

	sendKeys("/usage")
	waitForFrame(t, frames, "Gemini Models:")
	a.mu.Lock()
	stillBusy := a.busy
	transcript := strings.Join(a.lines, "\n")
	a.mu.Unlock()
	if !stillBusy {
		t.Fatal("expected /usage with agy quota to respond while slowtask was still busy")
	}
	for _, want := range []string{"usage: working", "80,000 / 200,000", "quota:", "weekly:  42%", "5h:      88%"} {
		if !strings.Contains(transcript, want) {
			t.Fatalf("transcript missing %q:\n%s", want, transcript)
		}
	}

	callT[bool](t, cli, proto.MethodAgentClose, proto.AgentParams{ID: info.ID})
}
