"""Browser test of the rules tree on a service page: In use and Full API
views, folder rows that sum up what is below (mixed), the click cycle on a
path and on a folder (allow all ... back to mixed), Undo and Discard, a
path checked in the filter box, and saving. Runs against testenv/uiserver
(fake identity provider, dummy data); CI runs it on every push. Locally:
  go run ./testenv/uiserver &   # then
  python3 testenv/ui/rules-test.py [base-url] [out-dir]
PW_CHROMIUM=/path/to/chromium picks a browser binary (CI uses Playwright's).
"""
import json, os, sys, urllib.request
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

# A small spec: three folders, one deep chain, twelve endpoints.
def op(s): return {"summary": s, "responses": {"200": {"description": "ok"}}}
SPEC = {"openapi": "3.0.0", "info": {"title": "media", "version": "1"}, "paths": {
    "/Items": {"get": op("List items")},
    "/Items/{id}": {"get": op("One item"), "delete": op("Delete an item")},
    "/Items/{id}/Refresh": {"post": op("Refresh metadata")},
    "/Items/{id}/Images": {"get": op("List images")},
    "/Users/{userId}/Items": {"get": op("Items for a user")},
    "/Videos": {"get": op("List videos")},
    "/Videos/{id}/stream": {"get": op("Stream")},
    "/System/Info": {"get": op("Server info")},
    "/System/Restart": {"post": op("Restart")},
    "/Plugins": {"get": op("List plugins")},
    "/Plugins/{id}": {"delete": op("Remove plugin")},
}}

with sync_playwright() as p:
    br = launch(p)
    errs = []
    def page(phone=False, state=None):
        ctx = br.new_context(viewport={"width": 390, "height": 844} if phone else {"width": 1280, "height": 900},
                             device_scale_factor=2 if phone else 1, is_mobile=phone, has_touch=phone, storage_state=state)
        pg = ctx.new_page()
        pg.on("pageerror", lambda e: errs.append(str(e)))
        pg.on("dialog", lambda d: d.accept())
        return pg
    def shot(pg, name, full=True):
        pg.evaluate("{ const t = document.getElementById('toast'); if (t) t.hidden = true }")
        pg.screenshot(path=f"{OUT}/{name}.png", full_page=full)
    def call(pg, method, path, body=None):
        return pg.evaluate("""async ([m, p, b]) => {
            const r = await fetch(p, { method: m, headers: { 'Content-Type': 'application/json' }, body: b == null ? undefined : JSON.stringify(b) });
            const t = await r.text(); try { return { status: r.status, body: JSON.parse(t) }; } catch { return { status: r.status, body: t }; } }""", [method, path, body])
    def row(pg, name):
        return pg.locator("table.tree tbody tr").filter(has=pg.locator("td.pth > .mono", has_text=name)).first
    def cell(pg, name, col):  # col 0..3 = GET, POST, PUT/PATCH, DELETE
        return row(pg, name).locator("td.m").nth(col).locator(".sw")
    def cls(pg, name, col): return cell(pg, name, col).get_attribute("class")
    def saved(pg, sid):
        return {r["method"] + " " + r["pattern"]: r["effect"] for r in call(pg, "GET", f"/api/services/{sid}/tree")["body"]["rules"]}

    as_user("b", "boss@example.com", "boss")
    pg = page()
    pg.goto(B)
    pg.click("a.sso")
    pg.wait_for_selector("#who:has-text('admin')", timeout=10000)
    pg.evaluate("localStorage.setItem('sk_tour_v1:' + (window.me?.user?.id || 'local'), 'done')")

    sid = call(pg, "POST", "/api/services", {"name": "media" + str(os.getpid()), "base_url": "https://media.example.com", "auth_type": "bearer"})["body"]["id"]
    r = call(pg, "POST", f"/api/services/{sid}/spec", {"text": json.dumps(SPEC)})
    ok("spec imported", r["status"] == 200, r)
    rules = [{"method": "GET", "pattern": "/Items/**", "effect": "allow"},
             {"method": "POST", "pattern": "/Items/{id}/Refresh", "effect": "ask"},
             {"method": "GET", "pattern": "/Users/{userId}/Items", "effect": "allow"},
             {"method": "GET", "pattern": "/Plugins?type=audio", "effect": "allow"},
             {"method": "DELETE", "pattern": "/Plugins/{id}", "effect": "deny"}]
    r = call(pg, "PUT", f"/api/services/{sid}/rules", rules)
    ok("rules set", r["status"] == 200, r)

    pg.goto(f"{B}/#/service/{sid}")
    pg.wait_for_selector("table.tree tbody tr", timeout=10000)
    pg.evaluate("localStorage.removeItem('sk_rules_view:%s')" % sid)
    pg.reload(); pg.wait_for_selector("table.tree tbody tr", timeout=10000)
    seg = pg.locator(".rules .seg button")
    ok("two views, In use first", seg.count() == 2 and seg.nth(0).get_attribute("aria-pressed") == "true", seg.all_inner_texts())
    ok("counts in the view buttons", "In use 4" in seg.nth(0).inner_text() and "Full API 11" in seg.nth(1).inner_text(), seg.all_inner_texts())
    ok("legend has five items, no rings", pg.locator(".rules .keyline > span:not(.sep)").count() == 5 and "agent tried" not in pg.inner_text(".rules .keyline"))
    ok("no Check a path row at the bottom", pg.locator(".rules >> text=Check a path").count() == 0)
    ok("root GET is mixed", "mix" in cls(pg, "/ (everything)", 0), cls(pg, "/ (everything)", 0))
    ok("root counts what is in use", "4 of 11 in use" in row(pg, "/ (everything)").inner_text(), row(pg, "/ (everything)").inner_text())
    ok("in use hides /System", row(pg, "/System").count() == 0)
    row(pg, "/Plugins").locator("button.tog").click()
    ok("query rule has its own row", cls(pg, "?type=audio", 0) == "sw x allow", cls(pg, "?type=audio", 0) if row(pg, "?type=audio").count() else "no row")
    pb = lambda: row(pg, "/Plugins").locator("td.m").nth(3).locator("button")
    ok("folder DELETE not mixed", cls(pg, "/Plugins", 3).startswith("sw i deny"), cls(pg, "/Plugins", 3))
    for _ in range(5): pb().click()
    ok("a full round keeps the child rule", cls(pg, "/{id}", 3) == "sw x deny" and pg.locator(".savebar").count() == 0, (cls(pg, "/{id}", 3), pg.locator(".savebar").count()))
    row(pg, "/Plugins").locator("button.tog").click()
    ok("more line counts the rest", "5 more paths in the spec." in pg.inner_text("tr.more"), pg.inner_text("tr.more") if pg.locator("tr.more").count() else "")
    ok("compact chain /Users/{userId}/Items", row(pg, "/Users/{userId}/Items").count() == 1)
    shot(pg, "rules-1-in-use")

    # Expand /Items and /{id}: summaries, the anything-else row, a set path, a quiet dot
    row(pg, "/Items").locator("button.tog").click()
    row(pg, "/{id}").locator("button.tog").click()
    ok("in use hides /Images", row(pg, "/Images").count() == 0)
    ok("folder GET uniform allow, set by /Items/**", cls(pg, "/Items", 0) == "sw x allow", cls(pg, "/Items", 0))
    ok("folder POST mixed ask and deny", "mix" in cls(pg, "/Items", 1) and cell(pg, "/Items", 1).locator(".g-ask").count() == 1 and cell(pg, "/Items", 1).locator(".g-deny").count() == 1)
    ok("anything else row holds /Items/**", "sw x allow" == cls(pg, "· anything else under /Items", 0))
    ok("Refresh POST set to ask", cls(pg, "/Refresh", 1) == "sw x ask", cls(pg, "/Refresh", 1))
    ok("Refresh GET is a quiet dot", "none" in cls(pg, "/Refresh", 0))
    t = row(pg, "/Refresh").locator("td.m").nth(1).locator("button").get_attribute("title")
    ok("tooltip names the next click", "Click: deny" in t and "Shift-click: allow" in t, t)

    # path cycle: ask -> deny -> inherit -> allow; Shift-click back
    b = row(pg, "/Refresh").locator("td.m").nth(1).locator("button")
    b.click(); ok("ask -> deny", cls(pg, "/Refresh", 1) == "sw x deny chg", cls(pg, "/Refresh", 1))
    ok("unsaved bar with Undo", pg.locator(".savebar").count() == 1 and pg.is_visible(".savebar button:has-text('Undo')"))
    b.click(); ok("deny -> inherit", cls(pg, "/Refresh", 1).startswith("sw i deny"), cls(pg, "/Refresh", 1))
    row(pg, "/Refresh").locator("td.m").nth(1).locator("button").click(modifiers=["Shift"])
    ok("Shift-click steps back to deny", cls(pg, "/Refresh", 1).startswith("sw x deny"), cls(pg, "/Refresh", 1))
    pg.click(".savebar button:has-text('Undo')")
    ok("Undo steps back to inherit", cls(pg, "/Refresh", 1).startswith("sw i deny"), cls(pg, "/Refresh", 1))
    pg.keyboard.press("Control+z"); pg.keyboard.press("Control+z")
    ok("Ctrl+Z back to the saved ask", cls(pg, "/Refresh", 1) == "sw x ask", cls(pg, "/Refresh", 1))
    ok("nothing unsaved after undoing all", pg.locator(".savebar").count() == 0)

    # folder cycle on a mixed POST: allow all, ask all, deny all, reset, back to mixed
    fb = lambda: row(pg, "/Items").locator("td.m").nth(1).locator("button")
    ft = fb().get_attribute("title")
    ok("folder tooltip counts and says what it replaces", "1 ask" in ft and "Click: allow all (replaces 1 rule below)" in ft, ft)
    fb().click()
    ok("allow all", cls(pg, "/Items", 1).startswith("sw x allow"), cls(pg, "/Items", 1))
    ok("child rule replaced", cls(pg, "/Refresh", 1).startswith("sw i allow"), cls(pg, "/Refresh", 1))
    for want in ("sw x ask", "sw x deny", "sw i deny"):
        fb().click()
        ok("folder step " + want, cls(pg, "/Items", 1).startswith(want), cls(pg, "/Items", 1))
    fb().click()
    ok("back to mixed, child rule restored", "mix" in cls(pg, "/Items", 1) and cls(pg, "/Refresh", 1) == "sw x ask", (cls(pg, "/Items", 1), cls(pg, "/Refresh", 1)))
    fb().click()
    shot(pg, "rules-2-allow-all")
    pg.click(".savebar button:has-text('Discard')")
    ok("Discard drops all changes", "mix" in cls(pg, "/Items", 1) and pg.locator(".savebar").count() == 0)

    # check a path in the filter box
    pg.fill(".rules input[aria-label^='Filter']", "/Items/42/Images"); pg.wait_for_timeout(300)
    ok("check row shows the verdict", pg.locator("tr.check").count() == 1 and "GET allowed by /Items/**" in pg.inner_text("tr.check .verdict"), pg.inner_text("tr.check") if pg.locator("tr.check").count() else "")
    ok("check row shows the matching chain", row(pg, "/Images").count() == 1 and row(pg, "/System").count() == 0)
    shot(pg, "rules-3-check")
    pg.fill(".rules input[aria-label^='Filter']", ""); pg.wait_for_timeout(300)

    # Full API view
    seg.nth(1).click()
    ok("full API shows /System", row(pg, "/System").count() == 1)
    ok("full API counts", "11 paths · 4 in use" in row(pg, "/ (everything)").inner_text(), row(pg, "/ (everything)").inner_text())
    ok("view is remembered", pg.evaluate("localStorage.getItem('sk_rules_view:%s')" % sid) == "all")
    shot(pg, "rules-4-full-api")

    # Save a change
    row(pg, "/System").locator("td.m").nth(0).locator("button").click()
    pg.click(".savebar button:has-text('Save rules')")
    pg.wait_for_selector("#toast:has-text('Rules saved')", timeout=8000)
    s = saved(pg, sid)
    ok("saved: GET /System/** allow, others kept", s.get("GET /System/**") == "allow" and s.get("POST /Items/{id}/Refresh") == "ask" and s.get("GET /Plugins?type=audio") == "allow" and len(s) == 6, s)

    # phone
    ph = page(phone=True, state=pg.context.storage_state())  # same sign-in and tour state
    ph.goto(f"{B}/#/service/{sid}"); ph.wait_for_selector("table.tree tbody tr", timeout=10000)
    ph.evaluate("{ const t = document.querySelector('table.tree'); t.scrollIntoView() }")
    w = ph.evaluate("document.documentElement.scrollWidth")
    ok("phone: no sideways scroll", w <= 392, w)
    ok("phone: method header shown once", ph.locator("table.tree thead th.m").count() == 4 and ph.locator("table.tree thead th.m").first.is_visible())
    shot(ph, "rules-5-phone")

    ok("no page errors", not errs, errs)
    br.close()

print("\n".join(res))
fails = [x for x in res if x.startswith("FAIL")]
print(f"\n{len(res) - len(fails)}/{len(res)} passed")
sys.exit(1 if fails else 0)
