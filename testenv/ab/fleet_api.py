"""Fake fleet API for the sparekey select/where A/B test. Deterministic data."""
import json, random, sys
from http.server import BaseHTTPRequestHandler, HTTPServer

rnd = random.Random(42)
SITES = [{"name": n, "region": r} for n, r in [("Ashgrove", "north"), ("Banyo", "north"), ("Carina", "south"), ("Darra", "south"), ("Enoggera", "west"), ("Fortitude Valley", "east")]]
STATUS = ["ok"] * 14 + ["fault", "offline", "maintenance"]
devices = []
for i in range(1, 301):
    s = rnd.choice(SITES)
    devices.append({
        "id": f"dev-{i:04d}",
        "attributes": {
            "name": f"{rnd.choice(['pump', 'valve', 'meter', 'sensor'])}-{100 + i}",
            "status": rnd.choice(STATUS),
            "battery_pct": f"{rnd.randint(3, 100)}.000",
            "firmware": f"2.{rnd.randint(0, 9)}.{rnd.randint(0, 20)}",
            "site": dict(s),
            "installed_at": f"202{rnd.randint(2, 5)}-0{rnd.randint(1, 9)}-1{rnd.randint(0, 9)}T00:00:00Z",
            "tags": rnd.sample(["outdoor", "critical", "legacy", "solar", "backup"], rnd.randint(0, 2)),
        },
    })
alerts = []
for i in range(1, 401):
    d = rnd.choice(devices)
    alerts.append({"id": i, "device_id": d["id"], "severity": rnd.choice(["info"] * 6 + ["warning"] * 3 + ["critical"]),
                   "acknowledged": rnd.random() < 0.6, "opened_at": f"2026-12-{rnd.randint(1, 18):02d}T{rnd.randint(0, 23):02d}:{rnd.randint(0, 59):02d}:00Z",
                   "message": rnd.choice(["Low pressure", "Battery low", "No heartbeat", "Firmware update failed", "Tamper switch"])})

def body(path):
    if path == "/devices":
        return {"meta": {"count": len(devices)}, "data": devices}
    if path.startswith("/devices/"):
        for d in devices:
            if d["id"] == path.split("/")[2]:
                return {"data": d}
        return None
    if path == "/alerts":
        return {"meta": {"count": len(alerts)}, "data": alerts}
    if path == "/sites":
        return {"data": SITES}
    return None

class H(BaseHTTPRequestHandler):
    def do_GET(self):
        b = body(self.path.split("?")[0])
        self.send_response(200 if b is not None else 404)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(b if b is not None else {"error": "not found"}).encode())
    def log_message(self, *a): pass

if __name__ == "__main__":  # port 19000; "dump" prints the data
    if len(sys.argv) > 1 and sys.argv[1] == "dump":
        json.dump({"devices": devices, "alerts": alerts}, sys.stdout)
    else:
        HTTPServer(("0.0.0.0", 19000), H).serve_forever()
