package antigravity

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseKeepsOnlyVerifiedGroupsAndValidWindows(t *testing.T) {
	got, err := (antigravityProvider{}).Parse(`{
  "status":"SUCCESS", "response":"owner@example.test", "command":{"name":"usage","data":{"groups":[
    {"name":"Gemini Models","buckets":[
      {"window":"5h","remaining_fraction":0.75,"reset_time":"2026-09-13T04:48:04+01:00"},
      {"window":"weekly","remaining_fraction":0,"reset_time":"private-date"}]},
    {"displayName":"Gemini 4 Argon","buckets":[
      {"window":"weekly","remaining_fraction":0.5,"disabled":true},
      {"window":"weekly","remaining_fraction":2},
      {"window":"weekly","remaining_fraction":-1},
      {"window":"weekly"},
      {"window":"daily","remaining_fraction":0.5},
      {"id":"gemini-weekly","remaining_fraction":0.5},
      {"window":"weekly","remaining_fraction":1}]},
    {"name":"Claude and GPT models","buckets":[{"window":"5h","remaining_fraction":null}]},
    {"name":"owner@example.test","buckets":[{"window":"weekly","remaining_fraction":0.5}]},
    {"displayName":"Key secretABC123","buckets":[{"window":"weekly","remaining_fraction":0.5}]}
  ]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	want := `{"experimental":true,"groups":[{"label":"Gemini Models","windows":[{"id":"5h","usedPercent":25,"resetsAt":"2026-09-13T03:48:04Z"},{"id":"weekly","usedPercent":100}]},{"label":"Gemini 4 Argon","windows":[{"id":"weekly","usedPercent":0}]}]}`
	if err != nil || string(data) != want {
		t.Fatalf("usage = %s, error = %v", data, err)
	}
}

func TestParseRejectsUnsuccessfulReportsAndReportsWithoutQuotas(t *testing.T) {
	for _, raw := range []string{
		`private non-JSON content`,
		`{"status":"private", "command":{"name":"usage"}}`,
		`{"status":"SUCCESS", "command":{"name":"private"}}`,
		`{"status":"SUCCESS", "command":{"name":"usage","data":{"groups":[]}}}`,
	} {
		got, err := (antigravityProvider{}).Parse(raw)
		if got != nil || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("Parse() = %v, %v", got, err)
		}
	}
}
