"""Browser test of the Access page with app sign-in on: the chooser, the
Claude and ChatGPT panels, a coding tool chip, and an app signing in while
its panel waits. Runs against testenv/uiserver -oauth (fake identity
provider, dummy data); CI runs it on every push. Locally:
  go run ./testenv/uiserver -addr 127.0.0.1:18084 -oauth &   # then
  python3 testenv/ui/access-test.py [base-url] [out-dir]
PW_CHROMIUM may name a local Chromium binary.
"""
import os, sys, urllib.request
from playwright.sync_api import sync_playwright

B = sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:18084"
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
        br = p.chromium.launch(executable_path=exe, args=["--no-sandbox", "--headless=new", "--no-zygote", "--single-process"]) if exe else p.chromium.launch()
        ctx = br.new_context(viewport=vp)
        pg = ctx.new_page()
        pg.add_init_script("localStorage.setItem('sk_tour_v1:*', 'off')")
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
        pg.on("dialog", lambda d: d.accept())
        def shot(n):
            pg.evaluate("{ const t = document.getElementById('toast'); if (t) t.hidden = true }")
            pg.screenshot(path=f"{OUT}/access-{n}-{name}.png", full_page=True)

        as_user("b", "boss@example.com", "boss")
        pg.goto(B)
        pg.click("a.sso")
        pg.wait_for_selector("#who:has-text('admin')", state="attached", timeout=10000)
        for k in pg.request.get(B + "/api/keys").json():
            if not k.get("revoked"): pg.request.delete(B + "/api/keys/" + k["id"])
        for g in pg.request.get(B + "/api/grants").json():
            pg.request.delete(B + "/api/grants/" + g["id"])

        # #/access/new still lands on the open chooser
        pg.goto(B + "/#/access/new")
        pg.wait_for_selector("[data-tour=connect-chooser]", timeout=10000)
        ok(f"{name}: old link opens the chooser", pg.url.endswith("#/access") and pg.is_visible("[data-tour=tile-claude]"), pg.url)
        ok(f"{name}: sign-in tiles on", all(pg.is_enabled(f"[data-tour=tile-{t}]") for t in ("claude", "chatgpt", "other", "key")))
        ok(f"{name}: no line about sign-in being off", pg.locator(".signin-off").count() == 0)
        chips = pg.locator(".chooser .coding button.chip").all_inner_texts()
        ok(f"{name}: chips for coding tools that sign in", chips == ["Claude Code", "Codex", "Cursor", "VS Code"], chips)
        shot("1-empty")

        # Claude: the URL, Open Claude connectors, three steps, waiting
        pg.click("[data-tour=tile-claude]")
        ok(f"{name}: Claude panel shows the URL", pg.input_value(".cpanel input[aria-label='MCP server URL']") == "https://sparekey.example.test/mcp")
        a = pg.locator(".cpanel a:has-text('Open Claude connectors')")
        ok(f"{name}: Open Claude connectors link", a.get_attribute("href") == "https://claude.ai/customize/connectors" and a.get_attribute("target") == "_blank" and "noopener" in a.get_attribute("rel"))
        ok(f"{name}: three short steps", pg.locator(".cpanel ol.steps li").count() == 3)
        ok(f"{name}: waits for Claude", "Waiting for Claude to sign in" in pg.inner_text(".cpanel .wait"))
        shot("2-claude")

        # one panel at a time
        pg.click("[data-tour=tile-chatgpt]")
        ok(f"{name}: ChatGPT panel replaces Claude's", pg.locator(".cpanel ol.steps").count() == 1 and "Add custom MCP server" in pg.inner_text(".cpanel") and pg.get_attribute("[data-tour=tile-claude]", "aria-pressed") == "false")
        shot("3-chatgpt")
        pg.click("[data-tour=chip-cursor]")
        ok(f"{name}: chip shows the OAuth snippet and install link", "mcpServers" in pg.inner_text(".cpanel pre.snip") and pg.locator(".cpanel a:has-text('Add to Cursor')").count() == 1)
        pg.click("[data-tour=chip-cursor]")
        ok(f"{name}: pressing it again closes the panel", pg.is_hidden(".cpanel"))

        # an app signs in while the Claude panel waits
        pg.click("[data-tour=tile-claude]")
        pg.request.post(B + "/__test/grant?name=Claude")
        pg.wait_for_selector("[data-tour=connected]", timeout=10000)
        ok(f"{name}: says Claude connected", "Claude connected" in pg.inner_text("[data-tour=connected] h3"))
        ok(f"{name}: next step after sign-in", pg.is_visible("[data-tour=connected] [data-tour=next-step]"))
        ok(f"{name}: chooser folds, the app row is highlighted", pg.is_hidden("[data-tour=connect-chooser]") and pg.locator("table.access tr.fresh:has-text('Claude')").count() == 1)
        shot("4-connected")

        # populated: list first, + Connect toggles the chooser
        pg.goto(B + "/#/services"); pg.wait_for_selector("h2:has-text('Services')"); pg.goto(B + "/#/access")
        pg.wait_for_selector("table.access tr:has-text('Claude')", timeout=5000)
        ok(f"{name}: populated shows the list, chooser closed", pg.is_hidden("[data-tour=connect-chooser]"))
        shot("5-populated")
        pg.click("[data-tour=connect]")
        ok(f"{name}: + Connect expands", pg.is_visible("[data-tour=tile-claude]") and pg.get_attribute("[data-tour=connect]", "aria-expanded") == "true")
        shot("6-expanded")
        br.close()

    ok("no page errors", not errs, errs)
    ok("no CSP violations", not csp, csp)

print("\n".join(res))
sys.exit(1 if any(r.startswith("FAIL") for r in res) else 0)
