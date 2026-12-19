#!/usr/bin/env python3
"""Minimal MCP client for the A/B test.
  mcpcall.py tools                -> the tool list (names, descriptions, input schemas)
  mcpcall.py <tool> '<json args>' -> the tool's text result
Env: AB_URL (MCP endpoint), AB_KEY (agent key), AB_LOG=file (one JSON line per call)."""
import json, os, sys, time, urllib.request

URL = os.environ.get("AB_URL", "http://127.0.0.1:8080/mcp")
KEY = os.environ["AB_KEY"]
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

def rpc(method, params, sid=None, notify=False):
    msg = {"jsonrpc": "2.0", "method": method, "params": params}
    if not notify:
        msg["id"] = 1
    h = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream", "Authorization": "Bearer " + KEY}
    if sid:
        h["Mcp-Session-Id"] = sid
    r = opener.open(urllib.request.Request(URL, json.dumps(msg).encode(), h))
    sid = r.headers.get("Mcp-Session-Id", sid)
    raw = r.read().decode()
    if notify:
        return None, sid
    for line in raw.splitlines():
        if line.startswith("data:"):
            raw = line[5:]
    return json.loads(raw), sid

init, sid = rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "ab", "version": "1"}})
rpc("notifications/initialized", {}, sid, notify=True)
if sys.argv[1] == "tools":
    res, _ = rpc("tools/list", {}, sid)
    tools = [t for t in res["result"]["tools"] if t["name"] in ("list_services", "search", "http_get")]
    print(init["result"].get("instructions", ""))
    for t in tools:
        print(json.dumps({"name": t["name"], "description": t.get("description"), "inputSchema": t["inputSchema"]}, indent=1))
    sys.exit()
tool, args = sys.argv[1], json.loads(sys.argv[2] if len(sys.argv) > 2 else "{}")
t0 = time.time()
res, _ = rpc("tools/call", {"name": tool, "arguments": args}, sid)
if "error" in res:
    out, is_err = json.dumps(res["error"]), True
else:
    out = "\n".join(c.get("text", "") for c in res["result"]["content"])
    is_err = res["result"].get("isError", False)
if os.environ.get("AB_LOG"):
    with open(os.environ["AB_LOG"], "a") as f:
        f.write(json.dumps({"tool": tool, "args": args, "chars": len(out), "error": is_err, "t": round(time.time() - t0, 2)}) + "\n")
print(out)
