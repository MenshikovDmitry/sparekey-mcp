"""Browser test of the admin UI. Needs the stack up (testenv/setup.sh run) and
an agent key in KEY for the suggestion step. Run with Playwright's image:
  docker run --rm --network host -e KEY -v $PWD:/w -v $PWD/out:/out -w /w \\
    mcr.microsoft.com/playwright/python:v1.58.0-noble \\
    sh -c "pip install -q --break-system-packages playwright==1.58.0 && python -I ui-test.py"
"""
import json, os, urllib.request
from playwright.sync_api import sync_playwright
B = "http://127.0.0.1:8081"
res = []
def ok(name, cond, extra=""): res.append(("PASS " if cond else "FAIL ") + name + ("" if cond else "  " + str(extra)))

def suggest(service, paths, tool="suggest_paths", args=None):
    """Plays the agent: one suggest_* call over MCP (stateless JSON mode)."""
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                       "params": {"name": tool, "arguments": args or {"service": service, "paths": paths}}}).encode()
    rq = urllib.request.Request("http://127.0.0.1:8080/mcp", body, {"Authorization": "Bearer " + os.environ["KEY"],
        "Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
    return urllib.request.urlopen(rq).read().decode()

with sync_playwright() as p:
    br = p.chromium.launch(); pg = br.new_page(viewport={"width": 1280, "height": 900})
    errs = []; pg.on("pageerror", lambda e: errs.append(str(e)))
    csp = []; pg.on("console", lambda m: csp.append(m.text) if "Content Security Policy" in m.text else None)
    bodies = []; pg.on("request", lambda r: bodies.append(r.post_data or "") if "/secret/" in r.url else None)
    pg.on("dialog", lambda d: d.accept())
    def shot(name, full=True):
        pg.evaluate("document.getElementById('toast').hidden = true")
        pg.screenshot(path="/out/" + name + ".png", full_page=full)
    pg.goto(B); pg.wait_for_selector("input[placeholder=password]")
    if not pg.input_value("input[placeholder=user]"): pg.fill("input[placeholder=user]", "admin")
    pg.fill("input[placeholder=password]", "test-admin-pass-1"); pg.click("button:has-text('Log in')")
    pg.wait_for_selector("text=notes", timeout=8000); shot("1-services", False)
    ok("login + services list", pg.locator("text=notes").count() > 0)
    ok("services shown as cards with a status ring", pg.locator("a.card svg.ring").count() > 0)
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] == "notes-ui": pg.request.delete(B + "/api/services/" + sv["id"])
    # the dead-simple path: URL + token
    pg.goto(B + "/#/service/new"); pg.wait_for_selector("input[placeholder='https://api.example.com/v1']")
    pg.fill("input[placeholder='https://api.example.com/v1']", "http://notes-api:9000")
    pg.fill("input[placeholder='API token']", "dummy-notes-token-123")
    pg.fill("input[placeholder=firefly]", "notes-ui")
    pg.click("button:has-text('Add service')")
    pg.wait_for_selector(".probe b", timeout=20000)
    ok("service created from URL + token", "/service/" in pg.url and not pg.url.endswith("/new"))
    ok("token sent as envelope, not in clear", bodies and all("dummy-notes-token-123" not in b and "envelope" in b for b in bodies), bodies)
    ok("connection checked on its own after create", pg.locator(".probe b").inner_text() == "Connected", pg.locator(".probe").inner_text())
    ok("next-step panel shown for an empty service", pg.locator("text=let your agent propose").count() > 0)
    pg.wait_for_selector(".probe button:has-text('Import it')", timeout=10000)
    ok("spec found after connecting", "Found an API description at /openapi.json" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    ok("paths tried are behind a details toggle", pg.locator(".probe details").count() == 1 and pg.locator(".probe details").get_attribute("open") is None)
    shot("2a-connected")
    pg.click(".probe button:has-text('Import it')"); pg.wait_for_timeout(1200)
    ok("found spec imported", len(pg.request.get(B + "/api/services/" + pg.url.split("/service/")[1] + "/tree").json().get("ops") or []) >= 8)
    sid = pg.url.split("/service/")[1]
    pg.click("summary:has-text('Settings')")
    pg.check("label:has-text('agents may send files from URLs') input")
    pg.fill("input[placeholder^='any type']", "image/*, model/stl")
    pg.click("button:has-text('Save settings')"); pg.wait_for_timeout(800)
    sv = pg.request.get(B + "/api/services/" + sid + "/tree").json()["service"]
    ok("file settings saved from the service form", sv["file_urls"] is True and sv["file_types"] == "image/*, model/stl", sv)
    # a base URL missing the version: one click fixes it
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] == "notes-api-base": pg.request.delete(B + "/api/services/" + sv["id"])
    pg.goto(B + "/#/service/new"); pg.wait_for_selector("input[placeholder='https://api.example.com/v1']")
    pg.fill("input[placeholder='https://api.example.com/v1']", "http://notes-api:9000/api")
    pg.fill("input[placeholder='API token']", "dummy-notes-token-123")
    pg.fill("input[placeholder=firefly]", "notes-api-base")
    pg.click("button:has-text('Add service')")
    pg.wait_for_selector(".probe button:has-text('as the base URL')", timeout=20000)
    ok("base fix offered", "Use http://notes-api:9000/api/v1 as the base URL" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    shot("2b-base-fix")
    pg.click(".probe button:has-text('as the base URL')"); pg.wait_for_timeout(1000)
    fixed = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "notes-api-base"][0]
    ok("base fixed, token kept", fixed["base_url"] == "http://notes-api:9000/api/v1" and fixed.get("secrets_set") == ["token"], fixed)
    pg.click("button:has-text('Check connection')"); pg.wait_for_selector(".probe b:has-text('Connected')", timeout=20000)
    ok("connected after the fix", True)
    pg.request.delete(B + "/api/services/" + fixed["id"])
    # OAuth2 client credentials: token settings in the form, ID and secret on the service page
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] == "cc-ui": pg.request.delete(B + "/api/services/" + sv["id"])
    pg.goto(B + "/#/service/new"); pg.wait_for_selector("input[placeholder='https://api.example.com/v1']")
    pg.fill("input[placeholder='https://api.example.com/v1']", "http://notes-api:9000")
    pg.fill("input[placeholder=firefly]", "cc-ui")
    pg.click("summary:has-text('More options')")
    pg.select_option("select:has(option[value=oauth2])", "oauth2")
    ok("oauth2 hides the token box", not pg.is_visible("input[placeholder='API token']"))
    pg.fill("input[placeholder='https://idp.example.com/oauth/token']", "http://notes-api:9000/oauth/token")
    pg.fill("input[placeholder^='e.g. read write']", "read  write")
    pg.click("button:has-text('Add service')")
    pg.wait_for_selector("input[placeholder=client_secret]", timeout=10000)
    bodies.clear()
    pg.fill("input[placeholder=client_id]", "dummy-ui-client-id")
    pg.locator("input[placeholder=client_id] ~ button:has-text('Set')").click(); pg.wait_for_selector("input[placeholder=client_secret]")
    pg.wait_for_timeout(600)
    pg.fill("input[placeholder=client_secret]", "dummy-ui-client-secret")
    pg.locator("input[placeholder=client_secret] ~ button:has-text('Set')").click(); pg.wait_for_timeout(800)
    cc = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "cc-ui"][0]
    ok("oauth2 service saved with token settings", cc["auth_type"] == "oauth2" and cc["token_url"] == "http://notes-api:9000/oauth/token" and cc["token_scope"] == "read write" and cc["token_auth"] == "basic", cc)
    ok("client ID and secret stored, sent sealed", sorted(cc["secrets_set"]) == ["client_id", "client_secret"] and bodies and all("dummy-ui-client" not in b for b in bodies), (cc, bodies))
    pg.click("button:has-text('Check connection')"); pg.wait_for_timeout(2500)
    ok("token failure explained in the check", "access token" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    # An agent proposes a whole service; the review link opens a prefilled form, and
    # nothing changes until the signed-in user presses Add service.
    for sv in pg.request.get(B + "/api/services").json():
        if sv["name"] == "kuma-ui": pg.request.delete(B + "/api/services/" + sv["id"])
    for x in pg.request.get(B + "/api/service-suggestions").json():
        if x["name"] == "kuma-ui": pg.request.post(B + f"/api/service-suggestions/{x['id']}/decline")
    out = suggest("", [], "suggest_service", {"name": "kuma-ui", "base_url": "http://notes-api:9000", "auth_type": "session", "note": "log in with the admin user",
                                              "paths": [{"method": "GET", "path": "/notes"}, {"method": "POST", "path": "/auth/login"}]})
    import re
    m = re.search(r"review_url: (\S+)", json.loads(out)["result"]["content"][0]["text"])
    ok("suggest_service answers with a review link", m and "/#/proposal/" in m.group(1), out[:400])
    pg.goto(B + "/#/services"); pg.wait_for_selector("text=Proposed by your agents", timeout=8000); shot("8-proposals", False)
    ok("proposal listed on the services page", pg.locator(".panel:has-text('Proposed by your agents') >> text=kuma-ui").count() > 0)
    pg.goto(m.group(1).replace("http://127.0.0.1:8081", B)); pg.wait_for_selector("text=Check the base URL", timeout=8000)
    ok("review link opens a prefilled form", pg.input_value("input[placeholder='https://api.example.com/v1']") == "http://notes-api:9000" and pg.input_value("input[placeholder=firefly]") == "kuma-ui")
    ok("opening the link changes nothing", any(x["name"] == "kuma-ui" for x in pg.request.get(B + "/api/service-suggestions").json()))
    ok("session login fields shown", pg.is_visible("[aria-label='login path']") and not pg.is_visible("input[placeholder='API token']"))
    pg.fill("[aria-label='login path']", "/auth/login")
    pg.fill("[aria-label='login body']", '{"user":"{{username}}","pass":"{{password}}"}')
    pg.fill("[aria-label='login token_key']", "data.token")
    pg.fill("[aria-label='login send_value']", "Bearer {{token}}")
    pg.fill("[aria-label='login send_name']", "Authorization"); shot("9-session-form")
    pg.click("button:has-text('Add service')")
    try: pg.wait_for_selector("input[placeholder=password]", timeout=10000)
    except Exception: print("toast:", pg.locator("#toast").inner_text(), pg.url); raise
    kuma = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "kuma-ui"]
    lg = (kuma[0].get("login") or {}) if kuma else {}
    ok("session service saved with its login", kuma and kuma[0]["auth_type"] == "session" and lg.get("path") == "/auth/login" and lg.get("token_key") == "data.token" and lg.get("send_value") == "Bearer {{token}}" and lg.get("renew_on") == [401], kuma)
    queued = [(x["method"], x["path"]) for x in pg.request.get(B + f"/api/services/{kuma[0]['id']}/tree").json()["suggested"]]
    ok("proposal closed, its paths queued, login path left out",
       not any(x["name"] == "kuma-ui" for x in pg.request.get(B + "/api/service-suggestions").json()) and queued == [("GET", "/notes")], queued)
    bodies.clear()
    pg.fill("input[placeholder=username]", "dummy-ui-user")
    pg.locator("input[placeholder=username] ~ button:has-text('Set')").click(); pg.wait_for_selector("input[placeholder=password]"); pg.wait_for_timeout(600)
    pg.fill("input[placeholder=password]", "dummy-ui-pass")
    pg.locator("input[placeholder=password] ~ button:has-text('Set')").click(); pg.wait_for_timeout(800)
    k = [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "kuma-ui"][0]
    ok("username and password stored, sent sealed", sorted(k["secrets_set"]) == ["password", "username"] and bodies and all("dummy-ui-" not in b for b in bodies), (k, bodies))
    pg.click("button:has-text('Check connection')"); pg.wait_for_timeout(2500); shot("10-session-check")
    ok("login failure explained in the check", "could not log in" in pg.locator(".probe").inner_text(), pg.locator(".probe").inner_text())
    pg.request.delete(B + "/api/services/" + k["id"])
    shot("2c-oauth2")
    pg.request.delete(B + "/api/services/" + cc["id"])
    pg.goto(B + "/#/service/" + [x for x in pg.request.get(B + "/api/services").json() if x["name"] == "notes-ui"][0]["id"]); pg.wait_for_timeout(800)
    shot("2-new-service")
    sid = pg.url.split("/service/")[1]
    # the agent suggests; the page picks it up on its own
    suggest("notes-ui", [{"method": "GET", "path": "/notes", "note": "list notes"},
                         {"method": "POST", "path": "/notes", "note": "create a note"},
                         {"method": "DELETE", "path": "/notes/{id}", "note": "delete a note"}])
    pg.wait_for_selector("text=Suggested endpoints (3)", timeout=15000)
    ok("suggestions appear without reload", True)
    ok("{id} highlighted", pg.locator("span.param").count() == 1)
    shot("3-suggested")
    rows = pg.locator("tbody tr")
    for i in range(rows.count()):
        if rows.nth(i).locator("td").nth(1).inner_text() in ("GET", "POST"): rows.nth(i).locator("input").check()
    pg.click("button:has-text('Allow selected')"); pg.wait_for_selector("text=Suggested endpoints (1)", timeout=8000)
    for i in range(pg.locator("tbody tr").count()):
        r = pg.locator("tbody tr").nth(i)
        if r.locator("td").nth(1).inner_text() == "DELETE": r.locator("input").check()
    pg.click("button:has-text('Decline selected')"); pg.wait_for_timeout(800)
    t = pg.request.get(B + f"/api/services/{sid}/tree").json()
    ok("GET and POST allowed", sorted((x["method"], x["pattern"]) for x in t["rules"] if x["effect"] == "allow") == [("GET", "/notes"), ("POST", "/notes")], t["rules"])
    ok("DELETE declined, queue empty", not t["suggested"], t["suggested"])
    out = suggest("notes-ui", [{"method": "DELETE", "path": "/notes/{id}"}])
    ok("declined path refused when suggested again", "declined this recently" in out, out[:300])
    # spec import + read-only preset
    pg.goto(B + "/#/service/" + sid); pg.wait_for_timeout(800)
    pg.click("summary:has-text('API spec')")
    pg.fill("input[placeholder*='openapi.json']", "http://notes-api:9000/openapi.json"); pg.get_by_role("button", name="Import", exact=True).click()
    pg.wait_for_timeout(1500)
    t = pg.request.get(B + f"/api/services/{sid}/tree").json()
    ok("tree has spec ops", len(t.get("ops") or []) >= 8)
    pg.click("button:has-text('Expand all')"); pg.wait_for_timeout(300); shot("4-rules-tree")
    pg.goto(B + "/#/keys"); pg.wait_for_timeout(2600); shot("5-keys")
    ok("keys shown as cards", pg.locator(".card").count() > 0)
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
    # read-only switch on a key
    pg.goto(B + "/#/keys"); pg.wait_for_timeout(1500)
    pg.goto(B + "/#/usage"); pg.wait_for_timeout(600); pg.click(".seg button:has-text('24h')"); pg.wait_for_timeout(900); shot("6-usage")
    ok("usage chart and gauge render", pg.locator("svg.chart").count() == 1 and pg.locator("svg.ring").count() >= 1)
    u = pg.request.get(B + "/api/usage?range=24h").json()
    ok("usage counts calls and output size", u["allow"] > 0 and u["out_bytes"] > 0 and u["raw_bytes"] > 0, {k: u[k] for k in ("allow", "raw_bytes", "out_bytes")})
    pg.goto(B + "/#/audit"); pg.wait_for_timeout(800); shot("7-audit", False)
    ok("audit page renders", pg.locator("table").count() > 0)
    pg.request.delete(B + "/api/services/" + sid)
    br.close()
print("\n".join(res)); print("page errors:", errs); print("CSP violations:", csp)
