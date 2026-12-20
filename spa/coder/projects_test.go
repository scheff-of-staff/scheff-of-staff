package coder

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestCatalog_ReadsReposStacksAndHealth(t *testing.T) {
	f := &fake{reply: `{"repos":[{"name":"acme/alpha","base":"main","check":["make check"],"allow":["go test"],"source":"settings"},
		{"name":"acme/made","base":"main","check":["make check"],"source":"created"}]}`}
	c := New(f.server(t).URL, "dash")
	ctx := context.Background()
	repos, err := c.Repos(ctx)
	if err != nil || f.path != "GET /repos" || f.token != "dash" {
		t.Fatalf("repos: %v %q %q", err, f.path, f.token)
	}
	if len(repos) != 2 || repos[0].Name != "acme/alpha" || repos[0].Allow[0] != "go test" || repos[1].Source != "created" {
		t.Fatalf("repos = %+v", repos)
	}

	f.reply = `{"stacks":[{"id":"go","label":"Go","check":["make check"],"allow":["go test","go vet"],"note":"Go, standard library first."},
		{"id":"site","label":"Static site","check":["make check"],"allow":["node --check"],"note":"A static site."}]}`
	stacks, err := c.Stacks(ctx)
	if err != nil || f.path != "GET /stacks" || len(stacks) != 2 || stacks[0].ID != "go" || stacks[0].Note == "" || stacks[1].Label != "Static site" {
		t.Fatalf("stacks: %+v %v %q", stacks, err, f.path)
	}

	f.reply = `{"ok":true,"version":"0.5.0","running":[],"pending":0,"repos":2,"projects":"off: the maker App is not configured"}`
	h, err := c.Health(ctx)
	if err != nil || f.path != "GET /healthz" || h.Version != "0.5.0" || h.Repos != 2 || h.Projects != "off: the maker App is not configured" {
		t.Fatalf("health: %+v %v %q", h, err, f.path)
	}
	// A service older than 0.5.0 says nothing about projects.
	f.reply = `{"ok":true,"version":"0.4.1"}`
	if h, err = c.Health(ctx); err != nil || h.Projects != "" {
		t.Fatalf("old health: %+v %v", h, err)
	}
}

func TestCreateProject_SendsTheFormAndReadsTheSteps(t *testing.T) {
	f := &fake{code: 201, reply: `{"repo":"acme/tide","url":"https://github.com/acme/tide","base":"main","complete":true,"slug":"tide-first-task",
		"steps":[{"name":"reach","state":"done","note":"the coding App reaches acme"},{"name":"task","state":"done","note":"proposed tide-first-task; it waits for Approve"}]}`}
	c := New(f.server(t).URL, "dash")
	res, err := c.CreateProject(context.Background(), Project{Name: "tide", Description: "Tide tables.", ClaudeMD: "# tide\n", Stack: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if f.path != "POST /projects" || f.token != "dash" {
		t.Fatalf("sent %q %q", f.path, f.token)
	}
	got, _ := json.Marshal(f.body)
	// No first task: its keys are left out, so the service's defaults apply.
	if want := `{"claude_md":"# tide\n","description":"Tide tables.","name":"tide","stack":"go"}`; string(got) != want {
		t.Fatalf("body = %s", got)
	}
	if res.Repo != "acme/tide" || res.URL != "https://github.com/acme/tide" || !res.Complete || res.Slug != "tide-first-task" || len(res.Steps) != 2 || res.Steps[1].Note == "" {
		t.Fatalf("result = %+v", res)
	}

	f.code, f.reply = 201, `{"repo":"acme/tide","base":"main","complete":true,"steps":[]}`
	_, err = c.CreateProject(context.Background(), Project{Name: "tide", Description: "Tide tables.", ClaudeMD: "# tide", Stack: "go", FirstTaskTitle: "tide: first task", FirstTask: "Build the first screen, please."})
	if err != nil {
		t.Fatal(err)
	}
	if fb := f.body; fb["first_task_title"] != "tide: first task" || fb["first_task"] != "Build the first screen, please." {
		t.Fatalf("first task not sent: %v", fb)
	}
}

func TestCreateProject_AStoppedProjectKeepsItsSteps(t *testing.T) {
	f := &fake{}
	c := New(f.server(t).URL, "dash")
	ctx := context.Background()
	p := Project{Name: "tide", Description: "Tide tables.", ClaudeMD: "# tide", Stack: "go"}

	f.code, f.reply = 502, `{"error":"protect failed: GitHub refused to protect main: 403 Resource not accessible by integration","repo":"acme/tide",
		"url":"https://github.com/acme/tide","base":"main","complete":false,
		"steps":[{"name":"reach","state":"done"},{"name":"name","state":"done","note":"free"},{"name":"create","state":"done"},{"name":"files","state":"done","note":"6 written, 0 already there"},
		{"name":"protect","state":"failed","note":"GitHub refused to protect main"},{"name":"list","state":"pending"},{"name":"task","state":"pending"}]}`
	_, err := c.CreateProject(ctx, p)
	var st *ProjectStopped
	if !errors.As(err, &st) || st.Taken || st.Result.Repo != "acme/tide" || st.Result.URL == "" || len(st.Result.Steps) != 7 || st.Result.Steps[4].State != "failed" || st.Result.Complete {
		t.Fatalf("502 = %v (%+v)", err, st)
	}
	if st.Reason != "protect failed: GitHub refused to protect main: 403 Resource not accessible by integration" {
		t.Fatalf("reason = %q", st.Reason)
	}

	f.code, f.reply = 409, `{"error":"a repository by that name exists already and the service didn't make it","repo":"acme/tide","complete":false,
		"steps":[{"name":"reach","state":"done"},{"name":"name","state":"failed","note":"a repository by that name exists already and the service didn't make it"}]}`
	_, err = c.CreateProject(ctx, p)
	if !errors.As(err, &st) || !st.Taken || len(st.Result.Steps) != 2 || st.Result.Steps[1].State != "failed" {
		t.Fatalf("409 = %v (%+v)", err, st)
	}

	// A refusal of the form or of new projects as a whole is a Refused,
	// like the other calls.
	var r *Refused
	f.code, f.reply = 503, `{"error":"new projects are off: the maker App is not configured"}`
	if _, err = c.CreateProject(ctx, p); !errors.As(err, &r) || r.Reason != "new projects are off: the maker App is not configured" {
		t.Fatalf("503 = %v", err)
	}
	f.code, f.reply = 400, `{"error":"stack is one of go, node, python, site"}`
	if _, err = c.CreateProject(ctx, p); !errors.As(err, &r) || r.Reason != "stack is one of go, node, python, site" {
		t.Fatalf("400 = %v", err)
	}
	// A 502 without the service's shape is still an answer, not a crash.
	f.code, f.reply = 502, `<html>bad gateway</html>`
	if _, err = c.CreateProject(ctx, p); err == nil || errors.As(err, &st) {
		t.Fatalf("plain 502 = %v", err)
	}
	f.code, f.reply = 500, `{"error":"could not create the project"}`
	if _, err = c.CreateProject(ctx, p); err == nil || err.Error() != "the coding service answered HTTP 500" {
		t.Fatalf("500 = %v", err)
	}
}
