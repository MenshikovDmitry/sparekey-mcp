"""Browser test of the review step: the service page banner, the review
screen (reads and changes, presets, one Allow / Ask / Deny per path), the
button that flips from "Approve as suggested" to "Save rules", and a
proposed service going from Save and check to step 2. Runs against
testenv/uiserver (fake identity provider, dummy data; /__test/suggest adds
suggestions as an agent would); CI runs it on every push. Locally:
  go run ./testenv/uiserver &   # then
  python3 testenv/ui/review-test.py [base-url] [out-dir]
PW_CHROMIUM=/path/to/chromium picks a browser binary (CI uses Playwright's).
"""
import json, os, re, sys, urllib.request
from playwright.sync_api import sync_playwright

B = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:18081"
OUT = sys.argv[2] if len(sys.argv) > 2 else "out"
os.makedirs(OUT, exist_ok=True)
res = []
def ok(name, cond, extra=""): res.append(("PASS " if cond else "FAIL ") + name + ("" if cond else "  " + str(extra)))

def as_user(sub, email, name, groups=""):
    q = f"sub={sub}&email={email}&name={name}&groups={groups}"
    urllib.request.urlopen(urllib.request.Request(f"{B}/__test/as?{q}", method="POST")).read()

def launch(p):
    exe = os.environ.get("PW_CHROMIUM")
    if exe:
        return p.chromium.launch(executable_path=exe, args=["--no-sandbox", "--headless=new", "--no-zygote", "--single-process"])
    return p.chromium.launch()

with sync_playwright() as p:
    br = launch(p)
    errs, csp = [], []
    def page(phone=False):
        ctx = br.new_context(viewport={"width": 390, "height": 844} if phone else {"width": 1280, "height": 900},
                             device_scale_factor=2 if phone else 1, is_mobile=phone, has_touch=phone)
        pg = ctx.new_page()
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
        pg.on("dialog", lambda d: d.accept())
        return pg
    def shot(pg, name, full=True):
        pg.evaluate("{ const t = document.getElementById('toast'); if (t) t.hidden = true }")
        pg.screenshot(path=f"{OUT}/{name}.png", full_page=full)
    def call(pg, method, path, body=None):
        # Same-origin fetch from the page, so the session cookie goes along.
        return pg.evaluate("""async ([m, p, b]) => {
            const r = await fetch(p, { method: m, headers: { 'Content-Type': 'application/json' }, body: b == null ? undefined : JSON.stringify(b) });
            const t = await r.text(); try { return { status: r.status, body: JSON.parse(t) }; } catch { return { status: r.status, body: t }; } }""", [method, path, body])
    def row(pg, method, path):
        return (pg.locator(".rv-row")
                .filter(has=pg.locator(".meth", has_text=re.compile("^" + method + "$")))
                .filter(has=pg.locator(".rv-path", has_text=re.compile("^" + re.escape(path) + "$"))))
    def picked(pg, method, path):
        return row(pg, method, path).locator("input:checked").get_attribute("value")
    def rules_of(pg, sid):
        t = call(pg, "GET", f"/api/services/{sid}/tree")["body"]
        return {r["method"] + " " + r["pattern"]: r["effect"] for r in t["rules"]}, t["suggested"]

    as_user("b", "boss@example.com", "boss")
    pg = page()
    pg.goto(B)
    pg.click("a.sso")
    pg.wait_for_selector("#who:has-text('admin')", timeout=10000)

    # A service with five paths an agent asked for.
    svc = call(pg, "POST", "/api/services", {"name": "notes", "base_url": "https://notes.example.com", "auth_type": "bearer"})["body"]
    sid = svc["id"]
    paths = [
        {"method": "GET", "path": "/notes", "purpose": "read your notes to write the weekly summary"},
        {"method": "GET", "path": "/notes/{id}", "purpose": "open one note"},
        {"method": "POST", "path": "/notes", "purpose": "add the summary as a new note"},
        {"method": "PUT", "path": "/notes/{id}", "note": "replaces the whole note"},
        {"method": "DELETE", "path": "/notes/{id}", "purpose": "remove drafts it made"},
    ]
    r = call(pg, "POST", "/__test/suggest", {"service": "notes", "paths": paths})
    ok("test hook adds suggestions", r["status"] == 200, r)

    pg.goto(f"{B}/#/service/{sid}")
    pg.wait_for_selector("[data-tour=review-banner]", timeout=10000)
    ok("banner counts the waiting paths", "5 new paths waiting for you" in pg.inner_text("[data-tour=review-banner]"))
    ok("no suggestion table on the service page", pg.locator("text=Suggested endpoints").count() == 0)
    ok("no Declined recently", pg.locator("text=Declined recently").count() == 0)
    shot(pg, "review-1-banner")

    pg.click("[data-tour=review-banner] a:has-text('Review')")
    pg.wait_for_selector("[data-tour=review]", timeout=10000)
    ok("review has its own address", pg.url.endswith(f"#/service/{sid}/review"), pg.url)
    ok("not step 2 when opened from the banner", pg.locator("text=Step 2 of 2").count() == 0)
    ok("title names the agent", "Review what claude-code asked for" in pg.inner_text("h2"))
    groups = pg.locator(".rv-group")
    ok("two groups", groups.count() == 2, groups.count())
    ok("reads first, with both GETs", "Reads" in groups.nth(0).inner_text() and groups.nth(0).locator(".rv-row").count() == 2)
    ok("changes second, with three", "Changes" in groups.nth(1).inner_text() and groups.nth(1).locator(".rv-row").count() == 3)
    ok("reads preset to Allow", picked(pg, "GET", "/notes") == "allow" and picked(pg, "GET", "/notes/{id}") == "allow")
    ok("changes preset to Ask", all(picked(pg, m, pth) == "ask" for m, pth in [("POST", "/notes"), ("PUT", "/notes/{id}"), ("DELETE", "/notes/{id}")]))
    ok("DELETE is tagged", row(pg, "DELETE", "/notes/{id}").locator("text=deletes data").count() == 1)
    ok("no other row is tagged", pg.locator("text=deletes data").count() == 1)
    ok("agent's reason shown as its words", "Agent says: read your notes" in row(pg, "GET", "/notes").inner_text())
    ok("note stands in for a missing purpose", "replaces the whole note" in row(pg, "PUT", "/notes/{id}").inner_text())
    ok("params highlighted", row(pg, "GET", "/notes/{id}").locator(".param").count() == 1)
    btn = pg.locator("[data-tour=review-save]")
    ok("untouched: Approve as suggested", btn.inner_text() == "Approve as suggested", btn.inner_text())
    ok("summary of the presets", pg.inner_text("[data-tour=review-summary]") == "2 allowed, 3 ask you each time", pg.inner_text("[data-tour=review-summary]"))
    shot(pg, "review-2-presets")

    # Change three rows; flipping one back to its preset and away again.
    row(pg, "GET", "/notes/{id}").locator("label.c-ask").click()
    ok("after a change: Save rules", btn.inner_text() == "Save rules", btn.inner_text())
    row(pg, "GET", "/notes/{id}").locator("label.c-allow").click()
    ok("back to the presets: Approve as suggested again", btn.inner_text() == "Approve as suggested", btn.inner_text())
    row(pg, "GET", "/notes/{id}").locator("label.c-ask").click()
    row(pg, "PUT", "/notes/{id}").locator("label.c-allow").click()
    row(pg, "DELETE", "/notes/{id}").locator("label.c-deny").click()
    ok("live summary", pg.inner_text("[data-tour=review-summary]") == "2 allowed, 2 ask you each time, 1 denied", pg.inner_text("[data-tour=review-summary]"))
    # The segmented control works from the keyboard: arrows move the choice.
    row(pg, "POST", "/notes").locator("input[value=ask]").focus()
    pg.keyboard.press("ArrowRight")
    ok("arrow key moves the choice", picked(pg, "POST", "/notes") == "deny", picked(pg, "POST", "/notes"))
    pg.keyboard.press("ArrowLeft")
    ok("and back", picked(pg, "POST", "/notes") == "ask", picked(pg, "POST", "/notes"))
    shot(pg, "review-3-changed")

    btn.click()
    pg.wait_for_url(re.compile(re.escape(f"#/service/{sid}") + "$"), timeout=10000)
    pg.wait_for_selector("#toast:has-text('Saved')", timeout=10000)
    ok("toast sums it up", "2 allowed, 2 ask you each time, 1 denied" in pg.inner_text("#toast"), pg.inner_text("#toast"))
    rs, left = rules_of(pg, sid)
    want = {"GET /notes": "allow", "GET /notes/{id}": "ask", "POST /notes": "ask", "PUT /notes/{id}": "allow"}
    ok("rules saved as picked", rs == want, rs)
    ok("denied path left no rule and left the list", "DELETE /notes/{id}" not in rs and not left, (rs, left))
    pg.wait_for_selector("h2:has-text('notes')")
    ok("banner gone after saving", pg.locator("[data-tour=review-banner]").count() == 0)
    shot(pg, "review-4-saved")

    # Deny keeps nothing: the agent may ask again, and the banner is back.
    call(pg, "POST", "/__test/suggest", {"service": "notes", "paths": [{"method": "DELETE", "path": "/notes/{id}"}, {"method": "GET", "path": "/tags"}]})
    pg.goto(f"{B}/#/service/{sid}/review")
    pg.wait_for_selector("[data-tour=review]", timeout=10000)
    ok("a denied path can be suggested again", row(pg, "DELETE", "/notes/{id}").count() == 1)
    pg.click("button:has-text('Deny all')")
    pg.wait_for_url(re.compile(re.escape(f"#/service/{sid}") + "$"), timeout=10000)
    rs2, left = rules_of(pg, sid)
    ok("Deny all adds no rule and empties the list", rs2 == want and not left, (rs2, left))

    # A proposed service: Review and Deny only, then Save and check goes to step 2.
    for name in ("tasks", "junk"):
        call(pg, "POST", "/__test/suggest", {"proposal": {"name": name, "base_url": f"https://{name}.example.com/api", "auth_type": "bearer",
             "purpose": "keep the to-do list", "paths": [{"method": "GET", "path": "/tasks", "purpose": "read tasks"},
                                                         {"method": "DELETE", "path": "/tasks/{id}", "purpose": "clear done tasks"}]}})
    pg.goto(f"{B}/#/services")
    pg.wait_for_selector("text=Proposed by your agents", timeout=10000)
    prop = pg.locator("[data-tour=proposal]").filter(has_text="junk")
    ok("proposal has Review and Deny", prop.locator("button:has-text('Review')").count() == 1 and prop.locator("button:has-text('Deny')").count() == 1)
    ok("no Decline or Ignore on proposals", pg.locator("button:has-text('Decline'), button:has-text('Ignore')").count() == 0)
    shot(pg, "review-5-proposals")
    prop.locator("button:has-text('Deny')").click()
    pg.wait_for_selector("#toast:has-text('Denied junk')", timeout=10000)
    names = [x["name"] for x in call(pg, "GET", "/api/service-suggestions")["body"]]
    ok("denied proposal is gone", names == ["tasks"], names)

    pg.locator("[data-tour=proposal]").filter(has_text="tasks").locator("button:has-text('Review')").click()
    pg.wait_for_selector("h2:has-text('Add tasks')", timeout=10000)
    ok("add form says step 1", pg.locator("text=Step 1 of 2").count() == 1)
    ok("add form has no Approve as suggested", pg.locator("button:has-text('Approve as suggested')").count() == 0)
    shot(pg, "review-6-add-form")
    pg.fill("input[aria-label=Token]", "dummy-token-not-real-123")
    pg.click("button:has-text('Save and check')")
    pg.wait_for_selector("[data-tour=review]", timeout=10000)
    ok("Save and check goes on to step 2", pg.url.endswith("/review") and pg.locator("text=Step 2 of 2").count() == 1, pg.url)
    shot(pg, "review-7-step2")
    tid = pg.url.split("/")[-2]
    pg.click("[data-tour=review-save]")
    pg.wait_for_url(re.compile(re.escape(f"#/service/{tid}") + "$"), timeout=10000)
    rs3, _ = rules_of(pg, tid)
    ok("approve as suggested: read allowed, delete asks", rs3 == {"GET /tasks": "allow", "DELETE /tasks/{id}": "ask"}, rs3)

    # A key with its own list: "For <key> only" sits in the row menu.
    kid = call(pg, "POST", "/api/keys", {"name": "laptop"})["body"]["id"]
    call(pg, "PUT", f"/api/services/{sid}/rules", [{"method": "GET", "pattern": "/tags", "effect": "allow"}] +
         [{"method": k.split(" ")[0], "pattern": k.split(" ", 1)[1], "effect": v} for k, v in want.items()])
    call(pg, "POST", "/__test/suggest", {"service": "notes", "key_id": kid, "paths": [{"method": "GET", "path": "/tags", "purpose": "list tags"}]})
    pg.goto(f"{B}/#/service/{sid}/review")
    pg.wait_for_selector("[data-tour=review]", timeout=10000)
    r = row(pg, "GET", "/tags")
    ok("only that row has a menu", pg.locator("details.rv-menu").count() == 1 and r.locator("details.rv-menu").count() == 1)
    r.locator("details.rv-menu summary").click()
    ok("row menu offers the key", r.locator("button:has-text('For laptop only')").is_visible())
    shot(pg, "review-11-row-menu")
    r.locator("button:has-text('For laptop only')").click()
    ok("key choice shows on the row", r.locator(".chip.c").is_visible() and r.locator("input:checked").count() == 0)
    ok("key choice counts as a change", pg.inner_text("[data-tour=review-save]") == "Save rules")
    pg.click("[data-tour=review-save]")
    pg.wait_for_url(re.compile(re.escape(f"#/service/{sid}") + "$"), timeout=10000)
    ka = json.dumps(call(pg, "GET", f"/api/services/{sid}/keys")["body"])
    ok("saved on the key's own list", "/tags" in ka, ka[:400])

    # Phone: rows are cards, the bar is pinned to the bottom of the screen.
    call(pg, "POST", "/__test/suggest", {"service": "notes", "paths": paths})
    ph = page(phone=True)
    ph.context.add_cookies(pg.context.cookies())
    ph.goto(f"{B}/#/service/{sid}/review")
    ph.wait_for_selector("[data-tour=review]", timeout=10000)
    bar = ph.locator(".rv-bar").bounding_box()
    ok("phone: save bar visible without scrolling", bar and bar["y"] + bar["height"] <= 844 + 1, bar)
    seg = row(ph, "GET", "/notes").locator(".choice").bounding_box()
    ok("phone: choice spans the card", seg and seg["width"] > 300, seg)
    shot(ph, "review-8-phone", full=False)
    shot(ph, "review-9-phone-full")
    ph.goto(f"{B}/#/service/{sid}")
    ph.wait_for_selector("[data-tour=review-banner]", timeout=10000)
    shot(ph, "review-10-phone-banner", full=False)

    ok("no page errors", not errs, errs)
    ok("no CSP violations", not csp, csp)
    br.close()

print("\n".join(res))
sys.exit(1 if any(r.startswith("FAIL") for r in res) else 0)
