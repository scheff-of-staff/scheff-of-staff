package usage

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// A run's id is the UTC time it started, the way the research runner and
// the coding agent both write it.
const runIDLayout = "20060102T150405Z"

var runIDRe = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z$`)

// ValidRunID says whether id has the shape of a run's id.
func ValidRunID(id string) bool { return runIDRe.MatchString(id) }

// RunStart is when the run with this id started.
func RunStart(id string) (time.Time, bool) {
	if !ValidRunID(id) {
		return time.Time{}, false
	}
	t, err := time.Parse(runIDLayout, id)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// SessionPrefix starts the session of every run of one kind on a
// project: research/<slug>/ or coding/<slug>/.
func SessionPrefix(kind, slug string) string { return kind + "/" + slug + "/" }

// CoderKeyPrefix starts the alias of the key each coding run of a
// project has: coder-<slug>-<run>. Every coding run had one, from before
// the labels too.
func CoderKeyPrefix(slug string) string { return "coder-" + slug + "-" }

// RunOf is the id of the project's run a call belongs to, or "" when it
// belongs to none of them (another project's, whose slug the gateway's
// "contains" match also caught, say).
func RunOf(c Call, kind, slug string) string {
	if id, ok := strings.CutPrefix(c.Session, SessionPrefix(kind, slug)); ok && ValidRunID(id) {
		return id
	}
	if kind == KindCoding {
		if id, ok := strings.CutPrefix(c.KeyAlias, CoderKeyPrefix(slug)); ok && ValidRunID(id) {
			return id
		}
	}
	return ""
}

// Run is one run of a project and the calls it made.
type Run struct {
	ID      string
	Kind    string
	Session string    // <kind>/<slug>/<id>, the name the gateway's logs give it
	Start   time.Time // its first call
	End     time.Time // when its last call ended
	Calls   []Call    // oldest first
	Spend   float64
	Tokens  int
	Failed  int
	Stages  []string // in the order they first ran
	Models  []string // the costliest first
	Effort  string
}

// Total adds up calls.
type Total struct {
	Calls  int
	Tokens int
	Failed int
	Spend  float64
}

// ProjectRuns groups a project's calls into its runs, newest first.
// Calls that belong to no run of the project are left out, of the runs
// and of the total.
func ProjectRuns(calls []Call, kind, slug string) ([]Run, Total) {
	var total Total
	byID := map[string]*Run{}
	var order []*Run
	for _, c := range calls {
		id := RunOf(c, kind, slug)
		if id == "" {
			continue
		}
		r := byID[id]
		if r == nil {
			r = &Run{ID: id, Kind: kind, Session: SessionPrefix(kind, slug) + id}
			byID[id] = r
			order = append(order, r)
		}
		r.Calls = append(r.Calls, c)
		total.Calls++
		total.Tokens += c.Tokens
		total.Spend += c.Spend
		if c.Failed {
			total.Failed++
		}
	}
	if len(order) == 0 {
		return nil, total
	}
	runs := make([]Run, 0, len(order))
	for _, r := range order {
		sort.SliceStable(r.Calls, func(i, j int) bool { return r.Calls[i].Start.Before(r.Calls[j].Start) })
		r.sumUp()
		runs = append(runs, *r)
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if !runs[i].Start.Equal(runs[j].Start) {
			return runs[i].Start.After(runs[j].Start)
		}
		return runs[i].ID > runs[j].ID
	})
	return runs, total
}

// sumUp fills in what a run's calls add up to; they are oldest first.
func (r *Run) sumUp() {
	spendBy := map[string]float64{}
	var models []string
	seen := map[string]bool{}
	r.Start = r.Calls[0].Start
	for _, c := range r.Calls {
		if c.End.After(r.End) {
			r.End = c.End
		}
		r.Spend += c.Spend
		r.Tokens += c.Tokens
		if c.Failed {
			r.Failed++
		}
		if s := c.Label("stage"); s != "" && !seen[s] {
			seen[s] = true
			r.Stages = append(r.Stages, s)
		}
		if e := c.Label("effort"); e != "" && r.Effort == "" {
			r.Effort = e
		}
		if c.Model != "" {
			if _, ok := spendBy[c.Model]; !ok {
				models = append(models, c.Model)
			}
			spendBy[c.Model] += c.Spend
		}
	}
	sort.SliceStable(models, func(i, j int) bool { return spendBy[models[i]] > spendBy[models[j]] })
	r.Models = models
}

// GroupKeys are the labels a period's totals are shown by, in order.
// owner: is reserved (contracts §5) and shows once calls carry it.
var GroupKeys = []string{"project", "service", "kind", "stage", "effort", "owner"}

// Bucket is one label value's share of a period.
type Bucket struct {
	Value string
	Calls int
	Spend float64
	Share float64 // of the period's labelled spend, 0 to 1
}

// Group is a period's totals by one label, the costliest first.
type Group struct {
	Key     string
	Buckets []Bucket
}

// Summary is a period's labelled usage.
type Summary struct {
	Calls  int     // labelled calls: every one carries one service: label
	Spend  float64 // what they cost
	Groups []Group // in GroupKeys order, only labels with totals
}

// Summarize groups the gateway's totals per label.
func Summarize(tt []TagTotal) Summary {
	var s Summary
	by := map[string][]Bucket{}
	for _, t := range tt {
		if t.Key == "service" {
			s.Calls += t.Calls
			s.Spend += t.Spend
		}
		by[t.Key] = append(by[t.Key], Bucket{Value: t.Value, Calls: t.Calls, Spend: t.Spend})
	}
	for _, k := range GroupKeys {
		bs := by[k]
		if len(bs) == 0 {
			continue
		}
		sort.SliceStable(bs, func(i, j int) bool {
			if bs[i].Spend != bs[j].Spend {
				return bs[i].Spend > bs[j].Spend
			}
			return bs[i].Value < bs[j].Value
		})
		if s.Spend > 0 {
			for i := range bs {
				bs[i].Share = bs[i].Spend / s.Spend
			}
		}
		s.Groups = append(s.Groups, Group{Key: k, Buckets: bs})
	}
	return s
}
