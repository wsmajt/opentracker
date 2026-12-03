//go:build linux || darwin

package history

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"opentracker/internal/provider/opencode"
	"opentracker/internal/snapshot"
)

var now = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

func matches(provider, fill string, observed time.Time) snapshot.Observation {
	id := "v1-" + strings.Repeat(fill, 64)
	row := snapshot.Observation{Provider: provider, SourceID: &id, ObservedAt: observed}
	if provider == "zai" {
		row.Windows = []snapshot.Window{{Key: "fiveHour", UsedPercent: 1}}
	}
	return row
}

func reportWith(rows ...snapshot.Observation) snapshot.Report {
	report := snapshot.NewReport()
	report.Observations = rows
	return report
}

func TestKeepsLatestPerSourceAndUTCDay(t *testing.T) {
	s := NewStore(filepath.Join(privateTestRoot(t), "history"))
	later := matches("zai", "a", now)
	earlier := matches("zai", "a", now.Add(-time.Hour))
	other := matches("zai", "b", now)
	prior := matches("zai", "a", now.Add(-13*time.Hour).In(time.FixedZone("local", 2*60*60)))
	if err := s.Record(reportWith(later, other, prior), now); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(reportWith(earlier), now); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Observations) != 3 || !got.Observations[0].ObservedAt.Equal(now) || got.Observations[0].SourceID != *later.SourceID || got.Observations[1].SourceID != *other.SourceID || !got.Observations[2].ObservedAt.Equal(prior.ObservedAt) {
		t.Fatalf("history = %+v", got)
	}
}

func TestExpiresAtFourteenDays(t *testing.T) {
	s := NewStore(filepath.Join(privateTestRoot(t), "history"))
	old := matches("zai", "a", now.Add(-retention))
	valid := matches("zai", "a", old.ObservedAt.Add(time.Nanosecond))
	if err := s.Record(reportWith(old, valid), valid.ObservedAt); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Observations) != 1 || !got.Observations[0].ObservedAt.Equal(valid.ObservedAt) {
		t.Fatalf("history = %+v", got)
	}
	got, err = s.Read(now.Add(time.Nanosecond))
	if err != nil || len(got.Observations) != 0 {
		t.Fatalf("expired history = %+v, %v", got, err)
	}
	if err := s.Record(reportWith(matches("zai", "b", now)), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, fileName))
	if err != nil || strings.Contains(string(data), *valid.SourceID) {
		t.Fatalf("expired ID persisted: %s (%v)", data, err)
	}
}

func TestPersistsOnlyAllowlistedValues(t *testing.T) {
	s := NewStore(filepath.Join(privateTestRoot(t), "history"))
	sentinel := "user@example.com"
	amount := matches("deepseek", "c", now)
	amount.Amounts = []snapshot.Amount{{Kind: snapshot.Balance, Value: "2.3400", Currency: "CNY"}, {Kind: snapshot.Balance, Value: sentinel, Currency: "USD"}, {Kind: snapshot.Spend, Value: "25", Currency: "USD"}}
	window := matches("zai", "a", now)
	seconds := int64(18000)
	window.Windows = []snapshot.Window{{Key: "fiveHour", UsedPercent: 12, WindowSeconds: &seconds}, {Key: sentinel, UsedPercent: 1}}
	window.CreditUsage = []snapshot.Credit{{Kind: sentinel, Value: "37"}}
	window.Billing = &snapshot.Billing{Mode: sentinel}
	bad := matches("openrouter", "b", now)
	bad.SourceID = &sentinel
	unverified := snapshot.Observation{Provider: "zai", ObservedAt: now}
	report := reportWith(amount, window, bad, unverified, matches("cliproxyapi", "d", now), matches("zai", "f", now.Add(time.Second)))
	report.Errors = []snapshot.Error{{Provider: sentinel, Code: snapshot.Code(sentinel)}}
	if err := s.Record(report, now); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, excluded := range []string{sentinel, "billing", "creditUsage", "errors", "cliproxyapi", "spend"} {
		if strings.Contains(string(data), excluded) {
			t.Fatalf("wrote %q in %s", excluded, data)
		}
	}
	got, err := s.Read(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Observations) != 2 || len(got.Observations[0].Amounts) != 1 || got.Observations[0].Amounts[0].Value != "2.3400" || len(got.Observations[1].Windows) != 1 || *got.Observations[1].Windows[0].WindowSeconds != seconds {
		t.Fatalf("history = %+v", got)
	}
	for path, want := range map[string]os.FileMode{s.dir: 0700, filepath.Join(s.dir, fileName): 0600, filepath.Join(s.dir, ".lock"): 0600} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s: mode = %o, want %o", path, st.Mode().Perm(), want)
		}
	}
}

func TestConcurrentStoresKeepWritesAndReadersSeeWholeFiles(t *testing.T) {
	dir := filepath.Join(privateTestRoot(t), "history")
	s := NewStore(dir)
	const writers = 12
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			source := matches("zai", "0123456789ab"[i:i+1], now)
			if err := NewStore(dir).Record(reportWith(source), now); err != nil {
				t.Error(err)
			}
		})
	}
	for range writers {
		if _, err := s.Read(now); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	got, err := s.Read(now)
	if err != nil || len(got.Observations) != writers {
		t.Fatalf("history = %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".history.tmp")); !os.IsNotExist(err) {
		t.Fatalf("temporary file remains: %v", err)
	}
}

func TestEmptyHistoryDoesNotCreateStorage(t *testing.T) {
	dir := filepath.Join(privateTestRoot(t), "history")
	s := NewStore(dir)
	if err := s.Record(reportWith(snapshot.Observation{Provider: "zai", ObservedAt: now}), now); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read(now)
	if err != nil || got.SchemaVersion != 1 || got.Observations == nil || len(got.Observations) != 0 {
		t.Fatalf("history = %+v, %v", got, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("history directory exists: %v", err)
	}
}

func TestRecordsMeasuredOpenCodeGoZeroAndExactZenBalance(t *testing.T) {
	s := NewStore(filepath.Join(privateTestRoot(t), "history"))
	p := &opencode.OpenCodeProvider{}
	usage, err := p.ParseObservation(`{"access":{"meters":{"fiveHour":{"limitMicroCents":100,"usedMicroCents":0}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	goPoint, err := snapshot.NormalizeOpenCodeMeasured(usage.(opencode.GoUsage), now)
	if err != nil {
		t.Fatal(err)
	}
	goPoint.SourceID = matches("opencode-go", "a", now).SourceID
	zen, err := snapshot.Normalize("opencode-zen", opencode.ZenBilling{BalanceMicroCents: "123456789", AvailableMicroCents: "123456789"}, now)
	if err != nil {
		t.Fatal(err)
	}
	zen.SourceID = matches("opencode-zen", "b", now).SourceID
	if err := s.Record(reportWith(goPoint, zen), now); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read(now)
	if err != nil || len(got.Observations) != 2 {
		t.Fatalf("history = %+v, %v", got, err)
	}
	if windows := got.Observations[0].Windows; len(windows) != 1 || windows[0].Key != "rolling" || windows[0].UsedPercent != 0 {
		t.Fatalf("Go windows = %+v", windows)
	}
	if amounts := got.Observations[1].Amounts; len(amounts) != 1 || amounts[0] != (Amount{Kind: snapshot.Balance, Value: "1.23456789", Currency: "USD"}) {
		t.Fatalf("Zen amounts = %+v", amounts)
	}
}

func TestSkipsPointsWithoutAllowedMetrics(t *testing.T) {
	dir := filepath.Join(privateTestRoot(t), "history")
	s := NewStore(dir)
	copilot := matches("copilot", "a", now)
	copilot.CreditUsage = []snapshot.Credit{{Kind: "usage", Gross: "2"}}
	zai := matches("zai", "b", now)
	zai.Windows[0].Key = "private"
	if err := s.Record(reportWith(copilot, zai), now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("history directory exists: %v", err)
	}
}
