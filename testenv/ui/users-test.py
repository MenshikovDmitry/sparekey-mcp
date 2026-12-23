"""Browser test of the Users page: invite links and Sign out. Runs against
testenv/uiserver (fake identity provider, dummy data); CI runs it on every
push. Locally:
  go run ./testenv/uiserver &   # then
  python3 testenv/ui/users-test.py [base-url] [out-dir]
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

with sync_playwright() as p:
    br = p.chromium.launch()
    errs, csp = [], []
    def page():
        ctx = br.new_context(viewport={"width": 1280, "height": 900})
        pg = ctx.new_page()
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
        pg.on("dialog", lambda d: d.accept())
        return pg
    def shot(pg, name):
        pg.evaluate("{ const t = document.getElementById('toast'); if (t) t.hidden = true }")
        pg.screenshot(path=f"{OUT}/{name}.png", full_page=True)

    # the admin signs in (no invite needed) and makes a link
    as_user("b", "boss@example.com", "boss")
    admin = page()
    admin.goto(B)
    admin.click("a.sso")
    admin.wait_for_selector("#who:has-text('admin')", timeout=10000)
    admin.goto(B + "/#/users")
    admin.wait_for_selector("h3:has-text('Invite links')", timeout=10000)
    ok("invite panel shows in invite mode", admin.is_visible("button:has-text('Make an invite link')"))
    admin.click("button:has-text('Make an invite link')")
    admin.wait_for_selector("input[aria-label='Invite link']")
    link = admin.input_value("input[aria-label='Invite link']")
    ok("invite link points at the sign-in", "/auth/login?invite=" in link, link)
    ok("open invite is listed", admin.locator("text=Open, works until").count() == 1)
    shot(admin, "users-1-invite")

    # a new person signs up with it
    as_user("f", "friend@example.org", "friend")
    friend = page()
    friend.goto(link)
    friend.wait_for_selector("#who:has-text('friend')", timeout=10000)
    ok("invited person is signed in", "friend" in friend.inner_text("#who"))
    ok("invited person is not an admin", not friend.is_visible("#nav-users"))

    # the link works once
    as_user("g", "other@example.org", "other")
    other = page()
    other.goto(link)
    ok("second use of the link is refused", "Invite link not valid" in other.content())
    shot(other, "users-2-used-link")

    # without an invite there's no way in
    other.goto(B + "/auth/login")
    ok("no invite, no account", "invite" in other.content() and "No access" in other.content())

    # the admin sees who used it and signs them out
    admin.reload()
    admin.wait_for_selector("tr:has-text('friend')", timeout=10000)
    ok("used invite names the user", admin.locator("text=Used by friend").count() == 1)
    shot(admin, "users-3-list")
    admin.click("tr:has-text('friend') button:has-text('Sign out')")
    admin.wait_for_selector("#toast:has-text('signed out')", timeout=10000)
    ok("friend still active after sign out", admin.locator("tr:has-text('friend') td.ok").count() == 1)

    friend.reload()
    friend.wait_for_selector("a.sso", timeout=10000)
    ok("signed-out person sees the sign-in page", friend.is_visible("a.sso"))
    shot(friend, "users-4-signed-out")

    ok("no page errors", not errs, errs)
    ok("no CSP violations", not csp, csp)
    br.close()

print("\n".join(res))
sys.exit(1 if any(r.startswith("FAIL") for r in res) else 0)
