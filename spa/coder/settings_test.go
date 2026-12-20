package coder

import (
	"context"
	"encoding/json"
	"testing"
)

func TestTask_ReadsTheModelEffortAndChoices(t *testing.T) {
	f := &fake{reply: `{"task":{"slug":"hub","coding_status":"review","model":"coding-fast","effort":"high"},
		"choices":{"models":["coding-best","coding-fast"],"efforts":["","low","medium","high","xhigh","max"]}}`}
	d, err := New(f.server(t).URL, "dash").Task(context.Background(), "hub")
	if err != nil {
		t.Fatal(err)
	}
	if d.Task.Model != "coding-fast" || d.Task.Effort != "high" || d.Choices == nil ||
		len(d.Choices.Models) != 2 || len(d.Choices.Efforts) != 6 || d.Choices.Efforts[0] != "" {
		t.Fatalf("detail = %+v %+v", d.Task, d.Choices)
	}
	// An older service sends no choices.
	f.reply = `{"task":{"slug":"hub","coding_status":"review"}}`
	if d, _ = New(f.server(t).URL, "dash").Task(context.Background(), "hub"); d.Choices != nil {
		t.Fatalf("choices = %+v", d.Choices)
	}
}

func TestSettingsAndReplyWith_SendWhatTheServiceExpects(t *testing.T) {
	f := &fake{reply: `{}`}
	c := New(f.server(t).URL, "dash")
	ctx := context.Background()
	fast, none := "coding-fast", ""
	for _, x := range []struct {
		call func() error
		path string
		body string
	}{
		{func() error { return c.SetSettings(ctx, "hub", RunSettings{Model: &fast, Effort: &none}) }, "POST /settings", `{"effort":"","model":"coding-fast","slug":"hub"}`},
		{func() error { return c.SetSettings(ctx, "hub", RunSettings{Effort: &none}) }, "POST /settings", `{"effort":"","slug":"hub"}`},
		{func() error { return c.ReplyWith(ctx, "hub", "Go on.", 0, RunSettings{Model: &fast}) }, "POST /reply", `{"message":"Go on.","model":"coding-fast","slug":"hub"}`},
		{func() error { return c.ReplyWith(ctx, "hub", "Go on.", 35, RunSettings{}) }, "POST /reply", `{"message":"Go on.","slug":"hub","thread_budget_usd":35}`},
	} {
		if err := x.call(); err != nil {
			t.Fatalf("%s: %v", x.path, err)
		}
		got, _ := json.Marshal(f.body)
		if f.path != x.path || string(got) != x.body {
			t.Errorf("%s: sent %s %s", x.path, f.path, got)
		}
	}
	if !(RunSettings{}).Empty() || (RunSettings{Effort: &none}).Empty() {
		t.Error("Empty")
	}
}
