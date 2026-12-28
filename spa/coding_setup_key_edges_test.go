package main

// The key card's edges: the bounds on what is sent, line ends, sentences
// that end once, GitHub's word on a deploy's key it couldn't be asked
// about, an older service behind the way back, and what the log keeps
// of a refusal.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMakerKey_TheBoundsAreTheFormsAndTheKeys(t *testing.T) {
	f := keysFake(makerStatus080(nil))
	f.answer(200, keyChecked)
	srv := keysServer(t, f, gateOn)
	for _, tc := range []struct {
		name string
		form url.Values
	}{
		// Inside the form's bound, but more text than a key file holds.
		{"a long paste", keyStep("check", "pem", strings.Repeat("A", 13<<10))},
		// A short paste in a request larger than a key change needs.
		{"a large form", keyStep("check", "pem", keyPaste, "pad", strings.Repeat("B", 20<<10))},
	} {
		_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", tc.form, keyLogin, nil)
		mustContain(t, frag, `class="form-result err"`, `more than a key file holds`)
	}
	if calls := f.keyCalls(); len(calls) != 0 {
		t.Fatalf("the service was asked: %+v", calls)
	}
}

func TestMakerKey_TheKeyGoesOnWithAFilesLineEnds(t *testing.T) {
	// Browsers send a text box's lines with CRLF.
	f := keysFake(makerStatus080(nil))
	f.answer(200, keyChecked)
	srv := keysServer(t, f, gateOn)
	asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", keyStep("check", "pem", "\r\nline one\r\nline two\r\n\r\n"), keyLogin, nil)
	calls := f.keyCalls()
	if len(calls) != 1 || calls[0].Body["pem"] != "line one\nline two" {
		t.Fatalf("the service was sent %+v", calls)
	}
}

func TestMakerKey_SentencesEndOnce(t *testing.T) {
	f := keysFake(makerStatus080(func(m map[string]any) {
		m["history"] = []map[string]any{{"at": "2026-12-27T13:50:00Z", "action": "refused", "by": keyLogin, "app": "7",
			"fingerprint": keyFpOld, "ok": false, "reason": "GitHub says this key is another App's."}}
	}))
	srv := keysServer(t, f, gateOn)
	page := operatorPage(t, srv.URL+"/coding/setup")
	mustContain(t, page, `: GitHub says this key is another App&#39;s. · op@example.com</li>`)
	if strings.Contains(page, `App&#39;s..`) {
		t.Fatal("a sentence ends twice")
	}
}

func TestMakerKey_ADeployKeyGitHubCouldntBeAskedAbout(t *testing.T) {
	held := `"held":[{"role":"deploy","fingerprint":"` + keyFpDeploy + `","accepted":false,"dropped":false,"error":"github: POST /app/installations: timeout"}],`
	f := keysFake(makerStatus080(pastedInUse))
	f.setCheck(200, strings.Replace(makerAgrees, `"notes":`, held+`"notes":`, 1))
	srv := keysServer(t, f, gateOn)

	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-check", url.Values{}, keyLogin, nil)
	mustContain(t, frag, `The deploy&#39;s key (`+keyFpDeploy+`) couldn&#39;t be checked: github: POST /app/installations: timeout.`)
	if strings.Contains(frag, `GitHub refuses the deploy&#39;s key`) {
		t.Fatal("a key GitHub couldn't be asked about is called refused")
	}

	_, frag = asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
	mustContain(t, frag, `class="cs-check warn"`, `GitHub couldn&#39;t be asked about the deploy&#39;s key.`,
		`The service couldn&#39;t check it: github: POST /app/installations: timeout. Going back uses it (`+keyFpDeploy+`) all the same.`, `>Go back anyway</button>`)
}

func TestMakerKey_GoingBackNeedsAServiceThatKeepsKeys(t *testing.T) {
	// A service older than 0.8.0 has no key_writes: nothing pasted can be
	// in use, and the page says what the service needs.
	f := keysFake(`{"on":true,"app_id":"7","installation_id":"77","owner":"my-org","key":"set","created":1}`)
	srv := keysServer(t, f, gateOn)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
	mustContain(t, frag, `class="form-result err"`, `needs scheff-coder 0.8.0 or later`)
	if f.checks() != 0 || len(f.keyCalls()) != 0 {
		t.Fatalf("the service was asked: %d checks, calls %+v", f.checks(), f.keyCalls())
	}
}

func TestMakerKey_TheLogKeepsARefusalsStatusNotItsWords(t *testing.T) {
	f := keysFake(makerStatus080(nil))
	f.answer(422, errorJSON("GitHub didn't accept this key for App 7: words-only-the-page-shows"))
	srv := keysServer(t, f, gateOn)
	logs := dashboardLog(t)
	_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key", keyStep("check", "pem", keyPaste), keyLogin, nil)
	mustContain(t, frag, `words-only-the-page-shows`)
	if got := logs.String(); !strings.Contains(got, "check refused (Unprocessable Entity)") || strings.Contains(got, "words-only-the-page-shows") {
		t.Fatalf("log: %s", got)
	}
}

func TestMakerKey_GoingBackAnywayIsNotThePrimaryAction(t *testing.T) {
	// Orange is for the step the page recommends: going back to a key
	// GitHub takes. When it refuses that key, or there is none, going back
	// is still offered, as a secondary button.
	deployHeld := func(accepted string) string {
		return `"held":[{"role":"deploy","fingerprint":"` + keyFpDeploy + `",` + accepted + `,"dropped":false}],`
	}
	for _, tc := range []struct {
		name   string
		edit   func(m map[string]any)
		held   string
		button string
	}{
		{"GitHub takes it", nil, deployHeld(`"accepted":true`), `<button type="submit">Go back to the deploy&#39;s key</button>`},
		{"GitHub refuses it", nil, deployHeld(`"accepted":false`), `<button type="submit" class="cs-secondary">Go back anyway</button>`},
		{"GitHub couldn't be asked", nil, deployHeld(`"accepted":false,"error":"timeout"`), `<button type="submit" class="cs-secondary">Go back anyway</button>`},
		{"no deploy key", func(m map[string]any) { m["deploy_fingerprint"] = "" }, `"held":[],`, `<button type="submit" class="cs-secondary">Go back anyway</button>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := keysFake(makerStatus080(func(m map[string]any) {
				pastedInUse(m)
				if tc.edit != nil {
					tc.edit(m)
				}
			}))
			f.setCheck(200, strings.Replace(makerAgrees, `"notes":`, tc.held+`"notes":`, 1))
			srv := keysServer(t, f, gateOn)
			_, frag := asOperator(t, http.MethodPost, srv.URL+"/api/coding/maker-key/remove", keyStep("check"), keyLogin, nil)
			mustContain(t, frag, tc.button)
		})
	}
}
