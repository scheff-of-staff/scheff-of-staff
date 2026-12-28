package usage

// A project's usage is its runs: a research run is one session
// (research/<slug>/<run>), and so is a coding run (coding/<slug>/<run>),
// whose calls also all carry its own key (coder-<slug>-<run>), labelled
// or not. The gateway matches sessions and key aliases by "contains", so
// a slug that starts another slug (metro, metro-2) brings the other
// project's calls along: these tests pin that they are left out.

import (
	"reflect"
	"testing"
	"time"
)

func at(hhmmss string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", "2026-12-26 "+hhmmss)
	if err != nil {
		panic(err)
	}
	return t
}

func call(id, start string, secs int, spend float64, model string, tags ...string) Call {
	s := at(start)
	return Call{ID: id, Start: s, End: s.Add(time.Duration(secs) * time.Second), Model: model, Spend: spend,
		In: 100, Out: 50, Tokens: 150, Duration: time.Duration(secs) * time.Second, Tags: tags}
}

func inSession(c Call, s string) Call { c.Session = s; return c }
func withAlias(c Call, a string) Call { c.KeyAlias = a; return c }
func failed(c Call) Call              { c.Failed = true; return c }

func TestRunOf(t *testing.T) {
	cases := []struct {
		name string
		c    Call
		kind string
		slug string
		want string
	}{
		{"research session", Call{Session: "research/metro/20261226T140200Z"}, KindResearch, "metro", "20261226T140200Z"},
		{"another project's session", Call{Session: "research/metro-2/20261226T140200Z"}, KindResearch, "metro", ""},
		{"a session of another kind", Call{Session: "coding/metro/20261226T140200Z"}, KindResearch, "metro", ""},
		{"a run id of another shape", Call{Session: "research/metro/yesterday"}, KindResearch, "metro", ""},
		{"a session with more after the run", Call{Session: "research/metro/20261226T140200Z/x"}, KindResearch, "metro", ""},
		{"a session the project's only contains", Call{Session: "xresearch/metro/20261226T140200Z"}, KindResearch, "metro", ""},
		{"coding session", Call{Session: "coding/metro/20261226T140200Z"}, KindCoding, "metro", "20261226T140200Z"},
		{"coding key, no labels", Call{KeyAlias: "coder-metro-20261226T140200Z"}, KindCoding, "metro", "20261226T140200Z"},
		{"another project's coding key", Call{KeyAlias: "coder-metro-2-20261226T140200Z"}, KindCoding, "metro", ""},
		{"a check key", Call{KeyAlias: "coder-check-1766757720000000000"}, KindCoding, "check", ""},
		{"a coding key on a research project", Call{KeyAlias: "coder-metro-20261226T140200Z"}, KindResearch, "metro", ""},
		{"nothing", Call{}, KindResearch, "metro", ""},
	}
	for _, tc := range cases {
		if got := RunOf(tc.c, tc.kind, tc.slug); got != tc.want {
			t.Errorf("%s: RunOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRunIDs(t *testing.T) {
	if !ValidRunID("20261226T140200Z") {
		t.Error("a run id refused")
	}
	for _, bad := range []string{"", "20261226T140200", "20261226t140200z", "2026-12-26T14:02:00Z", "20261226T140200Z ", "../x"} {
		if ValidRunID(bad) {
			t.Errorf("%q passed as a run id", bad)
		}
	}
	got, ok := RunStart("20261226T140200Z")
	if !ok || !got.Equal(time.Date(2026, 12, 26, 14, 2, 0, 0, time.UTC)) {
		t.Errorf("RunStart = %v, %v", got, ok)
	}
	if _, ok := RunStart("20261399T999999Z"); ok {
		t.Error("an impossible time read as a run start")
	}
	if SessionPrefix(KindResearch, "metro") != "research/metro/" || CoderKeyPrefix("metro") != "coder-metro-" {
		t.Errorf("prefixes %q %q", SessionPrefix(KindResearch, "metro"), CoderKeyPrefix("metro"))
	}
}

func TestProjectRuns_GroupsARunAndPutsTheNewestFirst(t *testing.T) {
	first := "research/metro/20261226T090000Z"
	second := "research/metro/20261226T140000Z"
	calls := []Call{ // newest first, as the gateway gives them
		inSession(call("s2-report", "14:20:00", 30, 0.20, "claude-best", "service:runner", "stage:report"), second),
		inSession(call("s2-score", "14:05:00", 2, 0.01, "research-utility", "service:forager", "stage:gather-score"), second),
		inSession(call("s2-plan", "14:00:05", 10, 0.05, "claude-best", "service:runner", "stage:plan"), second),
		inSession(failed(call("s1-synth", "09:30:00", 60, 0.40, "claude-best", "service:runner", "stage:synthesize")), first),
		inSession(call("s1-score-b", "09:10:00", 2, 0.02, "research-utility", "service:forager", "stage:gather-score"), first),
		inSession(call("s1-score-a", "09:09:00", 2, 0.02, "research-utility", "service:forager", "stage:gather-score"), first),
		inSession(call("s1-plan", "09:00:10", 10, 0.05, "claude-best", "service:runner", "stage:plan"), first),
		inSession(call("other", "13:00:00", 10, 9.99, "claude-best", "stage:plan"), "research/metro-2/20261226T130000Z"),
	}
	runs, total := ProjectRuns(calls, KindResearch, "metro")
	if len(runs) != 2 {
		t.Fatalf("got %d runs, want 2: %+v", len(runs), runs)
	}
	r := runs[0]
	if r.ID != "20261226T140000Z" || r.Session != second || r.Kind != KindResearch {
		t.Errorf("newest run first: got %q (%q, %q)", r.ID, r.Session, r.Kind)
	}
	ids := func(cs []Call) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	if got := ids(r.Calls); !reflect.DeepEqual(got, []string{"s2-plan", "s2-score", "s2-report"}) {
		t.Errorf("a run's calls go oldest first: %v", got)
	}
	if !r.Start.Equal(at("14:00:05")) || !r.End.Equal(at("14:20:30")) {
		t.Errorf("run from %v to %v", r.Start, r.End)
	}
	if !reflect.DeepEqual(r.Stages, []string{"plan", "gather-score", "report"}) {
		t.Errorf("stages %v, want in the order they ran", r.Stages)
	}
	if !reflect.DeepEqual(r.Models, []string{"claude-best", "research-utility"}) {
		t.Errorf("models %v, want the costliest first", r.Models)
	}
	if !near(r.Spend, 0.26) || r.Tokens != 450 || r.Failed != 0 {
		t.Errorf("run spend %v tokens %d failed %d", r.Spend, r.Tokens, r.Failed)
	}
	old := runs[1]
	if old.ID != "20261226T090000Z" || len(old.Calls) != 4 || old.Failed != 1 {
		t.Errorf("older run %q: %d calls, %d failed", old.ID, len(old.Calls), old.Failed)
	}
	if !reflect.DeepEqual(old.Stages, []string{"plan", "gather-score", "synthesize"}) {
		t.Errorf("older run's stages %v", old.Stages)
	}
	if !reflect.DeepEqual(old.Models, []string{"claude-best", "research-utility"}) {
		t.Errorf("older run's models %v", old.Models)
	}
	if total.Calls != 7 || total.Tokens != 1050 || total.Failed != 1 || !near(total.Spend, 0.75) {
		t.Errorf("total %+v, want 7 calls, 1050 tokens, 1 failed, $0.75 (the other project left out)", total)
	}
}

func TestProjectRuns_CodingRunsWithAndWithoutLabels(t *testing.T) {
	labelled := "20261226T140000Z"
	before := "20261220T100000Z"
	calls := []Call{
		withAlias(inSession(call("new-2", "14:10:00", 20, 0.30, "coding-best", "service:coder", "stage:engine", "effort:high"), "coding/metro/"+labelled), "coder-metro-"+labelled),
		withAlias(inSession(call("new-small", "14:00:30", 1, 0.001, "claude-fast", "service:coder", "stage:engine", "effort:high"), "coding/metro/"+labelled), "coder-metro-"+labelled),
		withAlias(inSession(call("new-1", "14:00:10", 20, 0.25, "coding-best", "service:coder", "stage:engine", "effort:high"), "coding/metro/"+labelled), "coder-metro-"+labelled),
		withAlias(call("old-1", "10:00:00", 20, 0.50, "coding-best"), "coder-metro-"+before),
		withAlias(call("neighbour", "12:00:00", 20, 5.00, "coding-best"), "coder-metro-2-20261226T120000Z"),
	}
	runs, total := ProjectRuns(calls, KindCoding, "metro")
	if len(runs) != 2 {
		t.Fatalf("got %d runs, want 2", len(runs))
	}
	if runs[0].ID != labelled || runs[0].Effort != "high" || runs[0].Session != "coding/metro/"+labelled {
		t.Errorf("labelled run %q effort %q session %q", runs[0].ID, runs[0].Effort, runs[0].Session)
	}
	if !reflect.DeepEqual(runs[0].Models, []string{"coding-best", "claude-fast"}) || !reflect.DeepEqual(runs[0].Stages, []string{"engine"}) {
		t.Errorf("labelled run models %v stages %v", runs[0].Models, runs[0].Stages)
	}
	if runs[1].ID != before || runs[1].Effort != "" || runs[1].Stages != nil || len(runs[1].Calls) != 1 {
		t.Errorf("run from before the labels: %+v", runs[1])
	}
	if runs[1].Session != "coding/metro/"+before {
		t.Errorf("a run without labels is still named by its session shape: %q", runs[1].Session)
	}
	if total.Calls != 4 || !near(total.Spend, 1.051) {
		t.Errorf("total %+v, want 4 calls and $1.051 (the neighbour left out)", total)
	}
}

func TestProjectRuns_TiesModelsAndEffort(t *testing.T) {
	a, b := "research/metro/20261226T100000Z", "research/metro/20261226T100001Z"
	calls := []Call{
		inSession(call("b-2", "10:05:00", 5, 0.50, "pricey-model", "stage:report", "effort:low"), b),
		inSession(call("b-1", "10:00:30", 5, 0.01, "cheap-model", "stage:plan", "effort:high"), b),
		inSession(call("b-0", "10:02:00", 5, 0.20, ""), b),
		inSession(call("a-1", "10:00:30", 5, 0.01, "cheap-model", "stage:plan"), a),
	}
	runs, _ := ProjectRuns(calls, KindResearch, "metro")
	if len(runs) != 2 || runs[0].ID != "20261226T100001Z" {
		t.Fatalf("runs that start together go by id, the later first: %+v", runs)
	}
	r := runs[0]
	if !reflect.DeepEqual(r.Models, []string{"pricey-model", "cheap-model"}) {
		t.Errorf("models %v, want the costliest first and no blank name", r.Models)
	}
	if r.Effort != "high" {
		t.Errorf("effort %q, want the first a call carried", r.Effort)
	}
	if !r.Start.Equal(at("10:00:30")) {
		t.Errorf("start %v, want the first call's", r.Start)
	}
}

func TestProjectRuns_Nothing(t *testing.T) {
	runs, total := ProjectRuns(nil, KindResearch, "metro")
	if runs != nil || total != (Total{}) {
		t.Errorf("runs %v total %+v", runs, total)
	}
}

func TestSummarize_GroupsTheLabels(t *testing.T) {
	tt := []TagTotal{
		{Key: "service", Value: "runner", Calls: 30, Spend: 1.50},
		{Key: "service", Value: "coder", Calls: 60, Spend: 4.50},
		{Key: "service", Value: "forager", Calls: 10, Spend: 0.10},
		{Key: "project", Value: "metro", Calls: 40, Spend: 1.60},
		{Key: "project", Value: "robot", Calls: 60, Spend: 4.50},
		{Key: "kind", Value: "research", Calls: 40, Spend: 1.60},
		{Key: "stage", Value: "plan", Calls: 5, Spend: 0.30},
		{Key: "colour", Value: "blue", Calls: 1, Spend: 0.01},
	}
	s := Summarize(tt)
	if s.Calls != 100 || !near(s.Spend, 6.10) {
		t.Errorf("total %d calls $%v, want what the service labels add up to", s.Calls, s.Spend)
	}
	var keys []string
	for _, g := range s.Groups {
		keys = append(keys, g.Key)
	}
	if !reflect.DeepEqual(keys, []string{"project", "service", "kind", "stage"}) {
		t.Errorf("groups %v, want the known labels in their order, only those with totals", keys)
	}
	proj := s.Groups[0].Buckets
	if len(proj) != 2 || proj[0].Value != "robot" || proj[1].Value != "metro" {
		t.Fatalf("projects %+v, want the costliest first", proj)
	}
	if !near(proj[0].Share, 4.50/6.10) {
		t.Errorf("share %v", proj[0].Share)
	}
	svc := s.Groups[1].Buckets
	if svc[0].Value != "coder" || svc[2].Value != "forager" {
		t.Errorf("services %+v", svc)
	}
}

func TestSummarize_EqualSpendGoesByName(t *testing.T) {
	s := Summarize([]TagTotal{
		{Key: "service", Value: "runner", Calls: 2, Spend: 0.60},
		{Key: "stage", Value: "report", Calls: 1, Spend: 0.30},
		{Key: "stage", Value: "plan", Calls: 1, Spend: 0.30},
	})
	st := s.Groups[1].Buckets
	if st[0].Value != "plan" || st[1].Value != "report" {
		t.Errorf("stages %+v, want equal spends by name", st)
	}
}

func TestSummarize_Nothing(t *testing.T) {
	s := Summarize(nil)
	if s.Calls != 0 || s.Spend != 0 || s.Groups != nil {
		t.Errorf("%+v", s)
	}
	// No services: shares stay 0 instead of dividing by zero.
	s = Summarize([]TagTotal{{Key: "project", Value: "metro", Calls: 1, Spend: 1}})
	if s.Groups[0].Buckets[0].Share != 0 {
		t.Errorf("share %v without a total", s.Groups[0].Buckets[0].Share)
	}
}

func near(a, b float64) bool {
	d := a - b
	return d < 1e-9 && d > -1e-9
}
