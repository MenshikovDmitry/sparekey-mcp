"""README screenshots: seeds a few services on the sample API (under familiar
host names from compose.shots.yaml), makes some agent calls, then shoots the
main pages. Writes PNGs to /out. Run like ui-test.py, with KEY set."""
import json, os, urllib.request
from playwright.sync_api import sync_playwright
B = "http://127.0.0.1:8081"
TOK = "dummy-notes-token-123"

def mcp(tool, args):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": tool, "arguments": args}}).encode()
    rq = urllib.request.Request("http://127.0.0.1:8080/mcp", body, {"Authorization": "Bearer " + os.environ["KEY"],
        "Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
    return urllib.request.urlopen(rq).read().decode()

with sync_playwright() as p:
    br = p.chromium.launch()
    pg = br.new_page(viewport={"width": 1280, "height": 800}, device_scale_factor=2)
    pg.add_init_script("localStorage.setItem('sk_tour_v1:*', 'off')")  # the tour has its own test
    pg.on("dialog", lambda d: d.accept())
    pg.goto(B); pg.wait_for_selector("#li-pw")
    if not pg.input_value("#li-user"): pg.fill("#li-user", "admin")
    pg.fill("#li-pw", "test-admin-pass-1"); pg.click("button:has-text('Log in')")
    pg.wait_for_selector("text=Services")
    r = pg.request
    k = r.post(B + "/api/keys", data={"name": "claude-code"}).json(); os.environ["KEY"] = k["key"]
    for s in r.get(B + "/api/services").json(): r.delete(B + "/api/services/" + s["id"])
    def svc(name, url, desc, token=TOK):
        s = r.post(B + "/api/services", data={"name": name, "base_url": url, "description": desc, "auth_type": "bearer",
            "allow_private": True, "allow_http": True, "max_resp_kb": 1024, "timeout_s": 30}).json()
        r.put(B + f"/api/services/{s['id']}/secret/token", data={"value": token})
        r.post(B + f"/api/services/{s['id']}/probe", data={"path": "/me", "step": 0})
        return s["id"]
    gid = svc("gitea", "http://gitea:9000", "Gitea, our git server")
    fid = svc("firefly", "http://firefly:9000", "Firefly III, personal finances")
    pid = svc("paperless", "http://paperless:9000", "Paperless-ngx documents", token="expired-token-0000")
    iid = svc("immich", "http://immich:9000", "Immich photo library")
    for sid in (gid, fid, iid):
        r.post(B + f"/api/services/{sid}/spec", data={"url": "http://notes-api:9000/openapi.json"})
    r.put(B + f"/api/services/{gid}/rules", data=[{"method": "GET", "pattern": "/**", "effect": "allow"}, {"method": "POST", "pattern": "/notes", "effect": "allow"}, {"method": "*", "pattern": "/admin/**", "effect": "deny"}])
    r.put(B + f"/api/services/{fid}/rules", data=[{"method": "GET", "pattern": "/notes/**", "effect": "allow"}, {"method": "GET", "pattern": "/notes", "effect": "allow"}, {"method": "PUT", "pattern": "/notes/{id}", "effect": "allow"}, {"method": "*", "pattern": "/admin/**", "effect": "deny"}])
    r.put(B + f"/api/services/{iid}/rules", data=[{"method": "GET", "pattern": "/**", "effect": "allow"}])
    for _ in range(6):
        for s in ("gitea", "firefly", "immich"): mcp("http_get", {"service": s, "path": "/notes"})
    mcp("http_get", {"service": "gitea", "path": "/admin/users"})
    mcp("http_get", {"service": "firefly", "path": "/echo"})
    mcp("http_write", {"service": "firefly", "method": "DELETE", "path": "/notes/1"})
    mcp("http_get", {"service": "gitea", "path": "/big"})
    mcp("suggest_paths", {"service": "firefly", "paths": [{"method": "POST", "path": "/notes", "note": "record a new transaction"},
        {"method": "DELETE", "path": "/notes/{id}", "note": "remove a duplicate transaction"}, {"method": "GET", "path": "/files/{id}", "note": "download a receipt attachment"}]})
    mcp("suggest_service", {"name": "manyfold", "base_url": "http://immich:9000/api", "auth_type": "oauth2", "description": "Manyfold 3D model library",
        "token_url": "http://immich:9000/oauth/token", "token_scope": "public read write upload",
        "default_headers": ["Accept: application/vnd.manyfold.v0+json"], "note": "Create an OAuth app under Settings > Applications; client credentials flow",
        "paths": [{"method": "GET", "path": "/models", "note": "list models"}]})
    r.post(B + "/api/keys", data={"name": "codex-workstation"})
    def shot(name, full=False):
        pg.wait_for_timeout(900); pg.evaluate("document.getElementById('toast').hidden = true")
        pg.screenshot(path=f"/out/{name}.png", full_page=full)
    pg.goto(B + "/#/services"); pg.reload(); pg.wait_for_selector("a.card"); shot("services")
    pg.goto(B + "/#/service/" + fid); pg.wait_for_selector("[data-tour=review-banner]"); shot("service")
    pg.click("button:has-text('Expand all')"); pg.evaluate("document.querySelector('table.tree').scrollIntoView()"); pg.wait_for_timeout(300)
    pg.evaluate("window.scrollBy(0,-120)"); shot("rules")
    x = [s for s in r.get(B + "/api/service-suggestions").json() if s["name"] == "manyfold"][0]
    pg.goto(B + "/#/proposal/" + x["id"]); pg.wait_for_selector("text=Proposed by"); pg.evaluate("window.scrollTo(0,0)"); shot("proposal")
    pg.goto(B + "/#/access"); pg.wait_for_selector("table.access"); shot("access")
    pg.goto(B + "/#/usage"); pg.wait_for_selector("svg.ring"); pg.click(".seg button:has-text('24h')"); shot("usage")
    pg.goto(B + "/#/audit"); pg.wait_for_selector("table.audit tbody tr"); shot("audit")
    br.close()
print("done")
