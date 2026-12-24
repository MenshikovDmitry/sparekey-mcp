"""Browser test of the first-run tour and the Getting started checklist.
Runs against testenv/uiserver (fake identity provider, dummy data); CI runs
it on every push. Locally:
  go run ./testenv/uiserver &   # then
  python3 testenv/ui/tour-test.py [base-url] [out-dir]
Set CHROMIUM to use a Chromium binary other than Playwright's own.
"""
import os, sys, urllib.request
from playwright.sync_api import sync_playwright

B = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:18081"
OUT = sys.argv[2] if len(sys.argv) > 2 else "out"
os.makedirs(OUT, exist_ok=True)
res = []
def ok(name, cond, extra=""): res.append(("PASS " if cond else "FAIL ") + name + ("" if cond else "  " + str(extra)))

def as_user(sub, email, name, groups=""):
    q = f"sub={sub}&email={email}&name={name}&groups={groups}"
    urllib.request.urlopen(urllib.request.Request(f"{B}/__test/as?{q}", method="POST")).read()

CARD = ".tour-card"
def title(pg): return pg.inner_text(f"{CARD} h3")

with sync_playwright() as p:
    exe = os.environ.get("CHROMIUM")
    br = p.chromium.launch(executable_path=exe, args=["--no-sandbox"] if exe else [])
    errs, csp = [], []
    def page(w=1280, hgt=900, motion="no-preference"):
        ctx = br.new_context(viewport={"width": w, "height": hgt}, reduced_motion=motion)
        pg = ctx.new_page()
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
        pg.on("dialog", lambda d: d.accept())
        return pg
    def shot(pg, name, full=False):
        pg.wait_for_timeout(300)  # let the spotlight settle
        pg.screenshot(path=f"{OUT}/{name}.png", full_page=full)

    # a first-time admin: the tour starts by itself on Services
    as_user("b", "boss@example.com", "boss")
    pg = page()
    pg.goto(B)
    pg.click("a.sso")
    pg.wait_for_selector(CARD, timeout=10000)
    ok("tour starts on first visit", pg.is_visible(CARD))
    ok("tour is a labelled dialog", pg.get_attribute(CARD, "role") == "dialog" and pg.get_attribute(CARD, "aria-labelledby") == "tour-title")
    ok("step 1 is Services", "APIs" in title(pg), title(pg))
    ok("page behind is inert", pg.evaluate("document.getElementById('main').inert && document.querySelector('header').inert"))
    ok("Next has focus", pg.evaluate("document.activeElement.textContent") == "Next")
    shot(pg, "tour-1-services")
    titles = [title(pg)]
    for n in range(2, 6):
        pg.keyboard.press("Enter")
        pg.wait_for_function(f"document.querySelector('{CARD} .tour-n').textContent.startsWith('{n} ')")
        titles.append(title(pg))
        shot(pg, f"tour-{n}")
    ok("five steps, Enter moves on", len(set(titles)) == 5, titles)
    ok("last step offers Connect an agent", pg.is_visible(f"{CARD} button:has-text('Connect an agent')"))
    ok("last step offers Add a service myself", pg.is_visible(f"{CARD} button:has-text('Add a service myself')"))
    pg.keyboard.press("ArrowLeft")
    ok("Back goes one step back", title(pg) == titles[3], title(pg))
    pg.wait_for_timeout(400)  # the spotlight glides between items
    hole = pg.locator(".tour-hole").bounding_box()
    link = pg.locator("nav > a[href='#/audit']").bounding_box()
    ok("spotlight rings the Audit log link", hole and link and abs(hole["x"] + 5 - link["x"]) < 2 and abs(hole["width"] - 10 - link["width"]) < 2, (hole, link))
    pg.keyboard.press("Escape")
    ok("Esc skips the tour", pg.locator(CARD).count() == 0)
    ok("page is usable again", not pg.evaluate("document.getElementById('main').inert"))
    pg.wait_for_selector("#toast:has-text('Replay it any time')")
    ok("skip says where to replay", pg.is_visible("#toast:has-text('from Tour')"))

    pg.reload()
    pg.wait_for_selector("#getting-started", timeout=10000)
    pg.wait_for_timeout(500)
    ok("skipped tour stays skipped after reload", pg.locator(CARD).count() == 0)
    ok("checklist shows three steps", pg.locator("#getting-started .gs-step").count() == 3)
    ok("first step is current", pg.locator("#getting-started .gs-step.now b").inner_text() == "Connect an agent")
    shot(pg, "tour-6-checklist", full=True)

    # replay from the nav, finish on Connect an agent
    pg.click("nav .tourbtn.wide")
    pg.wait_for_selector(CARD)
    ok("Tour in the nav replays it", "APIs" in title(pg))
    for _ in range(4): pg.keyboard.press("ArrowRight")
    ok("arrow keys move through it", pg.is_visible(f"{CARD} button:has-text('Connect an agent')"))
    pg.click(f"{CARD} button:has-text('Connect an agent')")
    pg.wait_for_selector("input[aria-label='Key name']")
    pg.wait_for_timeout(300)
    ok("Connect an agent opens Access", pg.url.endswith("#/access"))
    ok("key name is ready to type", pg.evaluate("document.activeElement.getAttribute('aria-label')") == "Key name"
       and pg.input_value("input[aria-label='Key name']") == "my-agent")
    ok("Access says what Create key gives", pg.is_visible("#connect-hint"))
    shot(pg, "tour-7-access")
    pg.click("button:has-text('Create key')")
    pg.wait_for_selector("text=Copy this key now")
    pg.goto(B + "/#/services")
    pg.wait_for_selector("#getting-started .gs-step.done")
    ok("checklist ticks the agent step", pg.locator("#getting-started .gs-step.done b").inner_text() == "Connect an agent")
    ok("checklist moves on to Add an API", pg.locator("#getting-started .gs-step.now b").inner_text() == "Add an API")
    ok("checklist offers a prompt to copy", pg.is_visible("#getting-started .gs-prompt code"))
    shot(pg, "tour-8-checklist-step2", full=True)
    pg.click("#getting-started button:has-text('Hide')")
    pg.reload()
    pg.wait_for_selector("h2:has-text('Services')")
    ok("Hide keeps the checklist hidden", pg.locator("#getting-started").count() == 0)

    # phone: replay from More, the card is a bottom sheet, More opens for step 4
    ph = page(390, 844, motion="reduce")
    ph.goto(B)
    ph.click("a.sso")
    ph.wait_for_selector("h2:has-text('Services')", timeout=10000)
    ph.wait_for_timeout(500)
    ok("no auto tour once there is a key", ph.locator(CARD).count() == 0)
    ph.click("#more > summary")
    ph.click("#more .tourbtn")
    ph.wait_for_selector(CARD)
    ok("Show tour in More replays it", "APIs" in title(ph))
    ok("phone card is a bottom sheet", "sheet" in ph.get_attribute(CARD, "class"))
    box = ph.locator(CARD).bounding_box()
    ok("bottom sheet fits the screen", box["x"] >= 0 and box["x"] + box["width"] <= 390 and box["y"] + box["height"] <= 844, box)
    shot(ph, "tour-phone-1")
    for _ in range(3): ph.click(f"{CARD} button:has-text('Next')")
    ok("step 4 opens More", ph.evaluate("document.getElementById('more').open"))
    ph.wait_for_timeout(300)
    hole = ph.locator(".tour-hole").bounding_box()
    row = ph.locator("#more .menu a[href='#/audit']").bounding_box()
    ok("spotlight rings Audit log inside More", hole and row and abs(hole["y"] + 5 - row["y"]) < 2, (hole, row))
    shot(ph, "tour-phone-4-more")
    ph.click(f"{CARD} button:has-text('Next')")
    ok("More closes again after step 4", not ph.evaluate("document.getElementById('more').open"))
    shot(ph, "tour-phone-5")
    ph.click(f"{CARD} button:has-text('Skip tour')")
    ok("phone skip names More", ph.is_visible("#toast:has-text('More')"))
    ok("no sideways scroll on phone", ph.evaluate("document.documentElement.scrollWidth <= innerWidth"))

    # a new user arriving on a deep link: no tour there, it waits for a plain visit
    pg.goto(B + "/#/users")
    pg.wait_for_selector("button:has-text('Make an invite link')", timeout=10000)
    pg.click("button:has-text('Make an invite link')")
    pg.wait_for_selector("input[aria-label='Invite link']")
    link = pg.input_value("input[aria-label='Invite link']")
    as_user("f", "friend@example.org", "friend")
    fr = page()
    fr.goto(link)
    fr.wait_for_selector(CARD, timeout=10000)
    ok("invited user gets the tour too", "APIs" in title(fr))
    fr.keyboard.press("Escape")
    as_user("g", "third@example.org", "third")
    pg.goto(B + "/#/users")
    pg.wait_for_selector("button:has-text('Make an invite link')")
    pg.click("button:has-text('Make an invite link')")
    for _ in range(50):
        link2 = pg.input_value("input[aria-label='Invite link']")
        if link2 != link: break
        pg.wait_for_timeout(100)
    th = page()
    th.goto(link2)
    th.wait_for_selector("#who:has-text('third')", timeout=10000)
    th.evaluate("location.hash = '#/audit'")
    th.reload()
    th.wait_for_selector("h2:has-text('Audit')", timeout=10000)
    th.wait_for_timeout(600)
    ok("no tour on a deep link", th.locator(CARD).count() == 0)
    th.goto(B + "/#/services")
    th.reload()
    th.wait_for_selector(CARD, timeout=10000)
    ok("tour waits for a plain visit", "APIs" in title(th))
    th.evaluate("location.hash = '#/usage'")
    th.wait_for_selector("h2:has-text('Usage')", timeout=10000)
    ok("going to another page ends the tour", th.locator(CARD).count() == 0 and not th.evaluate("document.getElementById('main').inert"))

    ok("no page errors", not errs, errs)
    ok("no CSP violations", not csp, csp)
    br.close()

print("\n".join(res))
sys.exit(1 if any(r.startswith("FAIL") for r in res) else 0)
