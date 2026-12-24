"""Browser test of single sign-on, users, per-key limits and OAuth for MCP
clients. Needs the stack up with compose.sso.yaml (Dex) and setup.sh run.
  part 1: sign in through Dex, per-key limits in the UI, then sign in an MCP
          client: opens $AUTH_URL and writes the code to /out/code
  part 2: connected apps page, a second user, admin pages
Run with Playwright's image on the host network, with --add-host dex:127.0.0.1.
"""
import os, sys
from playwright.sync_api import sync_playwright
B = "http://127.0.0.1:8081"
PW = "dummy-dex-pass-1"
res = []
def ok(name, cond, extra=""): res.append(("PASS " if cond else "FAIL ") + name + ("" if cond else "  " + str(extra)))

def dex_login(pg, email):
    pg.wait_for_selector("input[name=login]", timeout=10000)
    pg.fill("input[name=login]", email); pg.fill("input[name=password]", PW); pg.click("#submit-login")

part = sys.argv[1] if len(sys.argv) > 1 else "1"
with sync_playwright() as p:
    br = p.chromium.launch()
    ctx = br.new_context(viewport={"width": 1280, "height": 900})
    pg = ctx.new_page()
    pg.add_init_script("localStorage.setItem('sk_tour_v1:*', 'off')")  # the tour has its own test
    errs = []; pg.on("pageerror", lambda e: errs.append(str(e)))
    csp = []; pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
    pg.on("dialog", lambda d: d.accept())
    def shot(name, full=True):
        pg.evaluate("{ const t = document.getElementById('toast'); if (t) t.hidden = true }")
        pg.screenshot(path="/out/" + name + ".png", full_page=full)

    pg.goto(B)
    pg.wait_for_selector("a.sso")
    ok("SSO button names the provider", pg.inner_text("a.sso").strip() == "Sign in with Dex", pg.inner_text("a.sso"))
    ok("login offers SSO and a local form", pg.locator("#li-pw").count() == 1)
    shot("sso-1-login", False)
    pg.click("a.sso"); dex_login(pg, "admin@example.com")
    pg.wait_for_selector("#who:has-text('admin')", timeout=10000)
    ok("SSO admin takes over the 0.1 admin's data", pg.locator("a.card:has-text('notes')").count() > 0)
    ok("nav shows the user and role", "(admin)" in pg.inner_text("#who"), pg.inner_text("#who"))
    ok("admin sees Users and Connected apps", pg.is_visible("#nav-users") and pg.is_visible("#nav-apps"))

    if part == "1":
        # per-key rules on the notes service: the test key may only GET /notes/1
        pg.click("a.card:has-text('notes')")
        pg.click("summary:has-text('Per-key limits')")
        pg.wait_for_selector(".panel.inset:has-text('metamcp-test')")
        box = pg.locator(".panel.inset:has-text('metamcp-test')")
        box.locator("button:has-text('Add rule')").click()
        box.locator("input[placeholder='/items/*']").fill("/notes/1")
        box.locator("button:has-text('Save')").click()
        pg.wait_for_selector(".panel.inset:has-text('only its allowed paths')", timeout=5000)
        ok("key rule saved", True)
        shot("sso-2-key-rules")
        # keys page: the service limiter
        pg.goto(B + "/#/keys"); pg.wait_for_selector("summary:has-text('Can use all services')")
        pg.click("summary:has-text('Can use all services')"); shot("sso-3-keys", False)
        ok("keys page offers a service limit", pg.locator("text=all services, including new ones").count() == 1)
        # an MCP client signs in: sparekey's sign-in goes through Dex, then a consent page
        pg.goto(os.environ["AUTH_URL"])
        try: dex_login(pg, "admin@example.com")
        except Exception: pass  # Dex may still have a session
        pg.wait_for_selector("button:has-text('Allow')", timeout=10000)
        ok("consent page names the client", pg.locator("text=sparekey e2e client").count() > 0)
        shot("sso-4-consent", False)
        with pg.expect_request(lambda r: r.url.startswith("http://127.0.0.1:8976/callback")) as rq:
            try: pg.click("button:has-text('Allow')")
            except Exception: pass
        from urllib.parse import urlparse, parse_qs
        code = parse_qs(urlparse(rq.value.url).query).get("code", [""])[0]
        ok("client got a code", code.startswith("") and len(code) > 10, rq.value.url)
        open("/out/code", "w").write(code)
    else:
        pg.goto(B + "/#/apps"); pg.wait_for_selector("text=sparekey e2e client")
        ok("connected apps lists the client", True)
        ok("connected apps shows the MCP URL", pg.input_value("input[aria-label='MCP server URL']") == "http://127.0.0.1:8080/mcp")
        shot("sso-5-apps", False)
        pg.goto(B + "/#/users"); pg.wait_for_selector("td:has-text('admin@example.com')")
        shot("sso-6-users", False)
        # a second person signs in and sees none of the admin's things
        c2 = br.new_context(viewport={"width": 1280, "height": 900}); p2 = c2.new_page(); p2.add_init_script("localStorage.setItem('sk_tour_v1:*', 'off')")
        p2.on("pageerror", lambda e: errs.append(str(e)))
        p2.goto(B); p2.click("a.sso"); dex_login(p2, "friend@example.com")
        p2.wait_for_selector("#who:has-text('friend')", timeout=10000)
        p2.wait_for_timeout(500)
        ok("second user sees no services of the admin", p2.locator("a.card:has-text('notes')").count() == 0)
        ok("second user has no Users page", not p2.is_visible("#nav-users"))
        ok("second user's API refuses users list", p2.request.get(B + "/api/users").status == 403)
        pg.reload(); pg.wait_for_selector("td:has-text('friend@example.com')")
        row = pg.locator("tr:has-text('friend@example.com')")
        row.locator("button:has-text('Disable')").click()
        pg.wait_for_selector("tr:has-text('friend@example.com') td.bad")
        ok("disabling cuts the session", p2.request.get(B + "/api/services").status == 401)
        row.locator("button:has-text('Enable')").click()
        pg.wait_for_selector("tr:has-text('friend@example.com') td.ok")
        # disconnect the OAuth client
        pg.goto(B + "/#/apps"); pg.click("table.access button:has-text('Edit')"); pg.click(".editor button:has-text('Disconnect')")
        pg.wait_for_selector("text=Nothing can use your services yet.")
        ok("disconnect works", True)

    ok("no page errors", not errs, errs)
    ok("no CSP violations", not csp, csp)
    br.close()
for r in res: print(r)
sys.exit(1 if any(r.startswith("FAIL") for r in res) else 0)
