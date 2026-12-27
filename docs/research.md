# Research — operator guide

How to use the research network day to day. For *why* it's built this
way, see [research-network.md](research-network.md). For the service
internals, see the
[forager](https://github.com/scheff-of-staff/scheff-forager) and
[scheff-runner](https://github.com/scheff-of-staff/scheff-runner) READMEs.

## What it does

You ask a question. A few minutes later you have a project with:

- a **report** (`report.md`) with numbered citations and a References
  list built from the sources that were actually read,
- **findings**, one file each, classified `relevant`, `complementary`,
  `spurious-noted` or `irrelevant`, with a confidence level and source
  links,
- an **independent review**: a validator checks every finding against
  the sources it cites, marks it `validated`, `disputed` or `rejected`
  with notes, lists gaps, and scores the whole set out of 10. Standard
  and deep runs then revise the findings from that feedback,
- a **Log** recording each stage, the number of sources, and the cost.

The report is also published into OpenWebUI, so you can attach it to
any chat.

```
 you ──▶ email / SPA form / chat tool
            │
            ▼
     n8n creates 04_Projects/<slug>.md   (research_status: requested)
            │  nudge
            ▼
     scheff-runner ── plan queries (cheap model)
            │       ── unclear request? ask you first (awaiting-input → /questions)
            │       ── gather via forager (Tavily search, fetch, score)
            │       ── synthesize findings + report (claude-best)
            │       ── validate each finding vs its sources ⇄ revise
            │       ── still disputed after the rounds? ask you (awaiting-input)
            │       ── reporter writes the final report from reviewed findings
            ▼
     04_Projects/<slug>/research/{report.md, findings/*.md}   (done)
            │
            ▼  every 10 min
     n8n: Inbox capture "Research ready: …"  +  report.md ──▶ OpenWebUI "Scheff Research" knowledge
```

## Starting research

All three ways create exactly the same kind of project.

**1. Email** `yourname+research@gmail.com` (the Gmail filter labels
it `Scheff/Research`; intake polls every 5 minutes).

- **Subject** becomes the title. Put `[brief]`, `[standard]` or
  `[deep]` anywhere in it to set the depth (default: standard).
- **Body** is the request: the question, the angle you care about,
  what to include or avoid. A sentence or two is enough; more helps.
- **URLs in the body** become seed sources (up to 20).
- A line `budget: $5` overrides the default budget.
- A line `validate: no` skips the independent review for this project.

**2. SPA** → **Projects → + New → Research**. Title, request, depth,
optional budget cap, an **Independent review** checkbox (on by
default), optional seed URLs (one per line). Creates the
project instantly and links to it.

**3. OpenWebUI chat**, using the **Start Research** tool. Enable it in
the chat with **+**, pick `claude-best`, and say *"Use the Start
Research tool to start a brief research project titled … about …"*.
Limits: admin only, at most $3, brief or standard, 5 per day.

| Depth | Queries | Sources read | Findings | Review rounds | Default budget | Typical cost |
|---|---|---|---|---|---|---|
| brief | 3 | 6 | ≤5 | review only | $1 | ~$0.05 |
| standard | 5 | 12 | ≤10 | review + 1 revision | $3 | ~$0.15–0.25 |
| deep | 8 | 20 | ≤20 | review + up to 2 revisions | $8 | ~$0.40–0.60 |

Costs are estimates. R1 runs cost about $0.09 for standard, and the
validator adds a review call plus, when needed, a revision and a
re-review, all on `claude-best`.

### Skipping the review

The independent review is on by default and is the main quality
check, but it's optional. It's worth skipping for a quick look where
you'll read the sources yourself anyway. Skipping saves the review call
and any revision rounds, roughly half to two-thirds of a run's cost.

| Scope | How |
|---|---|
| one project, by email | add a line `validate: no` |
| one project, in the SPA | untick **Independent review** |
| one project, after the fact | set `validate: false` in its front matter before it runs |
| every project | `scheff_runner_validation: off` in your `settings.yml` ([operations](operations.md#your-settings-and-overrides)), `make deploy`, `make research-up` (`RUNNER_VALIDATION=off`) |

The chat tool always reviews. Unreviewed reports are labelled
**not reviewed** on the project page and in the report banner, with
the reason, so they can't be mistaken for reviewed ones.

### When the researcher has questions

The researcher can stop and ask you, at most twice per project:

- **Before gathering**, when the request is too ambiguous to research
  well (which network? since when? for what decision?). Up to 3
  questions; nothing has been spent on sources yet.
- **After the review rounds**, when the reviewer still disputes
  findings. Its objections become questions: tell it what you know or
  which way to lean.

The project shows `awaiting-input`; the dashboard says **N research
projects waiting for your answers**; an Inbox capture appears at once
and again each day while it waits. Answer on the **Questions** page
(`/questions`, also linked from the project page): one box per
question, up to 1000 characters each, a blank box lets the researcher
decide. **Send answers** and the project resumes within a couple of
minutes, without paying for planning or gathering again. Questions and
answers are kept in the project's `research/questions.md`.

A project waits until you answer; nothing times out. To stop it
asking, set `questions: no` in the project's front matter before it
runs, or turn questions off for every project with
`scheff_runner_questions: off` in your `settings.yml`, `make deploy`,
`make research-up`.

### How the report is written

The final report comes from a separate **reporter** pass that only
sees the *reviewed* findings: established ones stated plainly,
contested ones caveated, unreviewed ones flagged. Rejected findings
never reach it. The layout depends on depth:

| Depth | Sections |
|---|---|
| brief | Answer · Key points |
| standard | Summary · Key findings (Established / Contested) · Context · Open questions |
| deep | Summary · Key findings · Discussion · Counter-evidence and disagreements · What could not be verified · Open questions · Also noted |

The Validation section and References are added after the reporter,
built from the evidence. If the reporter is off or fails, the
researcher's draft report is used, and the report's front matter says
so (`written_by: researcher`).

## Watching it

- **Projects** page: each research project shows a
  `research · <state>` pill.
- **Project page**: the research panel shows state, depth,
  budget/spend and the request. The **Log** gets a line at each stage.
  The **Usage** section below it lists the project's runs, newest
  first, with what each cost; a run opens to its model calls (stage,
  model, tokens, duration, cost). It counts forager's scoring too, so
  it can be a little more than the budget's `spend_usd`
  ([operations](operations.md#usage-and-cost)).
- **Server**: `make research-logs` on the server.
- **Inbox**: within ~10 minutes of finishing, a capture appears:
  **Research ready: …** with the review score and a link to the
  report, or **Research needs attention: …** with the reason if it
  failed or hit its budget. It's linked to the project, so it also
  feeds the morning brief and the dashboard. Mark it done when you've
  read it. (The system has no email-send capability, by policy, so
  notifications stay inside Scheff.)

States: `requested` → `researching` → `reporting` → `validating` ⇄
`revising` → `done`. Or
`parked-budget` (spend hit the cap) / `failed` (the reason is in the
Log). The runner picks up a new project within 2 minutes, usually
within seconds thanks to the nudge, and a standard run takes about 1–3
minutes.

## Reading the results

**Start with the review.** The project page shows `reviewed N/10` with
how many findings were supported, disputed or rejected. The report
opens with the same banner and has a **Validation** section listing
every disputed or rejected finding with the reviewer's reason, plus the
gaps it found. *Rejected* means the cited sources don't back the claim:
don't rely on it. *Disputed* means the claim is partly backed but
overstated; read the note. Each finding file has a **Review** section
too. If the page says **not reviewed**, the report banner says why
(validator failure or budget).

- **Project page → Read the report →** opens `/report?slug=…`: a
  reading view with **Copy as Markdown** (paste into any doc or chat)
  and **Open in Chat ↗**.
- **Findings** are in the vault at
  `04_Projects/<slug>/research/findings/`. They're readable in
  Obsidian, and each one's front matter carries its classification,
  confidence and source URLs.
- **OpenWebUI**: within about 10 minutes of `done`, the report is in
  the **Scheff Research** knowledge collection. In a chat, type `#` and
  pick **Scheff Research** to search across all reports, or type part
  of the title and pick that one file (named **Research - <Title>.md**)
  to limit the chat to it.
  Use `claude-best` for anything you want reasoned through.

## When something goes wrong

Look at the project's **Log** first. Every failure names the stage.

| Symptom | Fix |
|---|---|
| email sent, no project appears | `make intake-status`: Research `new 0` means the email has no `Scheff/Research` label (the Gmail filter must match **To** your `+research` address); `failed` means research-create refused or was down; no recent poll means the **Intake Schedule** isn't Active in n8n |
| stuck on `requested` | runner not running: `make research-up` on the server |
| `failed at plan: … Invalid model name` | LiteLLM is missing an alias: `make restart-litellm` after a config change |
| `failed at gather: no usable sources` | add seed URLs, or check the Tavily key and forager logs |
| `failed` (any stage) | fix what the Log names, then open the project and press **Run again** |
| `failed`, and the Log says `interrupted at <stage>` or `interrupted while <state>` | the runner was updated, restarted or killed mid-run. Since runner 0.5.5 such a run ends `failed` instead of staying in its stage: press **Run again** once the runner is back. Answers already given are kept; `spend_usd` holds what was counted up to the last stage change |
| `parked-budget` | open the project, give it a higher budget (at most 100) and press **Run again** |
| Run again: "this research runner can't run a project again" | the runner is older than 0.5.5: bump its tag, `make deploy`, then `make research-up` on the server |
| a stopped project's page has no **Run again**, and names `RUNNER_ANSWER_TOKEN` | the dashboard has no token for the runner: check it with `make secrets` on the server, then `make deploy` and `make research-up` |
| a stopped project's page says it can't be queued again | it has spent 100, the most a budget can be: start a new research project |
| `awaiting-input` | the researcher has questions: answer them on the dashboard's **Questions** page |
| Questions page: "the research runner isn't answering" | runner not running: `make research-up` on the server |
| Questions page: "refused the dashboard's token" | `RUNNER_ANSWER_TOKEN` differs between the dashboard and the runner, or equals `RUNNER_TOKEN` (the runner ignores it then): `make secrets` on the server, then `make deploy` and `make research-up` |
| report never shows in OpenWebUI | **Research Publish** not Active, `OPENWEBUI_API_KEY` not set, or API keys disabled in OpenWebUI admin |
| `done` but **not reviewed** | the Log says why: `validation failed: …` (model error; re-run), `validation skipped: budget reached` (raise `budget_usd`, re-run), or `validation turned off …` (you opted out) |
| chat tool answers instead of starting research | the tool isn't enabled in that chat (no chip in the input box), or the model ignored it. Use `claude-best` |

**To run a stopped project again** (`failed` or `parked-budget`): fix
the cause, open the project on the dashboard and press **Run again** in
its research panel (scheff-runner 0.5.5 or later).

- The box beside the button is the project's budget. Leave it, or
  change it: more than 0 and at most 100, the limit for a new project.
- What the project spent before still counts. One that has spent its
  budget would stop again at once, so the page asks for a higher one
  and suggests a figure with as much room again.
- The new run starts within a couple of minutes, from planning. It
  keeps your answers to the researcher's questions as long as the
  earlier run's saved work exists (the housekeeper prunes it after 14
  days).
- The runner decides. If it says no (the project isn't stopped any
  more, the budget is too low), its reason shows beside the button and
  nothing changes.

Editing the project file by hand still works: set
`research_status: requested`, and raise `budget_usd` if it was spent.

## Operating it

| Task | Where | Command |
|---|---|---|
| start / restart forager + runner | server | `make research-up` |
| follow their logs | server | `make research-logs` |
| upgrade forager or runner | that repo, then the controller | release it (bump `VERSION`, push the `vX.Y.Z` tag), bump the tag in `env.j2` defaults, `make deploy`, then `make research-up` on the server (pulls the new tag). When both change, forager goes first or in the same `research-up`: runner 0.6.0 sends usage labels on each gather request, which forager accepts from 0.6.0. A run in flight when the runner restarts ends `failed` (interrupted); run it again from its page |
| first deploy after the image rename (forager → `ghcr.io/scheff-of-staff/scheff-forager`) | controller, in the forager repo | `make ship VERSION=0.5.1` **before** `make deploy`; the server only has the image under its old name, so research won't start until the new name is loaded |
| change the synthesis model | your `settings.yml` | `scheff_runner_research_model` (default `claude-best`), `make deploy`, `make research-up` |
| turn the reporter off | your `settings.yml` | `scheff_runner_reporter: off` (keeps the researcher's draft report; saves one call) |
| change the validator model | your `settings.yml` | `scheff_runner_validate_model` (default: same as research). A different model family, e.g. `openai-best`, gives a more independent review |
| change the cheap model | `config/litellm/config.yaml` | re-point `research-utility`, `make deploy`, `make restart-litellm` |
| check per-model spend | the dashboard, or LiteLLM admin | the project page's **Usage** section and *Projects → Usage and cost* read the gateway's log ([operations](operations.md#usage-and-cost)); per-call cost is also in each project's `spend_usd`; from scheff-runner 0.6.0 each call is tagged `project:<slug>` and `stage:<plan, clarify, synthesize, validate, revise, report>`, and a run's calls share the session `research/<slug>/<start time>`, so the Logs page groups them |
| let the housekeeper act (after reviewing its dry runs) | your `settings.yml` | `scheff_runner_housekeeper_dry_run: false`, `make deploy`, `make research-up` |

### Housekeeper

The runner tidies up after itself once a day (H0). It removes saved
work of projects paused for answers more than 14 days ago (a project
still waiting is marked `failed`, saying how to start over), and, once
a report is 3 days old, deletes findings the review called irrelevant
and folds the "noted" ones into an appendix at the end of the report.
It touches nothing else.

It starts as a **dry run**: the last line of the dashboard says what it
*would* do ("Housekeeper (dry run) · …: would remove 3 irrelevant
findings"). When that looks right, set
`scheff_runner_housekeeper_dry_run: false` in your `settings.yml`,
`make deploy`, `make research-up`. Other settings:
`scheff_runner_housekeeper_state_days` (14),
`scheff_runner_housekeeper_findings_after_days` (3),
`scheff_runner_housekeeper_every_hours` (24). Each project it changes
gets a line in its Log.

### n8n workflows involved

| Workflow | Trigger | Must be |
|---|---|---|
| Intake Schedule (`intake_schedule.json`; mail labelled `Scheff/Research` goes through scheff-intake to Research Create since P4d) | every 5 min | Active |
| Research Create (`research_create.json`) | webhook | Active |
| Research Publish (`research_publish.json`) | every 10 min | Active |

### Secrets involved

All in the secrets store on the server (`make secrets` lists them;
[secrets.md](secrets.md)): `FORAGER_RUNNER_TOKEN`, `FORAGER_WRITER_TOKEN`,
`FORAGER_READING_TOKEN`, `RUNNER_TOKEN`, `RUNNER_ANSWER_TOKEN` (the
dashboard's: questions, answers and **Run again**),
`N8N_RESEARCH_CREATE_WEBHOOK_TOKEN`, `TAVILY_API_KEY`,
`OPENWEBUI_API_KEY`. The OpenWebUI tool's **Token** valve holds a copy
of the research-create token: `make secrets-copy
NAME=N8N_RESEARCH_CREATE_WEBHOOK_TOKEN` on the controller puts it on the
clipboard to paste there (and again after rotating it).

## Current limits

- The validator only sees excerpts of the sources (up to ~3,000
  characters each). A claim supported further down a long page can be
  marked disputed. Its notes say what it couldn't find.
- The validator uses the same model as the researcher unless you set
  `scheff_runner_validate_model`. Same-family review is weaker at
  catching that model's own blind spots.
- Questions and answers happen on the dashboard only; asking by email
  comes with the channels gateway (C4).
- PDFs are found but their text isn't read.
- Forager's per-page scoring cost isn't counted against the budget,
  though from scheff-forager 0.6.0 those calls carry the project's
  usage labels, so the gateway's spend log attributes them.
- Sites behind JavaScript bot challenges may be unreadable even via
  Wayback. Add the content another way if a source matters.
