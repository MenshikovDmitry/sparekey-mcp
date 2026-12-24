"""Browser test of the admin UI. Needs the stack up (testenv/setup.sh run) and
an agent key in KEY for the suggestion step. Run with Playwright's image:
  docker run --rm --network host -e KEY -v $PWD:/w -v $PWD/out:/out -w /w \\
    mcr.microsoft.com/playwright/python:v1.58.0-noble \\
    sh -c "pip install -q --break-system-packages playwright==1.58.0 && python -I ui-test.py"
"""
import json
import re, os, urllib.request
from playwright.sync_api import sync_playwright
B = "http://127.0.0.1:8081"
URL = "input[placeholder='https://api.example.com/v1']"
res = []
def ok(name, cond, extra=""): res.append(("PASS " if cond else "FAIL ") + name + ("" if cond else "  " + str(extra)))

def suggest(service, paths, tool="suggest_paths", args=None):
    """Plays the agent: one suggest_* call over MCP (stateless JSON mode)."""
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": tool, "arguments": args or {"service": service, "paths": paths}}}).encode()
    rq = urllib.request.Request("http://127.0.0.1:8080/mcp", body, {"Authorization": "Bearer " + os.environ["KEY"],
        "Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
    return urllib.request.urlopen(rq).read().decode()

import atexit
atexit.register(lambda: print("\n".join(res)))
with sync_playwright() as p:
    br = p.chromium.launch(); pg = br.new_page(viewport={"width": 1280, "height": 900})
    errs = []; pg.on("pageerror", lambda e: errs.append(str(e)))
    csp = []; pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
    bodies = []; pg.on("request", lambda r: bodies.append(r.post_data or "") if "/secret/" in r.url else None)
    pg.on("dialog", lambda d: d.accept())
    def shot(name, full=True):
        pg.evaluate("document.getElementById('toast').hidden = true")
        pg.screenshot(path="/out/" + name + ".png", full_page=full)
    pg.goto(B); pg.wait_for_selector("#li-pw")
    if not pg.input_value("#li-user"): pg.fill("#li-user", "admin")
    ok("sign-in page: logo, no app header", pg.is_visible(".signin-wrap .mark") and not pg.is_visible("header"))
    ok("labelled fields", pg.locator("label[for=li-user]").count() == 1 and pg.locator("label[for=li-pw]").count() == 1)
    pg.fill("#li-pw", "wrong-password"); pg.click("button:has-text('Log in')"); pg.wait_for_selector(".err:not([hidden])")
    ok("wrong password: message and marked field", "wrong user or password" in pg.inner_text(".err").lower()
       and pg.get_attribute("#li-pw", "aria-invalid") == "true", pg.inner_text(".err"))
    pg.fill("#li-pw", "test-admin-pass-1")
    ok("typing clears the error", pg.is_hidden(".err") and pg.get_attribute("#li-pw", "aria-invalid") is None)
    pg.click("button:has-text('Log in')")
    pg.wait_for_selector("text=notes", timeout=8000); shot("1-services", False)
    ok("header back after sign-in", pg.is_visible("header nav"))
    ok("login + services list", pg.locator("text=notes").count() > 0)
    ok("services shown as cards with a status ring", pg.locator("a.card svg.ring").count() > 0)
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] == "notes-ui": pg.request.delete(B + "/api/services/" + sv["id"])
    # the dead-simple path: URL + token
    pg.goto(B + "/#/service/new"); pg.wait_for_selector("input[placeholder='https://api.example.com/v1']")
    pg.fill("input[placeholder='https://api.example.com/v1']", "http://notes-api:9000")
    ok("auth type visible on the add form", pg.is_visible("select[aria-label=Auth]"))
    ok("host shown under the URL", "notes-api:9000" in pg.locator(".hint").first.inner_text())
    pg.fill("input[aria-label=Token]", "dummy-notes-token-123")
    pg.fill("input[placeholder=firefly]", "notes-ui")
    shot("0-add-form", False)
    pg.click("button:has-text('Save and check')")
    pg.wait_for_selector(".probe b", timeout=20000)
    ok("service created from URL + token", "/service/" in pg.url and not pg.url.endswith("/new"))
    ok("token sent as envelope, not in clear", bodies and all("dummy-notes-token-123" not in b and "envelope" in b for b in bodies), bodies)
    ok("connection checked on its own after create", pg.locator(".probe b").inner_text() == "Connected", pg.locator(".probe").inner_text())
    ok("next-step panel shown for an empty service", pg.locator("text=ask your agent for the endpoints").count() > 0)
    pg.wait_for_selector(".probe button:has-text('Import it')", timeout=10000)
    ok("spec found after connecting", "Found an API description at /openapi.json" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    ok("paths tried are behind a details toggle", pg.locator(".probe details").count() == 1 and pg.locator(".probe details").get_attribute("open") is None)
    shot("2a-connected")
    pg.click(".probe button:has-text('Import it')"); pg.wait_for_timeout(1200)
    ok("found spec imported", len(pg.request.get(B + "/api/services/" + pg.url.split("/service/")[1] + "/tree").json().get("ops") or []) >= 8)
    sid = pg.url.split("/service/")[1]
    pg.click("summary:has-text('Settings')"); pg.click("summary:has-text('Advanced')")
    pg.check("label:has-text('agents may send files from URLs') input")
    pg.fill("input[placeholder^='any type']", "image/*, model/stl")
    pg.fill("[aria-label='Default headers']", "Accept: application/vnd.notes+json\nx-tenant: one")
    pg.locator("button:has-text('Save settings')").scroll_into_view_if_needed(); y0 = pg.evaluate("window.scrollY")
    pg.click("button:has-text('Save settings')"); pg.wait_for_timeout(1000)
    ok("saving settings keeps the scroll position", abs(pg.evaluate("window.scrollY") - y0) < 40, (y0, pg.evaluate("window.scrollY")))
    sv = pg.request.get(B + "/api/services/" + sid + "/tree").json()["service"]
    ok("file settings saved from the service form", sv["file_urls"] is True and sv["file_types"] == "image/*, model/stl", sv)
    ok("default headers saved, names canonical", sv["default_headers"] == ["Accept: application/vnd.notes+json", "X-Tenant: one"], sv["default_headers"])
    bad = pg.request.put(B + "/api/services/" + sid, data={**sv, "default_headers": ["Authorization: Bearer x"]})
    ok("a credential header is refused as a default header", bad.status == 400, bad.status)
    # a base URL missing the version: one click fixes it
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] == "notes-api-base": pg.request.delete(B + "/api/services/" + sv["id"])
    pg.goto(B + "/#/service/new"); pg.wait_for_selector("input[placeholder='https://api.example.com/v1']")
    pg.fill("input[placeholder='https://api.example.com/v1']", "http://notes-api:9000/api")
    pg.fill("input[aria-label=Token]", "dummy-notes-token-123")
    pg.fill("input[placeholder=firefly]", "notes-api-base")
    pg.click("button:has-text('Save and check')")
    pg.wait_for_selector(".probe button:has-text('as the base URL')", timeout=20000)
    ok("base fix offered", "Use http://notes-api:9000/api/v1 as the base URL" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    shot("2b-base-fix")
    pg.click(".probe button:has-text('as the base URL')"); pg.wait_for_timeout(1000)
    fixed = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "notes-api-base"][0]
    ok("base fixed, token kept", fixed["base_url"] == "http://notes-api:9000/api/v1" and fixed.get("secrets_set") == ["token"], fixed)
    pg.click("button:has-text('Check connection')"); pg.wait_for_selector(".probe b:has-text('Connected')", timeout=20000)
    ok("connected after the fix", True)
    pg.request.delete(B + "/api/services/" + fixed["id"])
    # OAuth2 client credentials: everything on the add form, one button
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] in ("cc-ui", "basic-ui"): pg.request.delete(B + "/api/services/" + sv["id"])
    pg.goto(B + "/#/service/new"); pg.wait_for_selector(URL)
    pg.fill(URL, "http://notes-api:9000")
    pg.fill("input[placeholder=firefly]", "cc-ui")
    pg.select_option("select[aria-label=Auth]", "oauth2")
    ok("oauth2 asks for client ID and secret, no token", pg.is_visible("input[aria-label='Client ID']") and pg.is_visible("input[aria-label='Client secret']") and not pg.is_visible("input[aria-label=Token]"))
    pg.fill("input[placeholder='https://api.example.com/oauth/token']", "http://notes-api:9000/oauth/token")
    pg.fill("input[placeholder^='leave empty']", "read  write")
    bodies.clear()
    pg.fill("input[aria-label='Client ID']", "dummy-ui-client-id")
    pg.fill("input[aria-label='Client secret']", "dummy-ui-client-secret")
    shot("2d-oauth2-form", False)
    pg.click("button:has-text('Save and check')")
    pg.wait_for_selector(".probe b", timeout=20000)
    cc = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "cc-ui"][0]
    ok("oauth2 service saved with token settings", cc["auth_type"] == "oauth2" and cc["token_url"] == "http://notes-api:9000/oauth/token" and cc["token_scope"] == "read write" and cc["token_auth"] == "basic", cc)
    ok("client ID and secret stored from the add form, sent sealed", sorted(cc["secrets_set"]) == ["client_id", "client_secret"] and len(bodies) == 2 and all("dummy-ui-client" not in b for b in bodies), (cc, bodies))
    ok("token failure explained in the check", "access token" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    shot("2c-oauth2")
    # Basic auth: username and password both kept (the old form dropped them)
    pg.goto(B + "/#/service/new"); pg.wait_for_selector(URL)
    pg.fill(URL, "http://notes-api:9000"); pg.fill("input[placeholder=firefly]", "basic-ui")
    pg.select_option("select[aria-label=Auth]", "basic")
    pg.fill("input[aria-label=Username]", "dummy-basic-user"); pg.fill("input[aria-label=Password]", "dummy-basic-pass")
    pg.click("button:has-text('Save and check')"); pg.wait_for_selector(".probe b", timeout=20000)
    ba = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "basic-ui"][0]
    ok("basic auth: username and password stored from the add form", sorted(ba["secrets_set"]) == ["password", "username"], ba)
    # replace one field on the service page: no reload, no jump, check runs
    pg.click("summary:has-text('Replace credential')")
    pg.evaluate("window.scrollTo(0, document.body.scrollHeight)"); y0 = pg.evaluate("window.scrollY")
    pg.fill("input[aria-label=Password]", "dummy-basic-pass-2")
    pg.locator(".panel:has-text('Credential and connection') button:has-text('Save and check')").click()
    pg.wait_for_timeout(2500)
    ok("credential replaced in place, page did not jump", abs(pg.evaluate("window.scrollY") - y0) < 40 and pg.input_value("input[aria-label=Password]") == "", (y0, pg.evaluate("window.scrollY")))
    ok("check ran after saving", pg.locator(".probe b").count() > 0)
    pg.request.delete(B + "/api/services/" + ba["id"])
    # An agent proposes a whole service; the review link opens a prefilled form, and
    # nothing changes until the signed-in user presses Add service.
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] == "kuma-ui": pg.request.delete(B + "/api/services/" + sv["id"])
    for x in pg.request.get(B + "/api/service-suggestions").json():
        if x["name"] == "kuma-ui": pg.request.post(B + f"/api/service-suggestions/{x['id']}/ignore")
    out = suggest("", [], "suggest_service", {"name": "kuma-ui", "base_url": "http://notes-api:9000", "auth_type": "session", "note": "log in with the admin user",
                                              "key_help": "Settings > Users > Add a user for sparekey", "key_url": "http://notes-api:9000/settings",
                                              "default_headers": ["accept: application/json"],
                                              "login": {"method": "POST", "path": "/auth/login", "body": '{"user":"{{username}}","pass":"{{password}}"}', "body_type": "json",
                                                        "token_from": "json", "token_key": "data.token", "send_as": "header", "send_name": "Authorization", "send_value": "Bearer {{token}}"},
                                              "paths": [{"method": "GET", "path": "/notes"}, {"method": "POST", "path": "/auth/login"}]})
    bad = suggest("", [], "suggest_service", {"name": "bad-ui", "base_url": "http://notes-api:9000", "auth_type": "bearer", "default_headers": ["Authorization: Bearer leak"]})
    ok("suggest_service refuses a credential in default headers", '"isError":true' in bad, bad[:300])
    import re
    m = re.search(r"review_url: (\S+)", json.loads(out)["result"]["content"][0]["text"])
    ok("suggest_service answers with a review link", m and "/#/proposal/" in m.group(1), out[:400])
    pg.goto(B + "/#/services"); pg.wait_for_selector("text=Proposed by your agents", timeout=8000); shot("8-proposals", False)
    ok("proposal listed on the services page", pg.locator(".panel:has-text('Proposed by your agents') >> text=kuma-ui").count() > 0)
    pg.goto(m.group(1).replace("http://127.0.0.1:8081", B)); pg.wait_for_selector("text=Proposed by", timeout=8000)
    ok("review link opens a prefilled form", pg.input_value(URL) == "http://notes-api:9000" and pg.input_value("input[placeholder=firefly]") == "kuma-ui")
    ok("opening the link changes nothing", any(x["name"] == "kuma-ui" for x in pg.request.get(B + "/api/service-suggestions").json()))
    ok("agent's login prefilled, only secrets asked", pg.input_value("[aria-label='login path']") == "/auth/login" and pg.input_value("[aria-label='login token_key']") == "data.token"
       and pg.input_value("[aria-label='Default headers']") == "Accept: application/json" and pg.is_visible("input[aria-label=Password]") and not pg.is_visible("[aria-label='login body']"))
    ok("where to get the key shown, credited to the agent", "Settings > Users > Add a user for sparekey" in pg.inner_text("#main")
       and pg.locator("a:has-text('Open it on notes-api:9000')").get_attribute("rel") == "noopener noreferrer" and "agent's words" in pg.inner_text("#main"), pg.inner_text("#main")[:600])
    ok("first secret field focused", pg.evaluate("document.activeElement.getAttribute('aria-label')") == "Username")
    bodies.clear()
    pg.fill("input[aria-label=Username]", "dummy-ui-user"); pg.fill("input[aria-label=Password]", "dummy-ui-pass")
    shot("9-session-form")
    pg.click("button:has-text('Save and check')")
    # A proposal with paths goes on to step 2, the review of its paths.
    pg.wait_for_selector("[data-tour=review]", timeout=20000)
    ok("Save and check opens step 2", "Step 2 of 2" in pg.inner_text("#main") and pg.url.endswith("/review"), pg.url)
    kuma = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "kuma-ui"]
    lg = (kuma[0].get("login") or {}) if kuma else {}
    ok("session service saved with its login", kuma and kuma[0]["auth_type"] == "session" and lg.get("path") == "/auth/login" and lg.get("token_key") == "data.token" and lg.get("send_value") == "Bearer {{token}}" and lg.get("renew_on") == [401], kuma)
    queued = [(x["method"], x["path"]) for x in pg.request.get(B + f"/api/services/{kuma[0]['id']}/tree").json()["suggested"]]
    ok("proposal closed, its paths queued, login path left out",
       not any(x["name"] == "kuma-ui" for x in pg.request.get(B + "/api/service-suggestions").json()) and queued == [("GET", "/notes")], queued)
    k = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "kuma-ui"][0]
    ok("username and password stored, sent sealed", sorted(k["secrets_set"]) == ["password", "username"] and bodies and all("dummy-ui-" not in b for b in bodies), (k, bodies))
    # Leaving step 2 allows nothing; the check runs on the service page.
    pg.click("a:has-text('← kuma-ui')")
    try: pg.wait_for_selector(".probe b", timeout=20000)
    except Exception: print("toast:", pg.locator("#toast").inner_text(), pg.url); raise
    ok("leaving the review allows nothing", not pg.request.get(B + f"/api/services/{k['id']}/tree").json()["rules"])
    pg.wait_for_timeout(2500); shot("10-session-check")
    ok("login failure explained in the check", "could not log in" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    pg.request.delete(B + "/api/services/" + k["id"])
    pg.request.delete(B + "/api/services/" + cc["id"])
    pg.goto(B + "/#/service/" + [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "notes-ui"][0]["id"]); pg.wait_for_timeout(800)
    shot("2-new-service")
    sid = pg.url.split("/service/")[1]
    # the agent suggests; the page picks it up on its own
    suggest("notes-ui", [{"method": "GET", "path": "/notes", "note": "list notes", "purpose": "read my notes for the weekly summary"},
                         {"method": "POST", "path": "/notes", "note": "create a note"},
                         {"method": "DELETE", "path": "/notes/{id}", "note": "delete a note"}])
    pg.wait_for_selector("[data-tour=review-banner]:has-text('3 new paths')", timeout=15000)
    ok("suggestions appear without reload", True)
    pg.click("[data-tour=review-banner] a:has-text('Review')"); pg.wait_for_selector("[data-tour=review]", timeout=8000)
    ok("{id} highlighted", pg.locator("span.param").count() == 1)
    ok("review shows what the agent wants it for", "read my notes for the weekly summary" in pg.inner_text("#main"))
    rv = lambda m, p: pg.locator(".rv-row").filter(has=pg.locator(".meth", has_text=re.compile("^" + m + "$"))).filter(has=pg.locator(".rv-path", has_text=re.compile("^" + re.escape(p) + "$")))
    ok("presets: Allow for reads, Ask for writes",
       rv("GET", "/notes").locator("input:checked").get_attribute("value") == "allow" and rv("POST", "/notes").locator("input:checked").get_attribute("value") == "ask")
    shot("3-suggested")
    rv("DELETE", "/notes/{id}").locator("label.c-deny").click()
    pg.click("[data-tour=review-save]:has-text('Save rules')"); pg.wait_for_selector("h2:has-text('notes-ui')", timeout=8000)
    t = pg.request.get(B + f"/api/services/{sid}/tree").json()
    ok("GET allowed, POST asks", sorted((x["method"], x["pattern"], x["effect"]) for x in t["rules"]) == [("GET", "/notes", "allow"), ("POST", "/notes", "ask")], t["rules"])
    ok("DELETE denied, queue empty", not t["suggested"], t["suggested"])
    out = suggest("notes-ui", [{"method": "DELETE", "path": "/notes/{id}"}])
    ok("denied path can be suggested again", "added: 1" in out, out[:300])
    # Deny all drops them too, adding no rule
    pg.goto(B + "/#/service/" + sid + "/review"); pg.wait_for_selector("[data-tour=review]", timeout=15000)
    pg.click("button:has-text('Deny all')"); pg.wait_for_selector("h2:has-text('notes-ui')", timeout=8000)
    t = pg.request.get(B + f"/api/services/{sid}/tree").json()
    ok("Deny all empties the queue, adds no rule", not t["suggested"] and len(t["rules"]) == 2, t)
    # spec import + read-only preset
    pg.goto(B + "/#/service/" + sid); pg.wait_for_timeout(800)
    pg.click("summary:has-text('API spec')")
    pg.fill("input[placeholder*='openapi.json']", "http://notes-api:9000/openapi.json"); pg.get_by_role("button", name="Import", exact=True).click()
    pg.wait_for_timeout(1500)
    t = pg.request.get(B + f"/api/services/{sid}/tree").json()
    ok("tree has spec ops", len(t.get("ops") or []) >= 8)
    pg.click("button:has-text('Expand all')"); pg.wait_for_timeout(300); shot("4-rules-tree")
    why = pg.locator(".why").first; why.hover(); pg.wait_for_selector("#tip:not([hidden])", timeout=3000); shot("4a-rule-purpose", False)
    tip = pg.inner_text("#tip")
    ok("rules: hover shows the purpose, credited to the agent", "read my notes for the weekly summary" in tip and "unverified" in tip, tip)
    pg.mouse.move(0, 0)
    pg.select_option("select[aria-label=Presets]", "read"); pg.wait_for_timeout(300)
    ok("preset asks first, then leaves unsaved changes", pg.locator(".savebar").count() == 1 and pg.is_enabled("button:has-text('Save rules')"))
    shot("4b-rules-dirty", False)
    pg.goto(B + "/#/service/" + sid); pg.wait_for_timeout(800)  # drop the preset
    # the agent calls an allowed path, so usage and audit have something to show
    got = suggest("", [], "http_get", {"service": "notes-ui", "path": "/notes"})
    ok("agent call goes through", '"isError":true' not in got, got[:300])
    pg.goto(B + "/#/keys"); pg.wait_for_selector("table.access", timeout=5000); pg.wait_for_timeout(800); shot("5-access")
    ok("old keys link lands on Access", pg.url.endswith("#/access"))
    ok("keys listed in the access table", pg.locator("table.access tbody tr").count() > 0)
    # a new key shows the copy-once box and the Connect a client panel
    pg.fill("input[aria-label='Key name']", "ui-connect-test"); pg.click("button:has-text('Create key')")
    pg.wait_for_selector(".newkey .connect", timeout=5000)
    raw = pg.input_value("input[aria-label='New agent key']")
    tabs = [t.inner_text() for t in pg.locator(".newkey .connect [role=tab]").all()]
    ok("connect panel lists clients", "Claude Code" in tabs and "Codex" in tabs and "Cursor" in tabs, tabs)
    snips = " ".join(pg.locator(".newkey .connect pre.snip").all_inner_texts())
    ok("snippets use an env var, not the raw key", "SPAREKEY_KEY" in snips and raw not in snips and "8080/mcp" in snips, snips[:200])
    ok("raw key not in the connect panel", raw.startswith("kh_") and raw not in pg.locator(".newkey .connect").inner_text())
    pg.locator(".newkey .connect [role=tab]:has-text('Codex')").click()
    ok("codex tab shows bearer_token_env_var", "bearer_token_env_var" in pg.locator(".newkey .connect").inner_text())
    ok("no stray null text", "null" not in pg.locator(".newkey .connect").inner_text())
    pg.fill(".newkey .connect input[aria-label='MCP URL']", "https://mcp.example.net/mcp"); pg.wait_for_timeout(200)
    ok("snippets follow the address picker", "https://mcp.example.net/mcp" in pg.locator(".newkey .connect pre.snip").first.inner_text())
    shot("5b-connect", False)
    for k in pg.request.get(B + "/api/keys").json():
        if k["name"] == "ui-connect-test": pg.request.delete(B + "/api/keys/" + k["id"])
    # one access editor: make a key read only and limited to notes-ui
    pg.request.post(B + "/api/keys", data={"name": "ui-access-test"})
    pg.goto(B + "/#/access"); pg.reload(); pg.wait_for_selector("text=ui-access-test")
    row = pg.locator("table.access tr:has-text('ui-access-test')")
    row.locator("button:has-text('Edit')").click(); pg.wait_for_selector(".editor")
    ed = pg.locator(".editor")
    ed.locator("label:has-text('All services') input").uncheck()
    ok("unticking all keeps today's services ticked", ed.locator(".svcs input:checked").count() == ed.locator(".svcs input").count())
    for b in ed.locator(".svcs input").all(): b.uncheck()
    ed.locator("label:has-text('notes-ui') input").check()
    ed.locator("label:has-text('Read only') input").check(); shot("5c-access-edit", False)
    ed.locator("button:has-text('Save access')").click(); pg.wait_for_timeout(800)
    kk = [k for k in pg.request.get(B + "/api/keys").json() if k["name"] == "ui-access-test"][0]
    ok("key access edited: one service, read only", not kk["all_services"] and kk["services"] == [sid] and kk["read_only"], kk)
    # rename and expiry, in the same editor
    row = pg.locator("table.access tr", has_text="ui-access-test"); row.locator("button:has-text('Edit')").click()
    pg.fill("input[aria-label=Name]", "ui-access-renamed"); pg.click("button:has-text('Rename')"); pg.wait_for_timeout(600)
    ok("key renamed from Access", any(k["name"] == "ui-access-renamed" for k in pg.request.get(B + "/api/keys").json()))
    # the editor stays open after a rename; another Edit click would close it
    pg.fill("input[aria-label='Access expiry']", __import__("datetime").date.fromordinal(__import__("datetime").date.today().toordinal() + 3).isoformat())
    pg.locator("input[aria-label='Access expiry']").dispatch_event("change"); pg.wait_for_timeout(600); shot("5d-access-expiry", False)
    ok("expiry chip warns a few days ahead", "expires in" in pg.locator("table.access tr", has_text="ui-access-renamed").first.inner_text())
    pg.request.delete(B + "/api/keys/" + kk["id"])
    # ask rule: the agent's call waits on the Approvals page
    pg.request.put(B + "/api/services/" + sid + "/rules", data=json.dumps([{k: r[k] for k in ("method", "pattern", "effect")} for r in pg.request.get(B + f"/api/services/{sid}/tree").json()["rules"]]
        + [{"method": "DELETE", "pattern": "/notes/{id}", "effect": "ask"}]), headers={"Content-Type": "application/json"})
    held = suggest(None, None, tool="http_write", args={"service": "notes-ui", "method": "DELETE", "path": "/notes/1", "summary": "Delete the note \"buy milk\""})
    ok("ask rule holds the agent's call", "approval_pending" in held, held[:200])
    apid = re.search(r"ap_[0-9a-z]+", held).group(0)
    ok("agent gets a link to that exact request", "/#/approvals/" + apid in held, held[:300])
    pg.goto(B + "/#/approvals/" + apid); pg.wait_for_selector(".appr.focus"); shot("8-approvals", False)
    ok("nav badge counts it", pg.inner_text("#appr-n") == "1")
    fc = pg.locator(".appr.focus")
    ok("the agent's summary leads the card", fc.locator(".headline").inner_text() == 'Delete the note "buy milk"', fc.locator(".headline").inner_text())
    ok("summary labelled as the agent's words, with sparekey's reading", "'s words" in fc.locator(".said").inner_text() and fc.locator(".said b").count() == 1, fc.locator(".said").inner_text())
    ok("the exact call stays on screen", fc.locator(".call").is_visible() and "DELETE" in fc.locator(".call").inner_text() and "/notes/1" in fc.locator(".call").inner_text())
    ok("Allow, Deny and the split button offered", all(pg.locator(f".appr button:text-is('{b}')").count() == 1 for b in ("Allow", "Deny", "Allow like this for 10 min")))
    ok("the split menu holds 10 min, 1 h and Always", fc.locator(".split select option").all_inner_texts() == ["10 min", "1 h", "Always"], fc.locator(".split select option").all_inner_texts())
    ok("scope line says who, what and how many", fc.locator(".scope").inner_text().startswith("Covers: ") and "DELETE /notes/{id}" in fc.locator(".scope").inner_text()
       and "up to 50 calls" in fc.locator(".scope").inner_text(), fc.locator(".scope").inner_text())
    fc.locator(".split select").select_option("60"); pg.wait_for_timeout(300)
    ok("picking a time only relabels the button", fc.locator(".split button").inner_text() == "Allow like this for 1 h" and pg.locator(".appr").count() == 1, fc.locator(".split button").inner_text())
    fc.locator(".split select").select_option("always"); pg.wait_for_timeout(300)
    ok("Always relabels the button and the scope line, approves nothing", fc.locator(".split button").inner_text() == "Always allow"
       and "every agent" in fc.locator(".scope").inner_text() and "/notes/1" in fc.locator(".scope").inner_text() and pg.locator(".appr").count() == 1, fc.locator(".scope").inner_text())
    shot("8a-approvals-always-picked", False)
    fc.locator(".split select").select_option("10"); pg.wait_for_timeout(200)
    pg.set_viewport_size({"width": 390, "height": 844}); pg.wait_for_timeout(300)
    ok("phone width: no sideways scroll", pg.evaluate("document.documentElement.scrollWidth <= innerWidth"), pg.evaluate("[document.documentElement.scrollWidth, innerWidth]"))
    shot("8-approvals-phone", False)
    pg.set_viewport_size({"width": 1280, "height": 900}); pg.wait_for_timeout(200)
    pg.click(".appr button:text-is('Allow')"); pg.wait_for_timeout(800)
    ok("approved call no longer waits", pg.locator(".appr").count() == 0 and "approved" in pg.inner_text("#main"))
    # Always allow turns the call into a rule; a long body is marked truncated
    suggest(None, None, tool="http_write", args={"service": "notes-ui", "method": "DELETE", "path": "/notes/2"})
    suggest(None, None, tool="http_write", args={"service": "notes-ui", "method": "POST", "path": "/notes", "body": {"text": "x" * 900}})
    pg.goto(B + "/#/approvals"); pg.wait_for_selector(".appr")
    long_card = pg.locator(".appr", has_text="POST")
    ok("no summary: sparekey's own reading leads", "gave no description" in long_card.locator(".said").inner_text() and long_card.locator(".headline").inner_text() != "", long_card.locator(".said").inner_text())
    ok("long body starts folded, its start on the summary line", long_card.locator("details.body:not([open])").count() == 1 and "xxx" in long_card.locator("details.body .peek").inner_text())
    long_card.locator("details.body > summary").click(); shot("8b-approvals-body", False)
    ok("long body labelled truncated", long_card.locator(".chip:text-is('truncated')").count() == 1)
    long_card.locator("button:text-is('Show all')").click()
    ok("Show all shows the whole body", pg.locator(".appr", has_text="POST").locator("pre").inner_text().count("x") >= 900)
    dc = pg.locator(".appr", has_text="DELETE")
    dc.locator(".split select").select_option("always"); dc.locator("button:text-is('Always allow')").click(); pg.wait_for_timeout(800)
    rs = pg.request.get(B + f"/api/services/{sid}/tree").json()["rules"]
    ok("Always allow added a rule for that call", any(r["method"] == "DELETE" and r["pattern"] == "/notes/2" and r["effect"] == "allow" for r in rs), rs)
    pg.locator(".appr", has_text="POST").locator("button:text-is('Deny')").click(); pg.wait_for_timeout(800)
    # Allow like this: one tap covers the waiting calls and the next ones from this agent under the same rule
    for n in (3, 4):
        suggest(None, None, tool="http_write", args={"service": "notes-ui", "method": "DELETE", "path": f"/notes/{n}"})
    pg.goto(B + "/#/approvals"); pg.wait_for_selector(".appr")
    ok("waiting calls of the same kind are counted", pg.locator(".appr .scope:has-text('and 1 waiting')").count() == 2)
    shot("8c-approvals-like", False)
    pg.set_viewport_size({"width": 390, "height": 844}); pg.wait_for_timeout(300); shot("8d-approvals-like-phone", False)
    pg.set_viewport_size({"width": 1280, "height": 900})
    pg.locator(".appr", has_text="/notes/3").locator("button:has-text('Allow like this')").click(); pg.wait_for_timeout(900)
    ok("one tap answers both", pg.locator(".appr").count() == 0)
    ok("active window listed with a countdown and End now", pg.locator(".timed .row").count() == 1 and "min left" in pg.inner_text(".timed")
       and "2 of 50 calls used" in pg.inner_text(".timed") and pg.locator(".timed button:text-is('End now')").count() == 1, pg.inner_text("#main")[:300])
    shot("8e-approvals-timed", False)
    went = suggest(None, None, tool="http_write", args={"service": "notes-ui", "method": "DELETE", "path": "/notes/5"})
    ok("a covered call goes through without asking", "approval_pending" not in went, went[:200])
    pg.click(".timed button:text-is('End now')"); pg.wait_for_timeout(800)
    ok("End now removes it", pg.locator(".timed").count() == 0)
    again = suggest(None, None, tool="http_write", args={"service": "notes-ui", "method": "DELETE", "path": "/notes/6"})
    ok("after End now the agent asks again", "approval_pending" in again, again[:200])
    pg.goto(B + "/#/approvals"); pg.wait_for_selector(".appr"); pg.locator(".appr button:text-is('Deny')").click(); pg.wait_for_timeout(600)
    # admin: pause new app sign-ins and resume
    if pg.locator("summary:has-text('App sign-in')").count():
        pg.click("summary:has-text('App sign-in')")
        if pg.locator("button:has-text('Pause new sign-ins')").count():
            pg.click("button:has-text('Pause new sign-ins')"); pg.wait_for_timeout(800)
            ok("sign-ins paused", pg.request.get(B + "/api/oauth").json()["paused"] is True)
            pg.click("summary:has-text('App sign-in')"); pg.click("button:has-text('Resume')"); pg.wait_for_timeout(800)
            ok("sign-ins resumed", pg.request.get(B + "/api/oauth").json()["paused"] is False)
    pg.goto(B + "/#/usage"); pg.wait_for_timeout(600); pg.click(".seg button:has-text('24h')"); pg.wait_for_timeout(900); shot("6-usage")
    ok("usage chart and gauge render", pg.locator("svg.chart").count() == 1 and pg.locator("svg.ring").count() >= 1)
    u = pg.request.get(B + "/api/usage?range=24h").json()
    ok("usage counts calls and output size", u["allow"] > 0 and u["out_bytes"] > 0 and u["raw_bytes"] > 0, {k: u[k] for k in ("allow", "raw_bytes", "out_bytes")})
    pg.goto(B + "/#/audit"); pg.wait_for_timeout(800); shot("7-audit", False)
    ok("audit page renders", pg.locator("table").count() > 0)
    tall = pg.evaluate("Math.max(...[...document.querySelectorAll('table.audit tbody tr')].map(r => r.getBoundingClientRect().height))")
    ok("audit rows stay one line", tall < 48, tall)
    pg.locator("table.audit tbody tr.call").first.click(); pg.wait_for_timeout(200)
    ok("clicking a row shows its full text", pg.locator("table.audit tr.more").count() == 1)
    pg.request.delete(B + "/api/services/" + sid)
    br.close()
print("page errors:", errs); print("CSP violations:", csp)
