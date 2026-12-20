# Research network — demo scripts

Three demos for different audiences. Each has prep, steps with timing,
what to say, and a fallback. Live runs take 1–3 minutes, so every
script **starts a run first and fills the wait** with something else.

## Before any demo (10 min, the day before)

- [ ] Run one **standard** project end to end and leave it `done`. It's
      your fallback if the live run is slow or the venue Wi-Fi fails.
      Good topic: something the audience cares about, with a URL or two.
- [ ] Check the n8n workflows are **Active**: Research Import from
      GMail, Research Create, Research Publish.
- [ ] On the server, `make research-logs` shows both services
      listening. Then `Ctrl-C`.
- [ ] Check the fallback project's report is in OpenWebUI: type `#` in
      a chat and look for it.
- [ ] Open tabs: SPA **Projects**, the fallback project's **report**,
      OpenWebUI (new chat, model `claude-best`), Gmail compose.
- [ ] Pick a live topic that resolves well. Specific beats broad:
      *"How do e-ink displays achieve colour, and why is it slow?"*
      beats *"tell me about displays"*.

---

## Script A: "Email in, report out" (5 minutes, non-technical audience)

The pitch: *I ask a question the way I'd ask an assistant, and a few
minutes later I have a cited report I can read, share and keep using.*

| Time | Do | Say |
|---|---|---|
| 0:00 | Gmail: compose to `yourname+research@gmail.com`, subject `[standard] How do e-ink displays achieve colour?`, two lines of body, send | "This is the whole interface: an email. The tag sets how deep it goes." |
| 0:30 | SPA **Projects → + New → Research** (same topic, *brief*) → Start | "Or from my dashboard, if I'm already here. Same pipeline." Click the returned link. |
| 1:00 | Show the project page: `research · requested` → refresh → `researching` | "It's planning search queries now, then reading the web for me." |
| 1:30 | While it runs, open the **fallback** project's report | "Here's one from earlier. A second AI reviewed every claim against its sources: this banner shows the score, and the Validation section shows what it threw out and why." Scroll to Validation, then References. |
| 2:30 | Point at the Log on the fallback project | "Every step is logged: queries, sources, findings, and cost. That one cost about ten cents." |
| 3:30 | Back to the live project, refresh → `done` → **Read the report →** | "And that's the one we just asked for." |
| 4:15 | **Copy as Markdown** → paste into a doc or chat | "It's mine to reuse. It's plain Markdown in my own vault, not locked in a vendor's app." |

**Fallback:** if the live run hasn't finished by 3:30, stay on the
fallback report and say "this is what it'll look like in about a
minute". Come back at the end.

---

## Script B: "Research from chat, use it in chat" (6 minutes, ChatGPT users)

The pitch: *it plugs into the chat I already use, so research becomes
context I can talk to.*

| Time | Do | Say |
|---|---|---|
| 0:00 | OpenWebUI, new chat, model `claude-best`, **+** → enable **Start Research** (show the chip) | "I turn the research tool on for this chat only. It can't start research in any chat where I haven't switched it on." |
| 0:30 | Type: *Use the Start Research tool to start a brief research project titled "Heat pumps in cold climates" about how well air-source heat pumps work below −20 °C and what limits them.* | — |
| 1:00 | Show the status line and the reply with the slug | "It's queued: a separate agent does the work in the background, with a hard spending cap." |
| 1:30 | New chat, `#` → **Scheff Research** collection | "Meanwhile, everything I've researched before is a knowledge base." |
| 2:00 | Ask *"Across my research, what open questions keep coming up?"* | "It's answering from my reports, with citations back to them." |
| 3:00 | `#` → type part of the fallback project's name → pick that **file** | "Or just one project, when I want a focused conversation." |
| 3:30 | Ask *"Summarise this report's three strongest findings and the weakest evidence."* | — |
| 4:30 | SPA Projects → the heat-pump project, `done` → Read the report | "And the one I just asked for is ready. It'll appear in the chat knowledge base within ten minutes." |

**Fallback:** if the tool answers instead of starting research, say
"the model chose to answer directly, which is why it's opt-in" and use
the SPA form instead. Then check the chip and the model afterwards.

---

## Script C: "Under the hood" (10 minutes, technical audience)

The pitch: *small, separately deployable services; the vault is the
source of truth; the guardrails come from the architecture, not from
prompts.*

| Time | Do | Show / say |
|---|---|---|
| 0:00 | Start a **standard** run from the SPA form, then on the server: `make research-logs` | Watch `runner.start` → `forager.accept` → `forager.discover` → `forager.done` → `runner.done`. "Three services: n8n for intake, a Go runner that orchestrates, a Go gatherer. Each is its own repo and image." |
| 1:30 | Open `04_Projects/<slug>.md` in Obsidian (or `cat` on the server) | "The project file is the queue. `research_status: requested` is the job. No database, and a lost webhook can't strand a request, because the runner rescans every two minutes." |
| 3:00 | When `done`: `ls 04_Projects/<slug>/research/findings/` and open one | Front matter: `classification`, `confidence`, `source_urls`, `source_people`, `status: draft`. "Every finding must cite a source the runner actually supplied; anything citing a nonexistent source is dropped before it's written." |
| 4:30 | Open `report.md` and scroll to **Validation** | "A second, independent pass checked every finding against the excerpts it cites. Here's what it rejected and why, and the gaps it found. On standard depth the researcher had one chance to fix them. Citations and References are built from the evidence, not from model text." |
| 5:30 | Explain the write scope | "The runner can only write `04_Projects/<slug>.md` and that project's `research/` folder. That path check is the prompt-injection boundary, not the system prompt." |
| 6:30 | Demonstrate the address guard: on your workstation, run forager **without** `FORAGER_ALLOW_PRIVATE_FETCH`, gather with seed `http://127.0.0.1:8090/healthz` | `.errors` shows `blocked non-public address`. "Seeds come from email. Without this, an email could make the gatherer read my internal services into a report." |
| 8:00 | Budget parking: create a project with budget `0.01` | It lands in `parked-budget` with the reason in the Log. "Spend comes from LiteLLM's per-call cost and is checked before every model call." |
| 9:00 | `docs/research-network.md` §8 | Roadmap: validator (R2), levelled reporter with notifications (R3), interactive questions (R4), housekeeper (H0). |

**Fallback:** step 0:00's run *is* the demo. If it fails, the Log line
and `research-logs` output are a fine thing to walk through: they show
the failure reporting working.
