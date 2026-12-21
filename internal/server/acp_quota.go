package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const agyQuotaTimeout = 5 * time.Second

type agyUsageResponse struct {
	Status   string           `json:"status"`
	Response string           `json:"response"`
	Error    string           `json:"error"`
	Command  *agyUsageCommand `json:"command"`
}

type agyUsageCommand struct {
	Name string        `json:"name"`
	Data *agyUsageData `json:"data"`
}

type agyUsageData struct {
	Description string          `json:"description"`
	Groups      []agyQuotaGroup `json:"groups"`
}

type agyQuotaGroup struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Buckets     []agyQuotaBucket `json:"buckets"`
}

type agyQuotaBucket struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Window            string   `json:"window"`
	RemainingFraction *float64 `json:"remaining_fraction"`
	ResetTime         string   `json:"reset_time"`
}

type agyQuota struct {
	Groups  []agyQuotaGroup
	Summary string
}

// agyQuotaRunner runs `agy usage --json`. Replaced in tests.
var agyQuotaRunner = runAgyUsage

func isAgyCommand(command []string) bool {
	return len(command) > 0 && filepath.Base(command[0]) == "agy"
}

func runAgyUsage(ctx context.Context, bin, dir string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("timeout")
		}
		if msg := extractAgyError(stdout.Bytes(), stderr.Bytes()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

func extractAgyError(stdout, stderr []byte) string {
	if raw := trimToJSONObject(stdout); len(raw) > 0 {
		var resp agyUsageResponse
		if json.Unmarshal(raw, &resp) == nil {
			for _, candidate := range []string{resp.Error, resp.Response} {
				if msg := firstLineTrim(candidate, 80); msg != "" {
					return msg
				}
			}
		}
	}
	for _, buf := range [][]byte{stderr, stdout} {
		for _, line := range strings.Split(string(buf), "\n") {
			if msg := firstLineTrim(line, 80); msg != "" {
				return msg
			}
		}
	}
	return ""
}

func trimToJSONObject(raw []byte) []byte {
	idx := bytes.IndexByte(raw, '{')
	if idx < 0 {
		return nil
	}
	return bytes.TrimSpace(raw[idx:])
}

func fetchAgyQuota(ctx context.Context, bin, dir string) (*agyQuota, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, agyQuotaTimeout)
	defer cancel()
	out, err := agyQuotaRunner(ctx, bin, dir)
	if err != nil {
		return nil, err
	}
	return parseAgyUsageJSON(out)
}

func parseAgyUsageJSON(raw []byte) (*agyQuota, error) {
	data := trimToJSONObject(raw)
	if len(data) == 0 {
		return nil, errors.New("empty response")
	}
	var resp agyUsageResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("invalid json: %w", err)
	}
	if resp.Status != "" && !strings.EqualFold(resp.Status, "SUCCESS") {
		msg := firstLineTrim(resp.Error, 80)
		if msg == "" {
			msg = firstLineTrim(resp.Response, 80)
		}
		if msg == "" {
			msg = resp.Status
		}
		return nil, errors.New(msg)
	}
	q := &agyQuota{}
	if resp.Command != nil && resp.Command.Data != nil {
		q.Groups = resp.Command.Data.Groups
	}
	q.Summary = strings.TrimSpace(resp.Response)
	if q.Summary == "" && resp.Command != nil && resp.Command.Data != nil {
		q.Summary = strings.TrimSpace(resp.Command.Data.Description)
	}
	return q, nil
}

func formatAgyQuota(b *strings.Builder, q *agyQuota, err error, now time.Time) {
	if err != nil {
		fmt.Fprintf(b, "\n  quota: unavailable (%s)", firstLineTrim(err.Error(), 80))
		return
	}
	if q == nil {
		return
	}
	var wroteHeader bool
	for _, g := range q.Groups {
		type row struct {
			label string
			bkt   agyQuotaBucket
		}
		rows := make([]row, 0, len(g.Buckets))
		maxLabel := 0
		for _, bkt := range g.Buckets {
			if bkt.RemainingFraction == nil && strings.TrimSpace(bkt.Description) == "" {
				continue
			}
			label := quotaBucketLabel(bkt)
			if n := utf8.RuneCountInString(label); n > maxLabel {
				maxLabel = n
			}
			rows = append(rows, row{label: label, bkt: bkt})
		}
		if len(rows) == 0 {
			continue
		}
		if maxLabel > 24 {
			maxLabel = 24
		}
		if !wroteHeader {
			b.WriteString("\n  quota:")
			wroteHeader = true
		}
		if name := strings.TrimSpace(g.Name); name != "" {
			b.WriteString("\n    " + name + ":")
		}
		for _, r := range rows {
			pad := maxLabel - utf8.RuneCountInString(r.label)
			if pad < 0 {
				pad = 0
			}
			b.WriteString("\n      " + r.label + ":" + strings.Repeat(" ", pad+1))
			if r.bkt.RemainingFraction != nil {
				pct := *r.bkt.RemainingFraction * 100
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				fmt.Fprintf(b, "%3d%% %s", int(math.Round(pct)), usageBar(pct, 16))
				if reset := formatQuotaReset(r.bkt.ResetTime, now); reset != "" {
					b.WriteString(" " + reset)
				}
			} else {
				b.WriteString(strings.TrimSpace(r.bkt.Description))
			}
		}
	}
	if wroteHeader {
		return
	}
	if q.Summary != "" {
		b.WriteString("\n  quota:")
		for _, line := range strings.Split(q.Summary, "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				b.WriteString("\n    " + trimmed)
			}
		}
	}
}

func quotaBucketLabel(bkt agyQuotaBucket) string {
	if w := strings.TrimSpace(bkt.Window); w != "" {
		return w
	}
	if n := strings.TrimSpace(bkt.Name); n != "" {
		return n
	}
	if id := strings.TrimSpace(bkt.ID); id != "" {
		return id
	}
	return "limit"
}

func formatQuotaReset(raw string, now time.Time) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return ""
		}
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	localT := t.In(loc)
	localNow := now.In(loc)
	ts := localT.Format("Jan 02 15:04")
	if localT.Year() == localNow.Year() && localT.YearDay() == localNow.YearDay() {
		ts = localT.Format("15:04")
	}
	if localT.After(localNow) {
		return fmt.Sprintf("resets %s (in %s)", ts, formatQuotaDuration(localT.Sub(localNow)))
	}
	return "resets " + ts
}

func formatQuotaDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMin := int((d + 30*time.Second) / time.Minute)
	if totalMin < 1 {
		return "<1m"
	}
	if totalMin < 60 {
		return fmt.Sprintf("%dm", totalMin)
	}
	hr := totalMin / 60
	min := totalMin % 60
	if hr < 24 {
		return fmt.Sprintf("%dh%02dm", hr, min)
	}
	days := hr / 24
	hr %= 24
	if hr == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd%02dh", days, hr)
}

func firstLineTrim(s string, maxRunes int) string {
	line := strings.TrimSpace(firstLine(s))
	if maxRunes <= 0 || utf8.RuneCountInString(line) <= maxRunes {
		return line
	}
	var b strings.Builder
	n := 0
	for _, r := range line {
		if n >= maxRunes-1 {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
