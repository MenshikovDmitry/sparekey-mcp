"""Browser test of the first run: the empty Services page, connecting an
agent (New key on Access) and the one-Save key editor. Runs against
testenv/uiserver (fake identity provider, dummy data); CI runs it on every
push. Locally:
  go run ./testenv/uiserver &   # then
  python3 testenv/ui/first-run-test.py [base-url] [out-dir]
PW_CHROMIUM may name a local Chromium binary.
"""
import datetime, os, sys, urllib.request
from playwright.sync_api import sync_playwright

B = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:18081"
OUT = sys.argv[2] if len(sys.argv) > 2 else "out"
os.makedirs(OUT, exist_ok=True)
res = []
def ok(name, cond, extra=""): res.append(("PASS " if cond else "FAIL ") + name + ("" if cond else "  " + str(extra)))

def as_user(sub, email, name, groups=""):
    q = f"sub={sub}&email={email}&name={name}&groups={groups}"
    urllib.request.urlopen(urllib.request.Request(f"{B}/__test/as?{q}", method="POST")).read()

with sync_playwright() as p:
    exe = os.environ.get("PW_CHROMIUM")
    errs, csp = [], []
    for name, vp in (("desktop", {"width": 1280, "height": 900}), ("phone", {"width": 390, "height": 844})):
        # one browser per size: a local single-process Chromium takes one context
        br = p.chromium.launch(executable_path=exe, args=["--no-sandbox", "--headless=new", "--no-zygote", "--single-process"]) if exe else p.chromium.launch()
        ctx = br.new_context(viewport=vp)
        pg = ctx.new_page()
        pg.add_init_script("localStorage.setItem('sk_tour_v1:*', 'off')")  # the tour has its own test
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
        pg.on("dialog", lambda d: d.accept())
        def shot(n):
            pg.evaluate("{ const t = document.getElementById('toast'); if (t) t.hidden = true }")
            pg.screenshot(path=f"{OUT}/first-run-{n}-{name}.png", full_page=True)

        as_user("b", "boss@example.com", "boss")
        pg.goto(B)
        pg.click("a.sso")
        pg.wait_for_selector("#who:has-text('admin')", state="attached", timeout=10000)
        for k in pg.request.get(B + "/api/keys").json():  # start from no keys
            if not k.get("revoked"): pg.request.delete(B + "/api/keys/" + k["id"])

        # empty Services: one card, two paths, no other add button
        pg.goto(B + "/#/services"); pg.reload()
        pg.wait_for_selector("[data-tour=first-run]", timeout=10000)
        ok(f"{name}: empty state offers both paths", pg.is_visible("[data-tour=first-connect-agent]") and pg.is_visible("[data-tour=first-add-service]"))
        ok(f"{name}: no second add button", pg.locator("button:has-text('+ Add service'), a.card.add").count() == 0)
        ok(f"{name}: one primary button", pg.locator("main button.pri:visible").count() == 1)
        shot("1-empty")

        # Connect an agent opens Access with the new-key form
        pg.click("[data-tour=first-connect-agent]")
        pg.wait_for_selector("form.newform:not([hidden])", timeout=5000)
        ok(f"{name}: lands on Access", pg.url.endswith("#/access"), pg.url)
        ok(f"{name}: name field focused", pg.evaluate("document.activeElement.getAttribute('aria-label')") == "Key name")
        ok(f"{name}: empty list points to New key", "New key" in pg.inner_text("table.access tbody"))
        shot("2-form")

        # New key: the key, the client snippets, then the next step
        pg.fill("input[aria-label='Key name']", "first-run-key")
        pg.click("form.newform button:has-text('Create key')")
        pg.wait_for_selector("[data-tour=key-reveal] [data-tour=next-step]", timeout=5000)
        ok(f"{name}: key shown once", pg.input_value("input[aria-label='New agent key']").startswith("kh_"))
        ok(f"{name}: next step prompt names suggest_service", "suggest_service" in pg.inner_text("[data-tour=next-step]"))
        ok(f"{name}: form closes, New key comes back", pg.is_hidden("form.newform") and pg.is_visible("[data-tour=new-key]"))
        shot("3-created")

        # Services now shows the next step instead of Connect an agent
        pg.goto(B + "/#/services")
        pg.wait_for_selector("[data-tour=first-run] [data-tour=next-step]", timeout=5000)
        ok(f"{name}: services shows the next step", pg.locator("[data-tour=first-connect-agent]").count() == 0)
        shot("4-next")

        # Edit: one Save for name, read only and expiry; Revoke inside
        pg.goto(B + "/#/access")
        pg.wait_for_selector("tr:has-text('first-run-key')", timeout=5000)
        row = pg.locator("table.access tr", has_text="first-run-key").first
        ok(f"{name}: no Revoke in the row", row.locator("button:has-text('Revoke')").count() == 0)
        row.locator("button:has-text('Edit')").click()
        pg.wait_for_selector(".editor button:has-text('Revoke')", timeout=5000)
        ed = pg.locator(".editor")
        ok(f"{name}: editor has one Save and a Revoke", ed.locator("button:has-text('Save')").count() == 1 and ed.locator("button:has-text('Revoke')").count() == 1)
        pg.fill(".editor input[aria-label=Name]", "first-run-renamed")
        ed.locator("label:has-text('Read only') input").check()
        pg.fill(".editor input[aria-label='Access expiry']", (datetime.date.today() + datetime.timedelta(days=3)).isoformat())
        shot("5-edit")
        ed.locator("button:has-text('Save')").click()
        pg.wait_for_selector(".editor", state="detached", timeout=5000)
        kk = [k for k in pg.request.get(B + "/api/keys").json() if not k.get("revoked")]
        ok(f"{name}: one Save stores name, read only and expiry", len(kk) == 1 and kk[0]["name"] == "first-run-renamed" and kk[0]["read_only"] and kk[0]["expires"] > 0, kk)
        ok(f"{name}: list shows the expiry", "expires in" in pg.locator("table.access tr", has_text="first-run-renamed").first.inner_text())
        row = pg.locator("table.access tr", has_text="first-run-renamed").first
        row.locator("button:has-text('Edit')").click()
        pg.wait_for_selector(".editor button:has-text('Revoke')", timeout=5000)
        pg.locator(".editor button:has-text('Revoke')").click()
        pg.wait_for_selector("text=Press New key", timeout=5000)
        ok(f"{name}: Revoke from Edit", not [k for k in pg.request.get(B + "/api/keys").json() if not k.get("revoked")])
        shot("6-revoked")
        br.close()

    ok("no page errors", not errs, errs)
    ok("no CSP violations", not csp, csp)

print("\n".join(res))
sys.exit(1 if any(r.startswith("FAIL") for r in res) else 0)
