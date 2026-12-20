package main

import (
	"strings"
	"testing"
)

// The research workflow writes a "has questions" notice when a project
// pauses for answers, then one a day until they come, and a "ready"
// notice when the research finishes. One project, one turn: only its
// newest notice can be the operator's; the earlier questions are
// superseded, shown dimmed and without the marker.

func TestInbox_OnlyTheLatestQuestionNoticeIsYourTurn(t *testing.T) {
	srv, wf := inboxServer(t)
	// Yesterday's reminder for SCIM: same project, same title, older.
	earlier := "00_Inbox/2026-12-14-research-scim.md"
	writeAged(t, wf.root, earlier, "---\ntype: capture\ntitle: \"Research has questions: SCIM\"\ncategory: task\nsource: research-runner\nproject_resolved: scim\npriority: med\nstatus: open\n---\n\n# Research has questions: SCIM\n", 3*day)
	// Cedar asked, then its research came ready: the question is moot.
	moot := "00_Inbox/2026-12-05-research-cedar.md"
	writeAged(t, wf.root, moot, "---\ntype: capture\ntitle: \"Research has questions: Cedar\"\ncategory: task\nsource: research-runner\nproject_resolved: cedar\npriority: med\nstatus: open\n---\n\n# Research has questions: Cedar\n", 12*day)

	rows := rowsPart(t, inboxPage(t, srv, "?view=notices"))
	const turn = `<span class="turn">your turn: questions</span>`
	latest := between(t, rows, `<li id="`+captureRowID(capNotice)+`"`, "</li>")
	if !strings.Contains(latest, turn) || strings.Contains(latest, "superseded") {
		t.Errorf("the latest question notice isn't the operator's turn:\n%s", latest)
	}
	for name, path := range map[string]string{"yesterday's reminder": earlier, "a question its ready notice answered": moot} {
		row := between(t, rows, `<li id="`+captureRowID(path)+`"`, "</li>")
		if strings.Contains(row, turn) {
			t.Errorf("%s is still marked your turn:\n%s", name, row)
		}
		if !strings.Contains(row, ` dim superseded"`) || !strings.Contains(row, `<span class="state">superseded</span>`) {
			t.Errorf("%s isn't shown as superseded:\n%s", name, row)
		}
	}
	if n := strings.Count(rows, turn); n != 1 {
		t.Errorf("your turn appears %d times, want 1", n)
	}
}

func TestInbox_SupersedingSurvivesTheFilter(t *testing.T) {
	srv, wf := inboxServer(t)
	earlier := "00_Inbox/2026-12-14-research-scim-again.md"
	writeAged(t, wf.root, earlier, "---\ntype: capture\ntitle: \"Research has questions: SCIM (again)\"\ncategory: task\nsource: research-runner\nproject_resolved: scim\npriority: med\nstatus: open\n---\n\n# Research has questions: SCIM (again)\n", 3*day)
	// The filter hides the newest notice; the earlier one stays superseded.
	rows := rowsPart(t, inboxPage(t, srv, "?view=notices&q=again"))
	if strings.Contains(rows, "your turn") || !strings.Contains(rows, "superseded") {
		t.Errorf("filtering away the latest notice revived an earlier one:\n%s", rows)
	}
}
